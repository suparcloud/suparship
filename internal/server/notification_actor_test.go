package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/session"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestNotificationActorUsesAuthenticatedUsername(t *testing.T) {
	for _, name := range []string{"alice", "alice@example.com", ""} {
		ctx := context.WithValue(context.Background(), sessionCtxKey, &session.Session{Username: name})
		want := name
		if want == "" {
			want = "System"
		}
		if got := notificationActor(ctx); got != want {
			t.Fatalf("actor=%q, want %q", got, want)
		}
	}
	if notificationActor(context.Background()) != "System" {
		t.Fatal("missing system fallback")
	}
}

func TestConfigurationActorSurvivesRecoveryAndDifferentUser(t *testing.T) {
	store := newMemAppStore()
	store.addApp(&domain.App{ProjectName: "demo", Name: "api"})
	store.addEnv(&domain.AppEnvironment{EnvName: "staging", ProjectName: "demo", AppName: "api"})
	ah := &appHandler{appStore: store, kubeClient: kubefake.NewSimpleClientset(), orgProvider: &staticOrgProvider{org: &rbac.Org{Integrations: rbac.OrgIntegrations{Slack: rbac.SlackIntegration{Enabled: true}}}}}
	req := httptest.NewRequest("PUT", "https://ship.example/api/envconfig", nil)
	req.SetPathValue("project", "demo")
	req.SetPathValue("app", "api")
	req.SetPathValue("env", "staging")
	req = req.WithContext(context.WithValue(req.Context(), sessionCtxKey, &session.Session{Username: "alice"}))
	ah.appVariablesChanged(req)
	state, err := loadCDOutbox(context.Background(), ah.kubeClient)
	if err != nil {
		t.Fatal(err)
	}
	key := configRolloutKey("demo", "api", "staging")
	first := state.Configuration[key]
	channel := "C123"
	ah.appConfigurationChanged(req, updateAppRequest{SlackChannel: &channel})
	unchanged, err := loadCDOutbox(context.Background(), ah.kubeClient)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Configuration[key] != first {
		t.Fatal("metadata edit changed rollout")
	}
	if first.Actor != "alice" || state.Pending[key].Event.Actor != "alice" {
		t.Fatal("request lost actor")
	}
	req = req.WithContext(context.WithValue(req.Context(), sessionCtxKey, &session.Session{Username: "bob@example.com"}))
	ah.appVariablesChanged(req)
	state, err = loadCDOutbox(context.Background(), ah.kubeClient)
	if err != nil {
		t.Fatal(err)
	}
	rollout := state.Configuration[key]
	if rollout.ID == first.ID || rollout.Actor != "bob@example.com" {
		t.Fatal("different actors coalesced")
	}
	delete(state.Pending, key)
	state.Observed[key] = cdObservation{FailureNotified: true}
	env := &domain.AppEnvironment{EnvName: "staging", Status: domain.AppRuntimeStatus{Phase: domain.StatusHealthy, LastDeployed: rollout.ChangedAt.Add(time.Minute).Format(time.RFC3339)}}
	applyConfigurationObservation(state, key, rollout, &domain.App{ProjectName: "demo", Name: "api"}, env, false, time.Minute, rollout.ChangedAt.Add(2*time.Minute))
	event := state.Pending[key].Event
	if event.Kind != "recovery" || event.Actor != "bob@example.com" {
		t.Fatalf("recovery lost actor: %+v", event)
	}
}

func TestPromotionActorMatchesPromotionBeforeFreightChanges(t *testing.T) {
	ctx := context.WithValue(context.Background(), sessionCtxKey, &session.Session{Username: "alice"})
	ah := &appHandler{kubeClient: kubefake.NewSimpleClientset()}
	ah.recordPromotionActor(ctx, "demo", "api", &AppPromoteResponse{Destination: "prod", KargoPromotion: &KargoPromotionDTO{Name: "promote-2", Freight: "new"}})
	state, err := loadCDOutbox(context.Background(), ah.kubeClient)
	if err != nil {
		t.Fatal(err)
	}
	_, obs := observationFixture()
	obs.release = "old"
	obs.promotion = "promote-2"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Actor != "alice" {
		t.Fatal("failed promotion lost initiator before freight changed")
	}
	previous := state.Observed[obs.key]
	previous.FailureNotified = true
	state.Observed[obs.key] = previous
	delete(state.Pending, obs.key)
	obs.failed = false
	obs.terminal = false
	obs.healthy = true
	obs.state = "healthy"
	obs.release = "new"
	applyCDObservation(state, obs)
	if event := state.Pending[obs.key].Event; event.Kind != "recovery" || event.Actor != "alice" {
		t.Fatalf("recovery lost initiator: %+v", event)
	}
	delete(state.Pending, obs.key)
	obs.promotion = "automatic-3"
	obs.release = "third"
	obs.state = "failed"
	obs.failed = true
	obs.terminal = true
	obs.healthy = false
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Actor != "" {
		t.Fatal("automatic promotion inherited previous user")
	}
}

func TestSlackActorIsLiteralInSummaryAndReplies(t *testing.T) {
	for _, summary := range []bool{true, false} {
		payload := slackPayload(&domain.App{ProjectName: "demo", Name: "api"}, cdNotification{Actor: "alice@example.com", Kind: "failure"}, "C1", summary)
		raw, _ := json.Marshal(payload["blocks"])
		if !strings.Contains(string(raw), "alice@example.com") || !strings.Contains(payload["text"].(string), "Initiated by: alice@example.com") {
			t.Fatal("actor missing from visible or fallback text")
		}
	}
}
