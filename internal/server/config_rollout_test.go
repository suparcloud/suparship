package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/runtime"
	"github.com/suparcloud/suparship/internal/secrets"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func configFixture() (*cdOutbox, string, configRollout, *domain.App, *domain.AppEnvironment, time.Time) {
	now := time.Now().UTC().Truncate(time.Second)
	app := &domain.App{ProjectName: "demo", Name: "api"}
	env := &domain.AppEnvironment{EnvName: "staging", Status: domain.AppRuntimeStatus{Phase: domain.StatusHealthy, LastDeployed: now.Add(-time.Hour).Format(time.RFC3339)}}
	key := configRolloutKey("demo", "api", "staging")
	rollout := configRollout{ID: "change", Project: "demo", App: "api", Environment: "staging", RequestedAt: now, ChangedAt: now, URL: "https://ship.example/projects/demo/apps/api"}
	state := newCDOutbox()
	state.Configuration[key] = rollout
	return state, key, rollout, app, env, now
}

func TestConfigurationWaitsForRolloutAndAlertsOnce(t *testing.T) {
	state, key, rollout, app, env, now := configFixture()
	applyConfigurationObservation(state, key, rollout, app, env, true, 5*time.Minute, now.Add(time.Minute))
	if len(state.Configuration) != 1 || len(state.Pending) != 0 {
		t.Fatal("old healthy pods completed the rollout")
	}
	applyConfigurationObservation(state, key, state.Configuration[key], app, env, true, 5*time.Minute, now.Add(5*time.Minute))
	event := state.Pending[key]
	if event.Event.Kind != "failure" || !strings.Contains(event.Event.Message, "not been observed") || len(event.Event.URLs) != 1 {
		t.Fatalf("missing actionable timeout: %+v", event)
	}
	// Serialize/restore to exercise persistence, then ensure no duplicate alert.
	data, _ := json.Marshal(state)
	restored := newCDOutbox()
	if err := json.Unmarshal(data, restored); err != nil {
		t.Fatal(err)
	}
	applyConfigurationObservation(restored, key, restored.Configuration[key], app, env, true, 5*time.Minute, now.Add(6*time.Minute))
	if restored.Pending[key].ID != event.ID {
		t.Fatal("repeated timeout after restart")
	}
}

func TestConfigurationCompletionAndRecoveryPolicy(t *testing.T) {
	for _, success := range []bool{false, true} {
		for _, delivered := range []bool{false, true} {
			state, key, rollout, app, env, now := configFixture()
			rollout.Alerted = true
			state.Configuration[key] = rollout
			state.Observed[key] = cdObservation{FailureNotified: delivered}
			queueCD(state, key, app, cdNotification{Kind: "failure"})
			env.Status.LastDeployed = now.Add(time.Minute).Format(time.RFC3339)
			applyConfigurationObservation(state, key, rollout, app, env, success, time.Minute, now.Add(2*time.Minute))
			if len(state.Configuration) != 0 {
				t.Fatal("new healthy rollout did not complete")
			}
			event, exists := state.Pending[key]
			if exists != (success || delivered) {
				t.Fatalf("success=%v delivered=%v pending=%v", success, delivered, exists)
			}
			if delivered && event.Event.Kind != "recovery" {
				t.Fatal("missing recovery")
			}
		}
	}
}

func TestConfigurationObservedProgressCompletesWithoutTimestamp(t *testing.T) {
	state, key, rollout, app, env, now := configFixture()
	env.Status.Phase = domain.StatusProgressing
	applyConfigurationObservation(state, key, rollout, app, env, true, 10*time.Minute, now.Add(time.Minute))
	env.Status.Phase = domain.StatusHealthy
	applyConfigurationObservation(state, key, state.Configuration[key], app, env, true, 10*time.Minute, now.Add(2*time.Minute))
	if state.Pending[key].Event.Kind != "success" {
		t.Fatal("observed rollout should complete without timestamp")
	}
}

func TestConfigurationWritesCoalesceAndRespectScope(t *testing.T) {
	store := newMemAppStore()
	store.addApp(&domain.App{ProjectName: "demo", Name: "api"})
	store.addEnv(&domain.AppEnvironment{EnvName: "staging", ProjectName: "demo", AppName: "api"})
	store.addEnv(&domain.AppEnvironment{EnvName: "prod", ProjectName: "demo", AppName: "api"})
	client := kubefake.NewSimpleClientset()
	ah := &appHandler{appStore: store, kubeClient: client, orgProvider: &staticOrgProvider{org: &rbac.Org{Integrations: rbac.OrgIntegrations{Slack: rbac.SlackIntegration{Enabled: true}}}}}
	req := httptest.NewRequest("PUT", "https://ship.example/api/envconfig", strings.NewReader(`{"vars":{"PASSWORD":"never-send-this"}}`))
	req.SetPathValue("project", "demo")
	req.SetPathValue("app", "api")
	req.SetPathValue("env", "staging")
	ah.appVariablesChanged(req)
	first, err := loadCDOutbox(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	key := configRolloutKey("demo", "api", "staging")
	ah.appSecretsChanged(req, secrets.EnvScope("staging"))
	second, err := loadCDOutbox(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Configuration) != 1 || len(second.Pending) != 1 || second.Configuration[key].ID != first.Configuration[key].ID {
		t.Fatal("mixed save did not coalesce or wrong environment notified")
	}
	if second.Configuration[key].RequestedAt != first.Configuration[key].RequestedAt {
		t.Fatal("coalescing reset timeout")
	}
	data, _ := json.Marshal(second)
	if strings.Contains(string(data), "PASSWORD") || strings.Contains(string(data), "never-send-this") {
		t.Fatal("configuration leaked")
	}
	if second.Pending[key].Event.Kind != "configuration-requested" {
		t.Fatal("missing request notification")
	}
}

func TestConfigurationSaveHookIgnoresNoopAndRejectedWrite(t *testing.T) {
	store := newMemAppStore()
	store.addApp(&domain.App{ProjectName: "demo", Name: "api"})
	calls := 0
	handler := &envConfigHandler{appStore: store, onAppConfigurationChanged: func(*http.Request) { calls++ }}
	for _, body := range []string{`{"vars":{"LOG_LEVEL":"debug"}}`, `{"vars":{"LOG_LEVEL":"debug"}}`, `{"vars":{"bad-key":"x"}}`} {
		req := httptest.NewRequest("PUT", "/envconfig", strings.NewReader(body))
		req.SetPathValue("project", "demo")
		req.SetPathValue("app", "api")
		handler.handlePutAppEnvConfig(httptest.NewRecorder(), req)
	}
	if calls != 1 {
		t.Fatalf("got %d notifications for one actual change", calls)
	}
}

func TestConfigurationRecoveryWaitsForInflightFailure(t *testing.T) {
	state, key, rollout, app, env, now := configFixture()
	env.Status.LastDeployed = now.Add(time.Minute).Format(time.RFC3339)
	state.Pending[key] = cdOutboxEntry{Event: cdNotification{Kind: "failure"}, LeaseUntil: now.Add(3 * time.Minute)}
	applyConfigurationObservation(state, key, rollout, app, env, false, time.Minute, now.Add(2*time.Minute))
	if len(state.Configuration) != 1 {
		t.Fatal("lost recovery while failure delivery was still in flight")
	}
}

type configurationRuntime struct{ info runtime.RuntimeInfo }

func (p *configurationRuntime) GetServiceRuntime(context.Context, string, string) (*runtime.RuntimeInfo, error) {
	copy := p.info
	return &copy, nil
}

func TestConfigurationObserverReadsStableKargoWorkloads(t *testing.T) {
	state, key, rollout, app, env, now := configFixture()
	rollout.RequestedAt = now.Add(-2 * time.Minute)
	rollout.ChangedAt = rollout.RequestedAt
	state.Configuration[key] = rollout
	env.ProjectName = app.ProjectName
	env.AppName = app.Name
	env.Namespace = "demo-staging"
	store := newMemAppStore()
	store.addApp(app)
	store.addEnv(env)
	client := kubefake.NewSimpleClientset()
	if err := mutateCDOutbox(context.Background(), client, func(dst *cdOutbox) bool { *dst = *state; return true }); err != nil {
		t.Fatal(err)
	}
	org := &rbac.Org{Integrations: rbac.OrgIntegrations{Slack: rbac.SlackIntegration{Enabled: true, NotifyOnSuccess: true}}}
	provider := &configurationRuntime{info: runtime.RuntimeInfo{Status: runtime.StatusHealthy, Replicas: 1, Available: 1, LastDeployed: now.Format(time.RFC3339)}}
	ah := &appHandler{appStore: store, kubeClient: client, runtimeProvider: provider, orgProvider: &staticOrgProvider{org: org}}
	ah.observeConfigurationRollouts(context.Background(), org)
	result, err := loadCDOutbox(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Configuration) != 0 || result.Pending[key].Event.Kind != "success" {
		t.Fatalf("stable config rollout was not observed: %+v", result)
	}
}
