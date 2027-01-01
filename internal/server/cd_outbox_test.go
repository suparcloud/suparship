package server

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func observationFixture() (*cdOutbox, cdLiveObservation) {
	app := &domain.App{Name: "api", ProjectName: "demo"}
	return newCDOutbox(), cdLiveObservation{app: app, key: "demo/api/stage/prod", state: "Failed/Unhealthy/fr1", event: cdNotification{Environment: "prod", Message: "Check pipeline"}, failed: true, terminal: true}
}

func TestCDObservationTerminalOnceAndRestart(t *testing.T) {
	state, obs := observationFixture()
	if !applyCDObservation(state, obs) || len(state.Pending) != 1 {
		t.Fatal("first terminal failure should queue immediately")
	}
	id := state.Pending[obs.key].ID
	if applyCDObservation(state, obs) || state.Pending[obs.key].ID != id {
		t.Fatal("same terminal failure requeued")
	}
	client := kubefake.NewSimpleClientset()
	if err := mutateCDOutbox(context.Background(), client, func(dst *cdOutbox) bool { *dst = *state; return true }); err != nil {
		t.Fatal(err)
	}
	restored, err := loadCDOutbox(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if applyCDObservation(restored, obs) || restored.Pending[obs.key].ID != id {
		t.Fatal("restart requeued persisted failure")
	}
}

func TestCDObservationStabilizesAndRecoveryRequiresDelivery(t *testing.T) {
	state, obs := observationFixture()
	obs.terminal = false
	applyCDObservation(state, obs)
	if len(state.Pending) != 0 {
		t.Fatal("one degradation sample should not alert")
	}
	applyCDObservationAt(state, obs, state.Observed[obs.key].UnhealthySince.Add(cdDeploymentGracePeriod))
	if len(state.Pending) != 1 {
		t.Fatal("sustained degradation should alert after the grace period")
	}
	obs.failed = false
	obs.healthy = false
	obs.state = "Progressing/Unknown"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "failure" {
		t.Fatal("unknown must retain pending failure")
	}
	obs.healthy = true
	obs.state = "Steady/Healthy/fr1"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind == "recovery" {
		t.Fatal("undelivered failure must not recover")
	}
}

func TestCDObservationRecoveryLatchAcrossUnknown(t *testing.T) {
	state, obs := observationFixture()
	applyCDObservation(state, obs)
	delete(state.Pending, obs.key)
	previous := state.Observed[obs.key]
	previous.FailureNotified = true
	state.Observed[obs.key] = previous
	obs.failed = false
	obs.terminal = false
	obs.state = "Unknown"
	applyCDObservation(state, obs)
	if len(state.Pending) != 0 {
		t.Fatal("unknown is not recovery")
	}
	obs.failed = true
	obs.terminal = true
	obs.state = "Failed/Unhealthy/fr1"
	applyCDObservation(state, obs)
	if len(state.Pending) != 0 {
		t.Fatal("same incident must not alert again after unknown")
	}
	obs.failed = false
	obs.terminal = false
	obs.healthy = true
	obs.state = "Steady/Healthy/fr1"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "recovery" {
		t.Fatal("healthy after delivered failure must recover")
	}
}

func TestCDOutboxLeaseAndSuccessorPreserveOrder(t *testing.T) {
	ctx := context.Background()
	client := kubefake.NewSimpleClientset()
	ah := &appHandler{kubeClient: client}
	state, obs := observationFixture()
	applyCDObservation(state, obs)
	if err := mutateCDOutbox(ctx, client, func(dst *cdOutbox) bool { *dst = *state; return true }); err != nil {
		t.Fatal(err)
	}
	first, err := ah.claimCDEntry(ctx)
	if err != nil || first == nil {
		t.Fatalf("claim: %v %v", first, err)
	}
	secondReplica := &appHandler{kubeClient: client}
	if entry, err := secondReplica.claimCDEntry(ctx); err != nil || entry != nil {
		t.Fatalf("another replica claimed leased event: %v %v", entry, err)
	}
	if err := mutateCDOutbox(ctx, client, func(dst *cdOutbox) bool {
		return queueCD(dst, obs.key, obs.app, cdNotification{Kind: "recovery", Environment: "prod"})
	}); err != nil {
		t.Fatal(err)
	}
	loaded, _ := loadCDOutbox(ctx, client)
	if loaded.Pending[obs.key].ID != first.ID || loaded.Pending[obs.key].Successor == nil {
		t.Fatal("new event replaced in-flight entry")
	}
	first.SlackDelivered = true
	first.GitHubDelivered = true
	first.SlackAlertSent = true
	ah.checkpointCDEntry(ctx, *first)
	ah.finishCDEntry(ctx, *first, nil)
	next, err := secondReplica.claimCDEntry(ctx)
	if err != nil || next == nil || next.Event.Kind != "recovery" {
		t.Fatalf("successor not activated: %v %v", next, err)
	}
	loaded, _ = loadCDOutbox(ctx, client)
	if !loaded.Observed[obs.key].FailureNotified {
		t.Fatal("actual failure delivery lost with successor")
	}
}

func TestCDOutboxSkippedSlackIsNotFailureDelivery(t *testing.T) {
	ctx := context.Background()
	client := kubefake.NewSimpleClientset()
	ah := &appHandler{kubeClient: client}
	state, obs := observationFixture()
	applyCDObservation(state, obs)
	if err := mutateCDOutbox(ctx, client, func(dst *cdOutbox) bool { *dst = *state; return true }); err != nil {
		t.Fatal(err)
	}
	entry, _ := ah.claimCDEntry(ctx)
	entry.SlackDelivered = true
	ah.checkpointCDEntry(ctx, *entry)
	loaded, _ := loadCDOutbox(ctx, client)
	if loaded.Observed[obs.key].FailureNotified {
		t.Fatal("disabled Slack counted as a delivered failure")
	}
}

func TestCDOutboxRetriesRetainProviderCheckpointAndFailBounded(t *testing.T) {
	ctx := context.Background()
	client := kubefake.NewSimpleClientset()
	ah := &appHandler{kubeClient: client}
	state, obs := observationFixture()
	applyCDObservation(state, obs)
	if err := mutateCDOutbox(ctx, client, func(dst *cdOutbox) bool { *dst = *state; return true }); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := mutateCDOutbox(ctx, client, func(dst *cdOutbox) bool {
			e := dst.Pending[obs.key]
			e.NextAttempt = time.Time{}
			dst.Pending[obs.key] = e
			return true
		}); err != nil {
			t.Fatal(err)
		}
		entry, err := ah.claimCDEntry(ctx)
		if err != nil || entry == nil {
			t.Fatalf("claim retry %d: %v", i, err)
		}
		entry.GitHubDelivered = true
		ah.finishCDEntry(ctx, *entry, fmt.Errorf("provider rejected"))
	}
	loaded, _ := loadCDOutbox(ctx, client)
	entry := loaded.Pending[obs.key]
	if !entry.Failed || entry.Attempts != 5 || !entry.GitHubDelivered {
		t.Fatalf("unexpected final entry: %+v", entry)
	}
	if claimed, _ := ah.claimCDEntry(ctx); claimed != nil {
		t.Fatal("failed event retried forever")
	}
}

func TestCDObservationInitialHealthyPreviewUpdatesGitHub(t *testing.T) {
	state, obs := observationFixture()
	obs.failed = false
	obs.terminal = false
	obs.healthy = true
	obs.state = "healthy"
	obs.event.PullRequest = 42
	obs.event.Kind = "preview-status"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "preview-status" {
		t.Fatal("initial preview should upsert comment without successful Slack alert")
	}
}

func TestCDPreviewUnknownPreservesPendingFailure(t *testing.T) {
	state, obs := observationFixture()
	obs.event.PullRequest = 42
	applyCDObservation(state, obs)
	id := state.Pending[obs.key].ID
	obs.failed = false
	obs.terminal = false
	obs.state = "Unknown"
	obs.event.Kind = "preview-status"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].ID != id || state.Pending[obs.key].Event.Kind != "failure" {
		t.Fatal("intermediate preview state replaced pending failure")
	}
}

func TestCDQuietSuccessDoesNotConsumeOutboxCapacity(t *testing.T) {
	state, obs := observationFixture()
	obs.failed, obs.terminal, obs.healthy = false, false, true
	obs.state = "Steady/Healthy/fr1"
	applyCDObservation(state, obs)
	obs.state = "Steady/Healthy/fr2"
	applyCDObservation(state, obs)
	if len(state.Pending) != 0 {
		t.Fatal("opted-out success consumed alert queue capacity")
	}
	obs.successEnabled = true
	obs.state = "Steady/Healthy/fr3"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "success" {
		t.Fatal("opted-in success missing")
	}
}

func TestCDObservationGracePeriodSurvivesRestartAndStatusChanges(t *testing.T) {
	state, obs := observationFixture()
	obs.terminal = false
	obs.release = "release-1"
	start := time.Now().UTC().Truncate(time.Second)
	applyCDObservationAt(state, obs, start)
	for _, elapsed := range []time.Duration{30 * time.Second, 5 * time.Minute, 10*time.Minute - time.Second} {
		obs.state = fmt.Sprintf("Reconciling/%s", elapsed)
		applyCDObservationAt(state, obs, start.Add(elapsed))
		if len(state.Pending) != 0 {
			t.Fatalf("alert before grace period: %s", elapsed)
		}
	}
	client := kubefake.NewSimpleClientset()
	if err := mutateCDOutbox(context.Background(), client, func(dst *cdOutbox) bool { *dst = *state; return true }); err != nil {
		t.Fatal(err)
	}
	restored, err := loadCDOutbox(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	applyCDObservationAt(restored, obs, start.Add(10*time.Minute))
	event := restored.Pending[obs.key]
	if event.Event.Kind != "failure" || !strings.Contains(event.Event.Message, "10 minutes") {
		t.Fatalf("missing timed escalation: %+v", event)
	}
	applyCDObservationAt(restored, obs, start.Add(20*time.Minute))
	if restored.Pending[obs.key].ID != event.ID {
		t.Fatal("repeated failure was queued")
	}
}

func TestCDObservationHealthyAndNewReleaseResetGrace(t *testing.T) {
	for _, reset := range []string{"healthy", "new release"} {
		t.Run(reset, func(t *testing.T) {
			state, obs := observationFixture()
			obs.terminal = false
			obs.release = "release-1"
			start := time.Now().UTC()
			applyCDObservationAt(state, obs, start)
			if reset == "healthy" {
				obs.failed, obs.healthy = false, true
				applyCDObservationAt(state, obs, start.Add(8*time.Minute))
				obs.failed, obs.healthy = true, false
			} else {
				obs.release = "release-2"
			}
			applyCDObservationAt(state, obs, start.Add(9*time.Minute))
			applyCDObservationAt(state, obs, start.Add(10*time.Minute))
			if len(state.Pending) != 0 {
				t.Fatal("new rollout inherited expired grace period")
			}
			applyCDObservationAt(state, obs, start.Add(19*time.Minute))
			if state.Pending[obs.key].Event.Kind != "failure" {
				t.Fatal("new rollout never escalated")
			}
		})
	}
}

func TestCDObservationLegacySamplesStartGracePeriod(t *testing.T) {
	state, obs := observationFixture()
	obs.terminal = false
	state.Observed[obs.key] = cdObservation{State: obs.state, Failed: true}
	applyCDObservationAt(state, obs, time.Now())
	if len(state.Pending) != 0 || state.Observed[obs.key].UnhealthySince.IsZero() {
		t.Fatal("legacy observation must start a fresh grace period")
	}
}

func TestCDObservationNewReleaseDropsUnsentOldFailure(t *testing.T) {
	state, obs := observationFixture()
	obs.terminal = false
	obs.release = "release-1"
	start := time.Now()
	applyCDObservationAt(state, obs, start)
	applyCDObservationAt(state, obs, start.Add(10*time.Minute))
	if len(state.Pending) != 1 {
		t.Fatal("old release should have a queued alert")
	}
	obs.release = "release-2"
	applyCDObservationAt(state, obs, start.Add(11*time.Minute))
	if len(state.Pending) != 0 {
		t.Fatal("retry for previous release escaped the new rollout grace period")
	}
}

func TestCDObservationConsumedFailureDoesNotRequeue(t *testing.T) {
	state, obs := observationFixture()
	applyCDObservation(state, obs)
	// GitHub-only delivery (or disabled Slack) does not set FailureNotified.
	delete(state.Pending, obs.key)
	applyCDObservation(state, obs)
	if len(state.Pending) != 0 {
		t.Fatal("consumed failure requeued without a new incident")
	}
	obs.healthy, obs.failed, obs.terminal = true, false, false
	applyCDObservation(state, obs)
	obs.healthy, obs.failed, obs.terminal = false, true, true
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "failure" {
		t.Fatal("new incident after recovery must alert")
	}
}

func TestCDObservationConfiguredAlertDelay(t *testing.T) {
	for _, minutes := range []int{5, 20} {
		t.Run(fmt.Sprint(minutes), func(t *testing.T) {
			state, obs := observationFixture()
			obs.terminal = false
			obs.alertDelay = time.Duration(minutes) * time.Minute
			start := time.Now()
			applyCDObservationAt(state, obs, start)
			applyCDObservationAt(state, obs, start.Add(obs.alertDelay-time.Second))
			if len(state.Pending) != 0 {
				t.Fatal("alert before configured delay")
			}
			applyCDObservationAt(state, obs, start.Add(obs.alertDelay))
			if state.Pending[obs.key].Event.Kind != "failure" {
				t.Fatal("no alert at configured delay")
			}
		})
	}
}

func TestStageSuccessOncePerHealthyFreight(t *testing.T) {
	app := &domain.App{Name: "voiceai-lk-sh", ProjectName: "voiceai"}
	state := newCDOutbox()
	stage := KargoStageStatusResult{EnvName: "production", CurrentFreight: "69bd0e70-first", PromotionName: "one", Phase: "Steady", Health: "Healthy"}
	key := stageCDObservation(app, stage).key
	// Simulate an existing installation before the new field was introduced.
	state.Observed[key] = cdObservation{Release: stage.CurrentFreight, State: stageCDObservation(app, stage).state}
	poll := func(want string) {
		t.Helper()
		obs := stageCDObservation(app, stage)
		obs.successEnabled = true
		applyCDObservation(state, obs)
		if got := state.Pending[key].Event.Kind; got != want {
			t.Fatalf("stage %+v queued %q, want %q", stage, got, want)
		}
		delete(state.Pending, key)
	}
	stage.Phase = ""
	poll("")
	client := kubefake.NewSimpleClientset()
	if err := mutateCDOutbox(context.Background(), client, func(dst *cdOutbox) bool { *dst = *state; return true }); err != nil {
		t.Fatal(err)
	}
	restored, err := loadCDOutbox(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	state = restored
	stage.Phase = "Steady"
	poll("")
	stage.PromotionName = "retry"
	stage.Phase = "Promoting"
	poll("")
	stage.Phase = "Steady"
	poll("")
	stage.Health = "Unknown"
	stage.CurrentFreight = "69bd0e70-second"
	poll("")
	stage.Health = "Healthy"
	poll("success")
	poll("")
	stage.CurrentFreight = "69bd0e70-first"
	poll("success")
	stage.Phase = "Failed"
	poll("failure")
	prev := state.Observed[key]
	prev.FailureNotified = true
	state.Observed[key] = prev
	stage.Phase = "Steady"
	poll("recovery")
	poll("")
}

func TestPreviewSuccessOncePerAttempt(t *testing.T) {
	state, obs := observationFixture()
	now := time.Now()
	obs.event = cdNotification{Kind: "preview-status", Environment: "pr-6269", PullRequest: 6269, Timeline: &domain.PreviewTimeline{RequestedAt: now, ReadyAt: &now}}
	obs.key = notificationKey(obs.app, obs.event)
	obs.healthy, obs.successEnabled, obs.failed, obs.terminal = true, true, false, false
	obs.state, obs.release = "healthy/v1/first", "v1"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "success" {
		t.Fatal("missing first success")
	}
	delete(state.Pending, obs.key)
	obs.state = "healthy/v1/refreshed"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind == "success" {
		t.Fatal("duplicate after refresh")
	}
	obs.healthy, obs.failed, obs.state = false, true, "progressing"
	applyCDObservation(state, obs)
	obs.healthy, obs.failed, obs.state = true, false, "healthy/v1/again"
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "preview-status" {
		t.Fatal("transient dip should only update PR")
	}
	obs.event.Timeline = &domain.PreviewTimeline{RequestedAt: now.Add(time.Minute), ReadyAt: &now}
	applyCDObservation(state, obs)
	if state.Pending[obs.key].Event.Kind != "success" {
		t.Fatal("missing redeployment success")
	}
}
