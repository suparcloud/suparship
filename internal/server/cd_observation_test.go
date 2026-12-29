package server

import (
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
)

func TestStageCDObservationReconciliationAndDiagnostics(t *testing.T) {
	app := &domain.App{Name: "api", ProjectName: "demo"}
	for _, stage := range []KargoStageStatusResult{
		{StageName: "api-staging", EnvName: "staging", Health: "Unknown", CurrentFreight: "release-1", Issue: "Application is OutOfSync"},
		{StageName: "api-staging", EnvName: "staging", Phase: "Promoting", Health: "Unknown"},
	} {
		obs := stageCDObservation(app, stage)
		state := newCDOutbox()
		start := time.Now()
		applyCDObservationAt(state, obs, start)
		applyCDObservationAt(state, obs, start.Add(5*time.Minute))
		if len(state.Pending) != 0 {
			t.Fatal("normal sync should stay quiet")
		}
		applyCDObservationAt(state, obs, start.Add(10*time.Minute))
		message := state.Pending[obs.key].Event.Message
		for _, want := range []string{"10 minutes", "api-staging", "ArgoCD", "Next:"} {
			if !strings.Contains(message, want) {
				t.Errorf("message lacks %q: %s", want, message)
			}
		}
		if stage.Issue != "" && !strings.Contains(message, stage.Issue) {
			t.Fatal("alert omitted reported blocker")
		}
		if strings.Contains(message, "phase: ;") {
			t.Fatal("empty phase shown")
		}
	}
}

func TestStageCDObservationIdleAndTerminal(t *testing.T) {
	app := &domain.App{Name: "api", ProjectName: "demo"}
	idle := stageCDObservation(app, KargoStageStatusResult{Health: "Unknown", Phase: "NotReady"})
	if idle.failed || idle.healthy {
		t.Fatal("waiting for first build is not a failed deployment")
	}
	failed := stageCDObservation(app, KargoStageStatusResult{Phase: "Failed", Issue: "Promotion step failed"})
	state := newCDOutbox()
	applyCDObservation(state, failed)
	if !strings.Contains(state.Pending[failed.key].Event.Message, "Deployment failed.") {
		t.Fatal("explicit failure should alert immediately")
	}
}

func TestRuntimeCDObservationStuckAndActionable(t *testing.T) {
	app := &domain.App{Name: "api", ProjectName: "demo"}
	env := &domain.AppEnvironment{EnvName: "preview-1", EnvType: domain.AppEnvPreview, PullRequest: 42,
		Status: domain.AppRuntimeStatus{Phase: domain.StatusProgressing, Available: 1, Replicas: 2,
			Diagnostics: []domain.Diagnostic{{Source: "argocd", Title: "Sync failed", Detail: "ImagePullBackOff", Hint: "Verify registry credentials", Cluster: "test"}}}}
	obs := runtimeCDObservation(app, env)
	if !obs.failed || obs.terminal || obs.event.Kind != "preview-status" {
		t.Fatalf("unexpected observation: %+v", obs)
	}
	for _, want := range []string{"1/2", "ImagePullBackOff", "Verify registry credentials", "cluster: test", "Next:"} {
		if !strings.Contains(obs.event.Message, want) {
			t.Errorf("missing %q", want)
		}
	}
	state := newCDOutbox()
	start := time.Now()
	applyCDObservationAt(state, obs, start)
	if state.Pending[obs.key].Event.Kind != "preview-status" {
		t.Fatal("progress should update the preview without a Slack failure")
	}
	applyCDObservationAt(state, obs, start.Add(10*time.Minute))
	if state.Pending[obs.key].Event.Kind != "failure" {
		t.Fatal("stuck progress did not escalate")
	}
}

func TestIdleStageDoesNotAlertOrRecoverOldFreight(t *testing.T) {
	app := &domain.App{Name: "api", ProjectName: "demo"}
	state := newCDOutbox()
	now := time.Now()
	stage := KargoStageStatusResult{EnvName: "validation", Phase: "Idle", Health: "Healthy", CurrentFreight: "old"}
	obs := stageCDObservation(app, stage)
	obs.successEnabled = true
	applyCDObservationAt(state, obs, now)
	applyCDObservationAt(state, obs, now.Add(time.Hour))
	if len(state.Pending) != 0 || !state.Observed[obs.key].UnhealthySince.IsZero() {
		t.Fatal("idle validation treated as stalled")
	}
	stage.Phase = "Failed"
	applyCDObservationAt(state, stageCDObservation(app, stage), now.Add(2*time.Hour))
	if state.Pending[obs.key].Event.Kind != "failure" {
		t.Fatal("missing terminal failure")
	}
	applyCDObservationAt(state, obs, now.Add(3*time.Hour))
	if len(state.Pending) != 0 {
		t.Fatal("stale failure pending after cleanup")
	}
	stage.Phase = "Steady"
	stage.CurrentFreight = "new"
	next := stageCDObservation(app, stage)
	next.successEnabled = true
	applyCDObservationAt(state, next, now.Add(4*time.Hour))
	if state.Pending[obs.key].Event.Kind != "success" {
		t.Fatal("next release missing success")
	}
}
