package server

import (
	"context"
	"fmt"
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
	applyCDObservation(state, obs)
	if len(state.Pending) != 1 {
		t.Fatal("second degradation should alert")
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
