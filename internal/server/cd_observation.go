package server

import (
	"fmt"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
)

// stageCDObservation separates rollout progress from an explicit failed promotion.
// An idle stage with no release is waiting for a build/approval, not stuck syncing.
func stageCDObservation(app *domain.App, stage KargoStageStatusResult) cdLiveObservation {
	terminal := strings.EqualFold(stage.Phase, "Failed") || strings.EqualFold(stage.Phase, "Errored")
	healthy := strings.EqualFold(stage.Health, "Healthy") && strings.EqualFold(stage.Phase, "Steady") && stage.Issue == ""
	idle := stage.Issue == "" && (stage.Phase == "Idle" || stage.Phase == "Cleaning")
	active := stage.CurrentFreight != "" || strings.EqualFold(stage.Phase, "Promoting")
	failed := !idle && (terminal || stage.Issue != "" || strings.EqualFold(stage.Health, "Unhealthy") || (active && !healthy && !strings.EqualFold(stage.Health, "Suspended")))
	phase, health := stage.Phase, stage.Health
	if phase == "" {
		phase = "Awaiting status"
	}
	if health == "" {
		health = "Unknown"
	}
	message := "Waiting for deployment reconciliation; ArgoCD may still be syncing."
	if healthy {
		message = "Deployment is healthy."
	}
	if terminal {
		message = "The CD promotion reported a terminal failure."
	}
	message += fmt.Sprintf("\nStage: %s; phase: %s; health: %s.", stage.StageName, phase, health)
	if stage.CurrentFreight != "" {
		message += "\nRelease: " + stage.CurrentFreight
	}
	if stage.Issue != "" {
		message += "\nReported issue: " + notificationDetail(stage.Issue)
	}
	if !healthy {
		message += "\nNext: open this app and environment in Suparship → CD pipeline. Inspect the Kargo promotion step and ArgoCD Application sync conditions. If sync succeeded, check pod events, image pulls, readiness probes, and ExternalSecret status."
	}
	detail := phase
	if stage.CurrentFreight != "" {
		freight := stage.CurrentFreight
		if len(freight) == 40 && strings.Trim(freight, "0123456789abcdef") == "" {
			freight = freight[:8]
		}
		detail = "Freight " + freight
		if !healthy {
			detail += " · " + phase
		}
	}
	if stage.Issue != "" {
		detail += " · " + notificationDetail(stage.Issue)
	} else if !healthy && health != "Healthy" {
		detail += " · " + health
	}
	event := cdNotification{Environment: stage.EnvName, Message: message, SlackDetail: detail}
	return cdLiveObservation{kargoStage: true, idle: idle, promotion: stage.PromotionName, app: app, key: notificationKey(app, event), state: fmt.Sprintf("%s/%s/%s/%t", stage.Phase, stage.Health, stage.CurrentFreight, stage.Issue != ""), release: stage.CurrentFreight, event: event, failed: failed, healthy: healthy, terminal: terminal}
}

func runtimeCDObservation(app *domain.App, env *domain.AppEnvironment) cdLiveObservation {
	tag := ""
	if env.Release != nil {
		tag = env.Release.Tag
	}
	healthy := env.Status.Phase == domain.StatusHealthy
	failed := env.Status.Phase == domain.StatusDegraded || env.Status.Phase == domain.StatusProgressing || (tag != "" && (env.Status.Phase == domain.StatusUnknown || env.Status.Phase == domain.StatusNotDeployed))
	if ov, ok := app.Spec.EnvironmentDefaults[env.EnvName]; ok && ov.Deploy != nil && !*ov.Deploy {
		failed = false
	}
	timeline := previewTimeline(env)
	suffix := ""
	if timeline != nil {
		healthy = healthy && timeline.ReadyAt != nil
		failed = failed || timeline.FailedAt != nil
		suffix = fmt.Sprintf("/%d/%t/%t/%s", timeline.RequestedAt.UnixNano(), timeline.SyncedAt != nil, timeline.ReadyAt != nil, timeline.Failure)
	}
	message := "Deployment is reconciling; waiting for ArgoCD sync and ready workloads."
	if healthy {
		message = "Deployment is healthy."
	}
	message += fmt.Sprintf("\nWorkload status: %s; ready replicas: %d/%d.", env.Status.Phase, env.Status.Available, env.Status.Replicas)
	for i, diagnostic := range env.Status.Diagnostics {
		if i == 3 {
			break
		}
		message += "\n" + notificationDetail(diagnostic.Source+": "+diagnostic.Title)
		if diagnostic.Cluster != "" {
			message += " (cluster: " + diagnostic.Cluster + ")"
		}
		if diagnostic.Detail != "" {
			message += " — " + notificationDetail(diagnostic.Detail)
		}
		if diagnostic.Hint != "" {
			message += "\nSuggested action: " + notificationDetail(diagnostic.Hint)
		}
	}
	if !healthy {
		message += "\nNext: open this app and environment in Suparship → Deployments and Logs. Check ArgoCD sync errors, pod events/readiness, image pulls, and ExternalSecret status."
	}
	detail := fmt.Sprintf("%s · %d/%d ready", env.Status.Phase, env.Status.Available, env.Status.Replicas)
	if !healthy && len(env.Status.Diagnostics) > 0 {
		detail += " · " + notificationDetail(env.Status.Diagnostics[0].Title)
	}
	event := cdNotification{SlackDetail: detail, Environment: env.EnvName, Tag: tag, PullRequest: env.PullRequest, URLs: env.URLs, Message: message}
	deployed := env.Status.LastDeployed
	if env.EnvType == domain.AppEnvPreview {
		// Preview attempts are identified by the timeline or legacy release tag.
		deployed = ""
		event.Kind = "preview-status"
		event.PreviewCreatedAt = previewCreatedAt(env)
		event.Timeline = timeline
		event.Message += leaseMessage(env)
	}
	return cdLiveObservation{app: app, key: notificationKey(app, event), state: env.Status.Phase + "/" + tag + "/" + deployed + suffix, release: tag, event: event, failed: failed, healthy: healthy}
}

func notificationDetail(value string) string {
	// Keep notifications readable and bounded; full diagnostics remain in the app.
	value = strings.Join(strings.Fields(value), " ")
	text := []rune(value)
	if len(text) > 500 {
		return string(text[:500]) + "…"
	}
	return value
}
