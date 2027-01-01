package server

import (
	"context"
	"fmt"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type previewRemoval struct {
	Started, Finished time.Time
	Services          []string
}

func previewTimeline(env *domain.AppEnvironment) *domain.PreviewTimeline {
	if env.PreviewLease == nil {
		return nil
	}
	return env.PreviewLease.Timeline
}

// Require a fresh observation for every selected service. A redeploy may
// initially see healthy Applications left over from the previous revision.
func previewSync(items []unstructured.Unstructured, app *domain.App, env *domain.AppEnvironment, now time.Time) (*time.Time, string) {
	t := previewTimeline(env)
	required := map[string]bool{}
	for _, name := range env.PreviewLease.Services {
		required[name] = true
	}
	latest := *t.PublishedAt
	for i := range items {
		obj := &items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		name := obj.GetName()
		base := app.Name + "-" + env.EnvName
		var matched []string
		if name == base {
			matched = env.PreviewLease.Services
		} else {
			for service := range required {
				if name == base+"-"+service {
					matched = append(matched, service)
				}
			}
		}
		if len(matched) == 0 {
			continue
		}
		field := func(path ...string) string {
			v, _, _ := unstructured.NestedString(obj.Object, append([]string{"status"}, path...)...)
			return v
		}
		finished, _ := time.Parse(time.RFC3339Nano, field("operationState", "finishedAt"))
		reconciled, _ := time.Parse(time.RFC3339Nano, field("reconciledAt"))
		phase := field("operationState", "phase")
		if finished.After(t.RequestedAt) && (phase == "Error" || phase == "Failed") {
			return nil, "Argo CD sync failed for " + name
		}
		if field("sync", "status") != "Synced" || phase == "Running" {
			continue
		}
		at := finished
		if phase != "Succeeded" || at.Before(*t.PublishedAt) {
			at = reconciled
		}
		if at.Before(*t.PublishedAt) || at.After(now) {
			continue
		}
		if at.After(latest) {
			latest = at
		}
		for _, service := range matched {
			delete(required, service)
		}
	}
	if len(required) > 0 || len(env.PreviewLease.Services) == 0 {
		return nil, ""
	}
	return &latest, ""
}

func previewReady(env *domain.AppEnvironment) bool {
	if env.Status.Phase != domain.StatusHealthy {
		return false
	}
	if len(env.Status.Components) == 0 {
		return len(env.PreviewLease.Services) == 1
	}
	for _, name := range env.PreviewLease.Services {
		found := false
		for _, c := range env.Status.Components {
			if c.Component == name && c.Phase == domain.StatusHealthy && (env.Release == nil || env.Release.Tag == "" || c.Tag == "" || c.Tag == env.Release.Tag) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (ah *appHandler) observePreviewTimeline(ctx context.Context, app *domain.App, env *domain.AppEnvironment) error {
	t := previewTimeline(env)
	if t == nil || t.ReadyAt != nil || t.PublishedAt == nil {
		return nil
	}
	now := time.Now().UTC()
	next := *t
	failure := ""
	if t.SyncedAt == nil {
		if reader, ok := ah.argoAppGate.(environmentApplicationReader); ok {
			items, err := reader.EnvironmentApplications(ctx, app.ProjectName, app.Name, env.EnvName)
			if err != nil {
				return err
			}
			next.SyncedAt, failure = previewSync(items, app, env, now)
		} else if previewReady(env) {
			next.ReadyAt = &now
		}
	}
	if next.SyncedAt != nil {
		if previewReady(env) {
			next.ReadyAt = &now
		} else if env.Status.Phase == domain.StatusDegraded {
			failure = "Workload readiness failed"
		}
	}
	if failure != "" && failure != next.Failure {
		next.FailedAt = &now
		next.Failure = failure
	}
	if next.ReadyAt != nil || (next.SyncedAt != nil && t.SyncedAt == nil) {
		if failure == "" {
			next.FailedAt = nil
			next.Failure = ""
		}
	}
	if next == *t {
		return nil
	}
	// Re-read under the lease lock so a stale observation cannot resurrect a
	// deleted preview, undo an extension or overwrite a more recent deployment.
	ctx, unlock, err := ah.lockPreview(kube.WorkspaceWrite(ctx), app.ProjectName, app.Name, env.EnvName)
	if err != nil {
		return err
	}
	defer unlock()
	stored, err := ah.appStore.GetAppEnvironment(ctx, app.ProjectName, app.Name, env.EnvName)
	if err != nil {
		return err
	}
	current := previewTimeline(stored)
	if current == nil || !current.RequestedAt.Equal(t.RequestedAt) || current.ReadyAt != nil || (current.SyncedAt != nil && t.SyncedAt == nil) {
		return fmt.Errorf("preview changed during observation")
	}
	lease := *stored.PreviewLease
	lease.Timeline = &next
	updated := *stored
	updated.PreviewLease = &lease
	if err := ah.appStore.SaveAppEnvironment(ctx, app.ProjectName, &updated); err != nil {
		return err
	}
	env.PreviewLease = &lease
	return nil
}

type previewStep struct{ label, duration string }

func elapsed(start, end time.Time) string {
	if end.Before(start) {
		return "—"
	}
	if end.Sub(start) < time.Second {
		return "<1s"
	}
	return end.Sub(start).Round(time.Second).String()
}

func previewSteps(e cdNotification) []previewStep {
	var steps []previewStep
	add := func(label, duration string) { steps = append(steps, previewStep{label, duration}) }
	if t := e.Timeline; t != nil {
		start := t.RequestedAt
		for _, step := range []struct {
			name string
			end  *time.Time
		}{{"GitOps publication", t.PublishedAt}, {"Argo CD sync", t.SyncedAt}, {"Workloads ready", t.ReadyAt}} {
			if step.name == "Workloads ready" && t.SyncedAt == nil && t.ReadyAt != nil {
				add("✅ Workloads ready", "Observed at "+t.ReadyAt.UTC().Format("15:04:05 UTC"))
				continue
			}
			if step.end != nil {
				add("✅ "+step.name, elapsed(start, *step.end))
				start = *step.end
			} else if step.name == "Argo CD sync" && t.ReadyAt != nil {
				add("Argo CD sync", "Not observed")
			} else {
				if t.FailedAt != nil {
					add("❌ "+t.Failure, elapsed(start, *t.FailedAt))
				} else if e.Removal != nil {
					add("⏹ "+step.name, "Stopped after "+elapsed(start, e.Removal.Started))
				} else if e.Kind == "preview-deleted" {
					add("⏹ "+step.name, "Stopped")
				} else {
					duration := "Since " + start.UTC().Format("15:04:05 UTC")
					if e.ObservedAt != nil {
						duration = elapsed(start, *e.ObservedAt) + " as of " + e.ObservedAt.UTC().Format("15:04:05 UTC")
					}
					add("⏳ "+step.name, duration)
				}
				break
			}
		}
		if t.ReadyAt != nil {
			add("Total deployment", elapsed(t.RequestedAt, *t.ReadyAt))
		}
	}
	if r := e.Removal; r != nil {
		add("🧹 Cleanup request", elapsed(r.Started, r.Finished))
		if e.PreviewCreatedAt != nil {
			add("Preview lifetime", elapsed(*e.PreviewCreatedAt, r.Finished))
		}
	}
	return steps
}
