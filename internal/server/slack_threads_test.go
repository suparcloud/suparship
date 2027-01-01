package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

type slackCall struct {
	method  string
	payload map[string]any
}

func slackFixture(t *testing.T) (*appHandler, *domain.App, *[]slackCall) {
	t.Helper()
	ah := &appHandler{kubeClient: kubefake.NewSimpleClientset()}
	calls := []slackCall{}
	ah.cdNotifications.client = &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
		var payload map[string]any
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, slackCall{method: req.URL.Path, payload: payload})
		// Avoid wall-clock waits in tests; production spacing is tested separately.
		_ = mutateCDOutbox(context.Background(), ah.kubeClient, func(state *cdOutbox) bool { state.SlackNext = map[string]time.Time{}; return true })
		return notificationResponse(200, fmt.Sprintf(`{"ok":true,"channel":"CONE","ts":"1700000000.%06d"}`, len(calls))), nil
	})}
	return ah, &domain.App{ProjectName: "demo", Name: "api"}, &calls
}

func sendThreadEvent(t *testing.T, ah *appHandler, app *domain.App, channel string, event cdNotification) {
	t.Helper()
	ctx := context.Background()
	key := notificationKey(app, event)
	if strings.HasPrefix(event.ContextID, "configuration/") {
		key = configRolloutKey(app.ProjectName, app.Name, event.Environment)
	}
	if err := mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		if event.Kind == "configuration-requested" {
			state.Configuration[key] = configRollout{ID: strings.TrimPrefix(event.ContextID, "configuration/")}
		}
		return queueCD(state, key, app, event)
	}); err != nil {
		t.Fatal(err)
	}
	entry, err := ah.claimCDEntry(ctx)
	if err != nil || entry == nil {
		t.Fatalf("claim: %v", err)
	}
	if err := ah.deliverSlackEntry(ctx, app, "fake-token", channel, entry); err != nil {
		t.Fatal(err)
	}
	entry.GitHubDelivered = true
	ah.finishCDEntry(ctx, *entry, nil)
}

func TestSlackThreadPersistsAcrossRestartAndUpdatesParent(t *testing.T) {
	ah, app, calls := slackFixture(t)
	event := cdNotification{Kind: "configuration-requested", Environment: "staging", ContextID: "configuration/one", Message: "Waiting for reconciliation", URLs: []string{"https://ship.example/projects/demo/apps/api"}}
	sendThreadEvent(t, ah, app, "CONE", event)
	parent := (*calls)[0]
	if parent.payload["thread_ts"] != nil {
		t.Fatal("first message must be a parent")
	}
	state, err := loadCDOutbox(context.Background(), ah.kubeClient)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.SlackThreads) != 1 {
		t.Fatal("parent timestamp was not persisted")
	}
	// A new process shares only durable state and its provider client.
	restarted := &appHandler{kubeClient: ah.kubeClient}
	restarted.cdNotifications.client = ah.cdNotifications.client
	event.Kind = "failure"
	event.Message = "Readiness probe failed; check pod logs."
	sendThreadEvent(t, restarted, app, "CONE", event)
	if len(*calls) != 3 {
		t.Fatalf("calls=%d", len(*calls))
	}
	if (*calls)[1].payload["thread_ts"] != "1700000000.000001" || (*calls)[1].payload["reply_broadcast"] != true {
		t.Fatal("failure should reply and broadcast")
	}
	if (*calls)[2].method != "/api/chat.update" || (*calls)[2].payload["ts"] != "1700000000.000001" {
		t.Fatal("parent summary not updated")
	}
	if !strings.Contains((*calls)[2].payload["text"].(string), "needs attention") {
		t.Fatal("parent has stale status")
	}
	event.Kind = "recovery"
	event.Message = "All replicas are ready."
	sendThreadEvent(t, restarted, app, "CONE", event)
	if (*calls)[3].payload["thread_ts"] != "1700000000.000001" || (*calls)[3].payload["reply_broadcast"] != false {
		t.Fatal("recovery must stay in the thread")
	}
	if !strings.Contains((*calls)[4].payload["text"].(string), "recovered") {
		t.Fatal("parent did not recover")
	}
}

func TestSlackThreadSeparatesContextAndDestination(t *testing.T) {
	ah, app, calls := slackFixture(t)
	event := cdNotification{Kind: "success", Environment: "staging", ContextID: "deployment/one", Message: "Healthy"}
	sendThreadEvent(t, ah, app, "CONE", event)
	event.ContextID = "deployment/two"
	sendThreadEvent(t, ah, app, "CONE", event)
	sendThreadEvent(t, ah, app, "CTWO", event)
	event.Environment = "production"
	sendThreadEvent(t, ah, app, "CONE", event)
	for _, call := range *calls {
		if call.method != "/api/chat.postMessage" || call.payload["thread_ts"] != nil {
			t.Fatal("unrelated rollout or destination reused a thread")
		}
	}
}

func TestSlackQuietSuccessOnlyUpdatesExistingSummary(t *testing.T) {
	ah, app, calls := slackFixture(t)
	event := cdNotification{Kind: "configuration-requested", Environment: "staging", ContextID: "configuration/one", Message: "Waiting"}
	sendThreadEvent(t, ah, app, "CONE", event)
	event.Kind = "success"
	event.SummaryOnly = true
	event.Message = "Healthy"
	sendThreadEvent(t, ah, app, "CONE", event)
	if len(*calls) != 2 || (*calls)[1].method != "/api/chat.update" {
		t.Fatal("quiet completion posted a reply")
	}
	event.ContextID = "configuration/unannounced"
	sendThreadEvent(t, ah, app, "CONE", event)
	if len(*calls) != 2 {
		t.Fatal("quiet completion created a new parent")
	}
}

func TestSlackSummaryRetryDoesNotDuplicateReply(t *testing.T) {
	ah, app, calls := slackFixture(t)
	event := cdNotification{Kind: "configuration-requested", Environment: "staging", ContextID: "configuration/one", Message: "Waiting"}
	sendThreadEvent(t, ah, app, "CONE", event)
	transport := ah.cdNotifications.client.Transport
	fail := true
	ah.cdNotifications.client.Transport = notificationTransport(func(req *http.Request) (*http.Response, error) {
		response, err := transport.RoundTrip(req)
		if fail && req.URL.Path == "/api/chat.update" {
			response.Body.Close()
			return notificationResponse(200, `{"ok":false,"error":"internal_error"}`), nil
		}
		return response, err
	})
	ctx := context.Background()
	key := configRolloutKey(app.ProjectName, app.Name, event.Environment)
	event.Kind = "failure"
	event.Message = "Stuck"
	_ = mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool { return queueCD(state, key, app, event) })
	entry, _ := ah.claimCDEntry(ctx)
	err := ah.deliverSlackEntry(ctx, app, "fake-token", "CONE", entry)
	if err == nil {
		t.Fatal("summary failure was ignored")
	}
	ah.finishCDEntry(ctx, *entry, err)
	state, _ := loadCDOutbox(ctx, ah.kubeClient)
	if state.Pending[key].SlackReplyTS == "" || state.Pending[key].SlackDelivered {
		t.Fatal("reply checkpoint missing")
	}
	fail = false
	_ = mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		e := state.Pending[key]
		e.NextAttempt = time.Time{}
		state.Pending[key] = e
		return true
	})
	retry, _ := ah.claimCDEntry(ctx)
	if err := ah.deliverSlackEntry(ctx, app, "fake-token", "CONE", retry); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 4 || (*calls)[3].method != "/api/chat.update" {
		t.Fatal("retry duplicated the reply")
	}
}

func TestSlackPayloadUsesCompactLiteralBoundedText(t *testing.T) {
	event := cdNotification{Kind: "failure", Environment: "production", Message: strings.Repeat("💥", 4000) + " <!channel>", URLs: []string{"javascript:alert(1)", "https://ship.example/app"}}
	payload := slackPayload(&domain.App{ProjectName: "demo", Name: "<@U123>"}, event, "CONE")
	if payload["mrkdwn"] != false || payload["parse"] != "none" {
		t.Fatal("automatic formatting enabled")
	}
	blocks := payload["blocks"].([]any)
	if len(blocks) != 2 || blocks[0].(map[string]any)["accessory"] != nil {
		t.Fatal("expected one compact section and link actions")
	}
	section := blocks[0].(map[string]any)
	if section["type"] != "rich_text" {
		t.Fatal("missing rich text")
	}
	elements := section["elements"].([]any)[0].(map[string]any)["elements"].([]any)
	var visible strings.Builder
	for _, raw := range elements {
		element := raw.(map[string]any)
		if element["type"] != "text" {
			t.Fatal("unexpected active element")
		}
		visible.WriteString(element["text"].(string))
	}
	if !strings.Contains(visible.String(), "<@U123>") || len([]rune(visible.String())) > 300 || !strings.HasPrefix(payload["text"].(string), visible.String()) {
		t.Fatal("unsafe, oversized or inconsistent preview")
	}
	actions := blocks[1].(map[string]any)["elements"].([]any)
	if len(actions) != 1 {
		t.Fatal("unsafe link included")
	}
}

func TestSlackThreadRetentionIsBounded(t *testing.T) {
	state := newCDOutbox()
	for i := 0; i < slackThreadLimit+10; i++ {
		entry := cdOutboxEntry{SlackThreadKey: fmt.Sprint(i), SlackThread: &slackThread{TS: fmt.Sprint(i)}}
		persistSlackProgress(state, &cdOutboxEntry{}, entry)
	}
	if len(state.SlackThreads) != slackThreadLimit {
		t.Fatal("thread state is unbounded")
	}
}

func TestSlackDeletedParentStartsFreshOnRetry(t *testing.T) {
	ah, app, calls := slackFixture(t)
	event := cdNotification{Kind: "success", Environment: "staging", ContextID: "deployment/one", Message: "Healthy"}
	sendThreadEvent(t, ah, app, "CONE", event)
	transport := ah.cdNotifications.client.Transport
	missing := true
	ah.cdNotifications.client.Transport = notificationTransport(func(req *http.Request) (*http.Response, error) {
		response, err := transport.RoundTrip(req)
		if missing {
			response.Body.Close()
			return notificationResponse(200, `{"ok":false,"error":"thread_not_found"}`), nil
		}
		return response, err
	})
	ctx := context.Background()
	key := notificationKey(app, event)
	event.Kind = "failure"
	event.Message = "Readiness failed"
	_ = mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool { return queueCD(state, key, app, event) })
	entry, _ := ah.claimCDEntry(ctx)
	err := ah.deliverSlackEntry(ctx, app, "fake-token", "CONE", entry)
	if err == nil {
		t.Fatal("missing parent must trigger retry")
	}
	ah.finishCDEntry(ctx, *entry, err)
	state, _ := loadCDOutbox(ctx, ah.kubeClient)
	if len(state.SlackThreads) != 0 || state.Pending[key].SlackThread != nil {
		t.Fatal("missing parent was retained")
	}
	missing = false
	_ = mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		e := state.Pending[key]
		e.NextAttempt = time.Time{}
		state.Pending[key] = e
		return true
	})
	retry, _ := ah.claimCDEntry(ctx)
	if err := ah.deliverSlackEntry(ctx, app, "fake-token", "CONE", retry); err != nil {
		t.Fatal(err)
	}
	if (*calls)[2].payload["thread_ts"] != nil {
		t.Fatal("retry used deleted parent")
	}
}

func TestSlackInvalidBlocksFallsBackToText(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		var payload map[string]any
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			return notificationResponse(200, `{"ok":false,"error":"invalid_blocks"}`), nil
		}
		if payload["blocks"] != nil || !strings.Contains(payload["text"].(string), "Needs attention") {
			t.Fatal("missing compact text fallback")
		}
		return notificationResponse(200, `{"ok":true,"channel":"CONE","ts":"1.0"}`), nil
	})}
	_, err := sendSlackMessage(context.Background(), client, "fake-token", "chat.postMessage", slackPayload(&domain.App{Name: "api"}, cdNotification{Kind: "failure", Message: "Needs attention"}, "CONE"))
	if err != nil || calls != 2 {
		t.Fatalf("text fallback: calls=%d err=%v", calls, err)
	}
}

func TestSlackRecoveryKeepsFailedContextAcrossNewRelease(t *testing.T) {
	state, obs := observationFixture()
	obs.release = "v1"
	applyCDObservation(state, obs)
	failedContext := state.Pending[obs.key].Event.ContextID
	previous := state.Observed[obs.key]
	previous.FailureNotified = true
	state.Observed[obs.key] = previous
	obs.release = "v2"
	obs.failed = false
	obs.healthy = true
	obs.terminal = false
	obs.state = "healthy/v2"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.ContextID != failedContext || state.Pending[obs.key].Event.Kind != "recovery" {
		t.Fatal("recovery left the failed deployment thread")
	}
	if state.Observed[obs.key].ContextID == failedContext {
		t.Fatal("new release reused the previous rollout identity")
	}
}

func TestConfigurationQuietCompletionQueuesSummary(t *testing.T) {
	state, key, rollout, app, env, now := configFixture()
	state.SlackThreads["parent"] = slackThread{OutboxKey: key, ContextID: "configuration/" + rollout.ID, TS: "1.0", UpdatedAt: now}
	env.Status.LastDeployed = now.Add(time.Minute).Format(time.RFC3339)
	applyConfigurationObservation(state, key, rollout, app, env, false, 5*time.Minute, now.Add(2*time.Minute))
	event := state.Pending[key].Event
	if event.Kind != "success" || !event.SummaryOnly || event.ContextID != "configuration/"+rollout.ID {
		t.Fatal("quiet completion failed to refresh summary")
	}
}

func TestCompactRecoveryForPreviouslyAlertedStage(t *testing.T) {
	app := &domain.App{ProjectName: "voiceai", Name: "telephony", TargetProject: "telephony"}
	for _, env := range []string{"staging", "production"} {
		state := newCDOutbox()
		stage := KargoStageStatusResult{EnvName: env, StageName: "telephony-" + env, Health: "Healthy", CurrentFreight: "b6ebd77a9ab62cbe6824faa797a5ec24fe2b3153"}
		old := stageCDObservation(app, stage)
		applyCDObservation(state, old)
		prev := state.Observed[old.key]
		prev.FailureNotified = true
		state.Observed[old.key] = prev
		stage.Phase = "Steady"
		now := stageCDObservation(app, stage)
		applyCDObservation(state, now)
		event := state.Pending[old.key].Event
		if event.Kind != "recovery" || event.ContextID != prev.ContextID {
			t.Fatalf("unexpected reply %+v", event)
		}
		payload := slackPayload(app, event, "CONE")
		want := "✅ Deployment recovered · telephony · " + env + "\nFreight b6ebd77a"
		if payload["text"] != want || len(payload["blocks"].([]any)) != 1 {
			t.Fatalf("unexpected payload %v", payload)
		}
		delete(state.Pending, old.key)
		applyCDObservation(state, now)
		if len(state.Pending) > 0 {
			t.Fatal("duplicate recovery")
		}
	}
}

func TestSlackDeploymentStyles(t *testing.T) {
	payload := slackPayload(&domain.App{TargetProject: "telephony"}, cdNotification{Kind: "failure", Environment: "production", Tag: "b9a9524", Actor: "alice", SlackDetail: "Waiting 10m · Freight b6ebd77a · <!channel>"}, "C1")
	raw, _ := json.Marshal(payload["blocks"])
	var blocks []struct {
		Elements []struct {
			Elements []struct {
				Type, Text string
				Style      map[string]bool
			}
		}
	}
	if err := json.Unmarshal(raw, &blocks); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"⚠️ Deployment needs attention": "bold", "telephony": "bold", "production": "code", "b9a9524": "code", "alice": "italic", "Waiting 10m": "bold", "b6ebd77a": "code"}
	for _, el := range blocks[0].Elements[0].Elements {
		if el.Type != "text" {
			t.Fatal("unexpected active element")
		}
		if style, ok := want[el.Text]; ok && el.Style[style] {
			delete(want, el.Text)
		}
	}
	if len(want) > 0 {
		t.Fatalf("missing styles %v", want)
	}
}

func TestPreviewRemovalPostsSeparately(t *testing.T) {
	ah, app, calls := slackFixture(t)
	event := cdNotification{Environment: "pr-6269", PullRequest: 6269, Kind: "success", ContextID: "deployment/first"}
	sendThreadEvent(t, ah, app, "CONE", event)
	event.Kind = "preview-deleted"
	event.Removal = &previewRemoval{}
	sendThreadEvent(t, ah, app, "CONE", event)
	if len(*calls) != 2 || (*calls)[1].payload["thread_ts"] != nil || !strings.Contains(fmt.Sprint((*calls)[1].payload["text"]), "Preview removed") {
		t.Fatal(*calls)
	}
}
