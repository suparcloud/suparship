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
// No configuration names or values are persisted in the notification outbox.
type configRollout struct {
	ID, Project, App, Environment, URL string
	RequestedAt, ChangedAt             time.Time
	ProgressObserved                   bool
	Alerted                            bool
}

func configRolloutKey(project, app, env string) string {
	return project + "/" + app + "/configuration/" + env
}

// configurationChanged is called only after a successful app-scoped write.
// A request means reconciliation is expected, not that pods have already rolled.
func (ah *appHandler) configurationChanged(r *http.Request, matches func(*domain.AppEnvironment) bool) {
	if ah.kubeClient == nil || ah.orgProvider == nil {
		return
	}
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
	now := time.Now()
	err = mutateCDOutbox(ctx, ah.kubeClient, func(state *cdOutbox) bool {
		changed := false
		for _, env := range envs {
			if !matches(env) {
				continue
			}
			if override, ok := app.Spec.EnvironmentDefaults[env.EnvName]; ok && override.Deploy != nil && !*override.Deploy {
				continue
			}
			key := configRolloutKey(project, name, env.EnvName)
			previous, exists := state.Configuration[key]
			// Consecutive variable and secret requests from one batch share a rollout.
			// Keep the original deadline within the coalescing window. Later saves
			// start a fresh rollout, even if the preceding rollout was stuck.
			if exists && now.Sub(previous.RequestedAt) < 30*time.Second {
				previous.ChangedAt = now
				previous.ProgressObserved = false
				state.Configuration[key] = previous
				changed = true
				continue
			}
			if !exists && len(state.Configuration) >= cdOutboxLimit {
				continue
			}
			rollout := configRollout{ID: string(uuid.NewUUID()), Project: project, App: name, Environment: env.EnvName, URL: link, RequestedAt: now, ChangedAt: now}
			event := cdNotification{Kind: "configuration-requested", Environment: env.EnvName, URLs: []string{link}, Message: "Variables/secrets updated; waiting for configuration reconciliation and workload rollout. ArgoCD or External Secrets may still be syncing."}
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
func (ah *appHandler) observeConfigurationRollouts(ctx context.Context, org *rbac.Org) map[string]bool {
	active := map[string]bool{}
	state, err := loadCDOutbox(ctx, ah.kubeClient)
	if err != nil {
		return active
	}
	for key, rollout := range state.Configuration {
		active[notificationKey(&domain.App{ProjectName: rollout.Project, Name: rollout.App}, cdNotification{Environment: rollout.Environment})] = true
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
		override := app.Spec.EnvironmentDefaults[rollout.Environment]
		if env == nil || (override.Deploy != nil && !*override.Deploy) {
			_ = mutateCDOutbox(ctx, ah.kubeClient, func(latest *cdOutbox) bool {
				if latest.Configuration[key].ID != rollout.ID {
					return false
				}
				delete(latest.Configuration, key)
				delete(latest.Observed, key)
				if !latest.Pending[key].LeaseUntil.After(time.Now()) {
					delete(latest.Pending, key)
				}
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
	// Allow the separate writes in a mixed batch to settle before observing it.
	if now.Sub(rollout.ChangedAt) < 30*time.Second {
		return false
	}
	if env.Status.Phase == domain.StatusProgressing {
		rollout.ProgressObserved = true
	}
	deployed, _ := time.Parse(time.RFC3339, env.Status.LastDeployed)
	healthy := env.Status.Phase == domain.StatusHealthy && (rollout.ProgressObserved || deployed.After(rollout.ChangedAt))
	if delay <= 0 {
		delay = cdDeploymentGracePeriod
	}
	event := runtimeCDObservation(app, env).event
	event.PullRequest = 0 // Configuration notifications belong in Slack, not PR comments.
	event.URLs = []string{rollout.URL}
	if healthy {
		pending := state.Pending[key]
		if pending.Event.Kind == "failure" && pending.LeaseUntil.After(now) {
			return false
		}
		notified := state.Observed[key].FailureNotified
		if success || notified {
			event.Kind = "success"
			if notified {
				event.Kind = "recovery"
			}
			event.Message = "Configuration rollout is healthy. " + event.Message
			if !queueCD(state, key, app, event) {
				return false
			}
		}
		if !success && !notified && !pending.LeaseUntil.After(now) {
			delete(state.Pending, key)
		}
		delete(state.Observed, key)
		delete(state.Configuration, key)
		return true
	}
	if now.Sub(rollout.RequestedAt) >= delay && !rollout.Alerted {
		event.Kind = "failure"
		if env.Status.Phase == domain.StatusHealthy {
			event.Message = "Existing workloads are healthy, but a rollout of the updated configuration has not been observed."
		}
		event.Message = fmt.Sprintf("Configuration rollout has not been confirmed healthy after %d minutes (alert threshold: %d minutes). ", int(now.Sub(rollout.RequestedAt)/time.Minute), int(delay/time.Minute)) + event.Message + "\nCheck ArgoCD sync, ExternalSecret refresh, and whether workloads reload configuration or have a restart controller configured."
		if !queueCD(state, key, app, event) {
			return false
		}
		rollout.Alerted = true
	}
	state.Configuration[key] = rollout
	return previous != rollout
}
