package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
	"k8s.io/apimachinery/pkg/util/uuid"
)

// Configuration rollouts have their own identity: a secret refresh or ConfigMap
// change can replace pods without creating a new Kargo freight or image tag.
// Tracking metadata contains no configuration keys or values.
type configRollout struct {
	ID, Project, App, Environment, URL string
	Release                            string
	Actor                              string
	RequestedAt, ChangedAt             time.Time
	ProgressObserved                   bool
	Alerted                            bool
}

func configRolloutKey(project, app, env string) string {
	return project + "/" + app + "/configuration/" + env
}

func isConfigurationKey(key string) bool {
	parts := strings.SplitN(key, "/", 4)
	return len(parts) == 4 && parts[2] == "configuration"
}

func configurationRolloutEnabled(app *domain.App, env string) bool {
	override := app.Spec.EnvironmentDefaults[env]
	return (override.Deploy == nil || *override.Deploy) && (override.Suspend == nil || !*override.Suspend)
}

// Keep an in-flight send leased, but discard queued successors when its rollout
// is removed or suspended so they cannot be delivered after cancellation.
func clearConfigurationRollout(state *cdOutbox, key string, now time.Time) {
	delete(state.Configuration, key)
	delete(state.Observed, key)
	pending, exists := state.Pending[key]
	if !exists {
		return
	}
	if !pending.LeaseUntil.After(now) {
		delete(state.Pending, key)
	} else {
		pending.Successor = nil
		state.Pending[key] = pending
	}
}

// configurationChanged is called only after a successful app-scoped write.
// A request means reconciliation is expected, not that pods have already rolled.
func (ah *appHandler) configurationChanged(r *http.Request, matches func(*domain.AppEnvironment) bool) {
	if ah.kubeClient == nil || ah.orgProvider == nil {
		return
	}
	now := time.Now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	org, err := ah.orgProvider.GetOrg(ctx)
	if err != nil || org == nil || !org.Integrations.Slack.Enabled {
		return
	}
	project, name := r.PathValue("project"), r.PathValue("app")
	if project == "" || name == "" {
		return
	}
	app, err := ah.appStore.GetApp(ctx, project, name)
	if err != nil {
		return
	}
	envs, err := ah.appStore.ListAppEnvironments(ctx, project, name)
	if err != nil {
		return
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	link := scheme + "://" + r.Host + "/projects/" + url.PathEscape(project) + "/apps/" + url.PathEscape(name)
	err = mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		changed := false
		for _, env := range envs {
			if !matches(env) {
				continue
			}
			if !configurationRolloutEnabled(app, env.EnvName) {
				continue
			}
			key := configRolloutKey(project, name, env.EnvName)
			previous, exists := state.Configuration[key]
			// Consecutive variable and secret requests from one batch share a rollout.
			// Keep the original deadline within the coalescing window. Later saves
			// start a fresh rollout, even if the preceding rollout was stuck.
			if exists && now.Sub(previous.RequestedAt) < 30*time.Second && previous.Actor == notificationActor(r.Context()) {
				previous.ChangedAt = now
				previous.ProgressObserved = false
				state.Configuration[key] = previous
				changed = true
				continue
			}
			if !exists && len(state.Configuration) >= cdOutboxLimit {
				continue
			}
			release := ""
			if env.Release != nil {
				release = env.Release.Tag
			}
			if release == "" {
				event := cdNotification{Environment: env.EnvName, PullRequest: env.PullRequest}
				if env.EnvType == domain.AppEnvPreview {
					event.Kind = "preview-status"
				}
				release = state.Observed[notificationKey(app, event)].Release
			}
			rollout := configRollout{Actor: notificationActor(r.Context()), Release: release, ID: string(uuid.NewUUID()), Project: project, App: name, Environment: env.EnvName, URL: link, RequestedAt: now, ChangedAt: now}
			event := cdNotification{Actor: rollout.Actor, ContextID: "configuration/" + rollout.ID, Kind: "configuration-requested", Environment: env.EnvName, URLs: []string{link}, Message: "Configuration updated; waiting for configuration reconciliation and workload rollout. ArgoCD or External Secrets may still be syncing."}
			if !queueCD(state, key, app, event) {
				continue
			}
			// Briefly coalesce consecutive saves before delivering the request notice.
			entry := state.Pending[key]
			if entry.Successor != nil {
				entry.Successor.NextAttempt = now.Add(30 * time.Second)
			} else {
				entry.NextAttempt = now.Add(30 * time.Second)
			}
			state.Pending[key] = entry
			state.Configuration[key] = rollout
			changed = true
		}
		return changed
	})
	if err != nil {
		slog.Warn("Configuration rollout tracking could not be saved", "project", project, "app", name)
	}
}

func (ah *appHandler) appVariablesChanged(r *http.Request) {
	scope := r.PathValue("env")
	previewBand := strings.HasSuffix(r.URL.Path, "/preview-envconfig")
	ah.configurationChanged(r, func(env *domain.AppEnvironment) bool {
		if previewBand {
			return env.EnvType == domain.AppEnvPreview && env.BaseEnv == scope
		}
		if scope == domain.PreviewOverrideKey {
			return env.EnvType == domain.AppEnvPreview
		}
		// Base environment configuration is inherited by previews.
		return scope == "" || env.EnvName == scope || env.BaseEnv == scope
	})
}

func (ah *appHandler) appSecretsChanged(r *http.Request, scope secrets.Scope) {
	ah.configurationChanged(r, func(env *domain.AppEnvironment) bool {
		switch scope.Kind {
		case secrets.ScopeGlobal:
			return true
		case secrets.ScopeEnv, secrets.ScopeCluster:
			return env.EnvName == scope.Env || env.BaseEnv == scope.Env
		case secrets.ScopePreview:
			return env.EnvType == domain.AppEnvPreview && env.BaseEnv == scope.Env
		case secrets.ScopeValidation:
			return env.EnvName == domain.ManagedValidationEnv && env.BaseEnv == scope.Env
		case secrets.ScopePreviewPR:
			return env.EnvName == scope.Preview
		}
		return false
	})
}

// observeConfigurationRollouts also covers stable Kargo environments, which the
// normal runtime notifier skips. Healthy old pods alone never complete a save.
func (ah *appHandler) observeConfigurationRollouts(ctx context.Context, org *rbac.Org) map[string]configRollout {
	active := map[string]configRollout{}
	state, err := loadCDOutbox(ctx, ah.kubeClient)
	if err != nil {
		return active
	}
	for key, rollout := range state.Configuration {
		active[key] = rollout
		app, err := ah.appStore.GetApp(ctx, rollout.Project, rollout.App)
		if err != nil {
			continue
		}
		envs, err := ah.appStore.ListAppEnvironments(ctx, rollout.Project, rollout.App)
		if err != nil {
			continue
		}
		var env *domain.AppEnvironment
		for _, candidate := range envs {
			if candidate.EnvName == rollout.Environment {
				copy := *candidate
				env = &copy
				break
			}
		}
		if env == nil || !configurationRolloutEnabled(app, rollout.Environment) {
			_ = mutateCDOutbox(ctx, ah.kubeClient, func(latest *cdOutbox) bool {
				if latest.Configuration[key].ID != rollout.ID {
					return false
				}
				clearConfigurationRollout(latest, key, time.Now())
				return true
			})
			continue
		}
		env.Status = domain.AppRuntimeStatus{Phase: domain.StatusUnknown}
		ah.enrichEnvBounded(ctx, app.Name, env)
		err = mutateCDOutbox(ctx, ah.kubeClient, func(latest *cdOutbox) bool {
			current, ok := latest.Configuration[key]
			if !ok || current.ID != rollout.ID || !current.ChangedAt.Equal(rollout.ChangedAt) {
				return false
			}
			return applyConfigurationObservation(latest, key, current, app, env, org.Integrations.Slack.NotifyOnSuccess, deploymentAlertDelay(app, org.Integrations.Slack), time.Now())
		})
		if err != nil {
			slog.Warn("Configuration rollout observation could not be saved")
		}
	}
	return active
}

func applyConfigurationObservation(state *cdOutbox, key string, rollout configRollout, app *domain.App, env *domain.AppEnvironment, success bool, delay time.Duration, now time.Time) bool {
	previous := rollout
	if env.Status.Phase == domain.StatusProgressing {
		rollout.ProgressObserved = true
	}
	// Coalesce notifications, not observations: a fast rollout may finish
	// within this window and never provide another progress sample.
	if now.Sub(rollout.ChangedAt) < 30*time.Second {
		state.Configuration[key] = rollout
		return previous != rollout
	}
	deployed, _ := time.Parse(time.RFC3339, env.Status.LastDeployed)
	healthy := env.Status.Phase == domain.StatusHealthy && (rollout.ProgressObserved || deployed.After(rollout.ChangedAt))
	if delay <= 0 {
		delay = cdDeploymentGracePeriod
	}
	event := runtimeCDObservation(app, env).event
	event.ContextID = "configuration/" + rollout.ID
	event.Actor = rollout.Actor
	event.PullRequest = 0 // Configuration notifications belong in Slack, not PR comments.
	event.URLs = []string{rollout.URL}
	if healthy {
		pending := state.Pending[key]
		if pendingFailure(pending) && pending.LeaseUntil.After(now) {
			return false
		}
		notified := state.Observed[key].FailureNotified
		quietSummary := !success && !notified && hasSlackThread(state, key, event.ContextID, now)
		if success || notified || quietSummary {
			event.SummaryOnly = quietSummary
			event.Kind = "success"
			if notified {
				event.Kind = "recovery"
			}
			event.Message = "Configuration rollout is healthy. " + event.Message
			if !queueCD(state, key, app, event) {
				return false
			}
		}
		if !success && !notified && !quietSummary && !pending.LeaseUntil.After(now) {
			delete(state.Pending, key)
		}
		delete(state.Observed, key)
		delete(state.Configuration, key)
		return true
	}
	if now.Sub(rollout.RequestedAt) >= delay && !rollout.Alerted {
		event.Kind = "failure"
		if env.Status.Phase == domain.StatusHealthy {
			event.SlackDetail = "Waiting for workloads to apply the new configuration"
			event.Message = "Existing workloads are healthy, but a rollout of the updated configuration has not been observed."
		}
		event.SlackDetail = fmt.Sprintf("Unconfirmed after %dm · %s", int(now.Sub(rollout.RequestedAt)/time.Minute), event.SlackDetail)
		event.Message = fmt.Sprintf("Configuration rollout has not been confirmed healthy after %d minutes (alert threshold: %d minutes). ", int(now.Sub(rollout.RequestedAt)/time.Minute), int(delay/time.Minute)) + event.Message + "\nCheck ArgoCD sync, ExternalSecret refresh, and whether workloads reload configuration or have a restart controller configured."
		if !queueCD(state, key, app, event) {
			return false
		}
		rollout.Alerted = true
	}
	state.Configuration[key] = rollout
	return previous != rollout
}

// Metadata-only edits do not request a workload rollout. Match the same scopes
// as value publication, including preview-band overrides.
func (ah *appHandler) appConfigurationChanged(r *http.Request, req updateAppRequest) {
	all := req.Values != nil || req.RawValues != nil || req.Components != nil || req.ComponentValues != nil || req.ComponentEnvVars != nil || req.EnvRawValues != nil
	if req.PreviewOverride == nil && !all && len(req.ClusterOverrides) == 0 && len(req.EnvComponentValues) == 0 && len(req.EnvComponentEnvVars) == 0 {
		return
	}
	ah.configurationChanged(r, func(env *domain.AppEnvironment) bool {
		if previewValuesOnly(req) {
			return req.PreviewOverride.appliesTo(env)
		}
		if all {
			return env.EnvType != domain.AppEnvPreview
		}
		_, values := req.EnvComponentValues[env.EnvName]
		_, vars := req.EnvComponentEnvVars[env.EnvName]
		_, clusters := req.ClusterOverrides[env.EnvName]
		return values || vars || clusters
	})
}
