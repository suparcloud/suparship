package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type previewLeaseKey struct{}

// Serialize GitOps changes and lease decisions across API replicas. Bound work
// below the crash recovery interval and only remove our own lock revision.
func (ah *appHandler) lockPreview(ctx context.Context, projectName, app, name string) (context.Context, func(), error) {
	if ah.kubeClient == nil {
		key := [3]string{projectName, app, name}
		if _, busy := ah.previewLocks.LoadOrStore(key, struct{}{}); busy {
			return nil, nil, fmt.Errorf("preview operation in progress, retry shortly")
		}
		return ctx, func() { ah.previewLocks.Delete(key) }, nil
	}
	cms := ah.kubeClient.CoreV1().ConfigMaps(project.Namespace)
	key := fmt.Sprintf("suparship-preview-lock-%x", sha256.Sum256([]byte(projectName+"/"+app+"/"+name)))
	lock := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: key}, Data: map[string]string{"until": time.Now().Add(15 * time.Minute).Format(time.RFC3339)}}
	cm, err := cms.Create(ctx, lock, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		old, e := cms.Get(ctx, key, metav1.GetOptions{})
		if e != nil {
			return nil, nil, e
		}
		until, e := time.Parse(time.RFC3339, old.Data["until"])
		if e != nil || until.After(time.Now()) {
			return nil, nil, fmt.Errorf("preview operation in progress, retry shortly")
		}
		lock.ResourceVersion = old.ResourceVersion
		cm, err = cms.Update(ctx, lock, metav1.UpdateOptions{})
	}
	if err != nil {
		return nil, nil, err
	}
	work, cancel := context.WithTimeout(ctx, 12*time.Minute)
	return work, func() {
		cancel()
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = cms.Delete(cleanup, key, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &cm.UID, ResourceVersion: &cm.ResourceVersion}})
	}, nil
}

func (ah *appHandler) previewPolicy(ctx context.Context) rbac.PreviewPolicy {
	if ah.orgProvider != nil {
		org, err := ah.orgProvider.GetOrg(ctx)
		if err != nil || org == nil {
			return rbac.PreviewPolicy{}
		}
		return org.Integrations.PreviewPolicy.Defaults()
	}
	return rbac.PreviewPolicy{}.Defaults()
}

func leaseDuration(raw string, p rbac.PreviewPolicy) (time.Duration, error) {
	if !p.Valid() {
		return 0, fmt.Errorf("organization lease policy unavailable")
	}
	if raw == "" {
		raw = fmt.Sprintf("%dh", p.DefaultHours)
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < time.Hour || d%time.Hour != 0 || d > time.Duration(p.MaxHours)*time.Hour {
		return 0, fmt.Errorf("duration must be whole hours from 1h to %dh", p.MaxHours)
	}
	return d, nil
}

func (ah *appHandler) planPreview(ctx context.Context, a *domain.App, name string, req CreateAppPreviewRequest) (*domain.App, *domain.PreviewLease, error) {
	d, err := leaseDuration(req.Duration, ah.previewPolicy(ctx))
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	lease := &domain.PreviewLease{CreatedAt: &now, Owner: notificationActor(ctx), ExpiresAt: now.Add(d)}
	existing, err := ah.appStore.ListAppPreviews(ctx, a.ProjectName, a.Name)
	if err != nil {
		return nil, nil, err
	}
	for _, env := range existing {
		if env.EnvName != name {
			continue
		}
		if env.PreviewLease != nil {
			if !env.PreviewLease.ExpiresAt.After(time.Now()) {
				return nil, nil, fmt.Errorf("preview expired, wait for cleanup")
			}
			lease = env.PreviewLease
		} else if req.Duration == "" && req.Services == nil && req.Overrides == nil {
			return a, nil, nil
		}
		break
	}
	target, next, err := selectPreviewServices(a, lease, req.Services)
	if err != nil {
		return nil, nil, err
	}
	if req.Overrides != nil {
		for service, override := range req.Overrides {
			if !slices.Contains(next.Services, service) || len(a.Spec.Components) == 0 {
				return nil, nil, fmt.Errorf("unknown or unselected preview service %q", service)
			}
			if err := override.Validate(service); err != nil {
				return nil, nil, err
			}
		}
		next.Overrides = req.Overrides
	}
	// Freeze bindings for the lifetime of a lease. A later policy edit must
	// never redirect an existing PR to a different dataset on redeploy.
	if len(lease.Services) == 0 {
		for _, dep := range a.Spec.PreviewDependencies(req.BaseEnv) {
			if !slices.Contains(next.Services, dep.Service) {
				continue
			}
			if dep.Resource == domain.AmbiguousPVC {
				return nil, nil, fmt.Errorf("ambiguous PVC service for claim %s", dep.Claim)
			}
			policies := a.Spec.PreviewStorage[dep.Resource]
			if len(policies) != 1 {
				return nil, nil, fmt.Errorf("%s requires %s: configure preview storage on the PVC service", dep.Service, dep.Resource)
			}
			m := policies[0]
			m.Resource, m.SourceClaim, m.Name, m.MountPath = dep.Resource, dep.Claim, dep.Name, dep.MountPath
			if next.Storage == nil {
				next.Storage = map[string][]domain.PreviewMount{}
				next.StorageID = uuid.NewString()
			}
			next.Storage[dep.Service] = append(next.Storage[dep.Service], m)
			if err := domain.ValidatePreviewMounts(next.Storage[dep.Service]); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", dep.Service, err)
			}
		}
	}
	return target, next, nil
}

// Apply membership only to a render copy. Never change stable service settings.
func selectPreviewServices(a *domain.App, lease *domain.PreviewLease, requested []string) (*domain.App, *domain.PreviewLease, error) {
	target := *a
	names := slices.Clone(requested)
	if names == nil {
		names = slices.Clone(lease.Services)
	}
	if names != nil && len(names) == 0 {
		return nil, nil, fmt.Errorf("select at least one service")
	}
	if a.Spec.IsComposed() {
		target.Spec.Components = slices.Clone(a.Spec.Components)
		target.Spec.BackfillComponentTemplates()
		enabled := target.Spec.PreviewComponents()
		if names == nil {
			for _, c := range enabled {
				names = append(names, c.Name)
			}
		}
		if len(names) == 0 {
			return nil, nil, fmt.Errorf("no eligible preview services")
		}
		for i, c := range target.Spec.Components {
			if !slices.Contains(names, c.Name) {
				off := false
				target.Spec.Components[i].PreviewEnabled = &off
			}
		}
		if len(target.Spec.PreviewComponents()) != len(names) {
			return nil, nil, fmt.Errorf("select unique preview-enabled services")
		}
	} else {
		service := a.Name
		if len(a.Spec.Components) == 1 {
			service = a.Spec.Components[0].Name
		}
		if names != nil && (len(names) != 1 || names[0] != service) {
			return nil, nil, fmt.Errorf("unknown preview service")
		}
		names = []string{service}
	}
	slices.Sort(names)
	if len(lease.Services) > 0 && !slices.Equal(names, lease.Services) {
		return nil, nil, fmt.Errorf("delete the preview before changing its services")
	}
	next := *lease
	next.Services = names
	target.RenderingPreview = &next
	return &target, &next, nil
}

func previewCreatedAt(env *domain.AppEnvironment) *time.Time {
	if env.PreviewLease == nil {
		return nil
	}
	return env.PreviewLease.CreatedAt
}

func leaseMessage(env *domain.AppEnvironment) string {
	if l := env.PreviewLease; l != nil {
		return "\nServices: " + strings.Join(l.Services, ", ") + "\nExpires: " + l.ExpiresAt.UTC().Format(time.RFC1123)
	}
	return ""
}

func (ah *appHandler) handleExtendPreview(w http.ResponseWriter, r *http.Request) {
	p, a, n := r.PathValue("project"), r.PathValue("app"), r.PathValue("name")
	var req struct {
		Duration string `json:"duration"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeJSON(w, 400, errorResponse{Error: "invalid request body"})
		return
	}
	ctx, unlock, err := ah.lockPreview(r.Context(), p, a, n)
	if err != nil {
		writeJSON(w, 409, errorResponse{Error: err.Error()})
		return
	}
	defer unlock()
	env, err := ah.appStore.GetAppEnvironment(ctx, p, a, n)
	if err != nil || env.EnvType != domain.AppEnvPreview || env.PreviewLease == nil {
		writeJSON(w, 404, errorResponse{Error: "leased preview not found"})
		return
	}
	policy := ah.previewPolicy(ctx)
	d, err := leaseDuration(req.Duration, policy)
	if err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return
	}
	now := time.Now()
	l := *env.PreviewLease
	if !l.ExpiresAt.After(now) || l.ExpiresAt.Add(d).After(now.Add(time.Duration(policy.MaxHours)*time.Hour)) {
		writeJSON(w, 409, errorResponse{Error: "preview expired or extension exceeds the maximum remaining lease"})
		return
	}
	l.ExpiresAt = l.ExpiresAt.Add(d)
	l.Warned = false
	next := *env
	next.PreviewLease = &l
	if err := ah.appStore.SaveAppEnvironment(ctx, p, &next); err != nil {
		writeJSON(w, 500, errorResponse{Error: "could not save lease"})
		return
	}
	if app, err := ah.appStore.GetApp(ctx, p, a); err == nil {
		ah.notifyCD(ctx, app, cdNotification{Kind: "preview-extended", Timeline: previewTimeline(env), PreviewCreatedAt: previewCreatedAt(env), Environment: n, PullRequest: env.PullRequest, URLs: env.URLs, Message: "Preview lease extended" + leaseMessage(&next)})
	}
	writeJSON(w, 200, appPreviewToDTO(&next))
}

func (ah *appHandler) removePreview(ctx context.Context, p, a, n string, env *domain.AppEnvironment) error {
	if env.EnvType != domain.AppEnvPreview || env.AppName != a || env.ProjectName != p || env.EnvName != n {
		return fmt.Errorf("preview identity mismatch")
	}
	started := time.Now().UTC()
	if d, ok := ah.gitOpsPublisher.(AppPreviewDeleter); ok {
		if err := d.DeleteAppPreview(ctx, p, n, a, env.BaseEnv); err != nil {
			return fmt.Errorf("failed to remove preview from gitops")
		}
	}
	if err := ah.appStore.DeleteAppEnvironment(ctx, p, a, n); err != nil {
		return fmt.Errorf("failed to delete preview")
	}
	if app, err := ah.appStore.GetApp(ctx, p, a); err == nil {
		removal := &previewRemoval{Started: started, Finished: time.Now().UTC()}
		if env.PreviewLease != nil {
			removal.Services = env.PreviewLease.Services
		}
		actor := notificationActor(ctx)
		if actor == "System" && env.PreviewLease != nil && !env.PreviewLease.ExpiresAt.After(started) {
			actor = "Automatic expiry"
		}
		ah.notifyCD(ctx, app, cdNotification{Kind: "preview-deleted", Actor: actor, Removal: removal, Timeline: previewTimeline(env), PreviewCreatedAt: previewCreatedAt(env), Environment: n, PullRequest: env.PullRequest, Message: "Preview removed"})
	}
	return nil
}

func (ah *appHandler) reconcilePreview(ctx context.Context, app *domain.App, name string, now time.Time) error {
	p, a := app.ProjectName, app.Name
	ctx, unlock, err := ah.lockPreview(ctx, p, a, name)
	if err != nil {
		return err
	}
	defer unlock()
	env, err := ah.appStore.GetAppEnvironment(ctx, p, a, name)
	if err != nil {
		return err
	}
	l := env.PreviewLease
	if env.EnvType != domain.AppEnvPreview || l == nil || l.ExpiresAt.IsZero() {
		return nil
	}
	if !l.ExpiresAt.After(now) {
		if ah.kubeClient != nil {
			if _, ok := ah.gitOpsPublisher.(AppPreviewDeleter); !ok {
				return fmt.Errorf("GitOps cleanup unavailable")
			}
		}
		return ah.removePreview(ctx, p, a, name, env)
	}
	if l.Warned || l.ExpiresAt.After(now.Add(time.Hour)) || ah.kubeClient == nil || ah.orgProvider == nil {
		return nil
	}
	message := "Preview expires within one hour. Extend it from Project → Previews."
	if env.PullRequest > 0 {
		message += " With the GitHub workflow installed, comment /preview extend."
	}
	err = ah.enqueueCD(ctx, app, cdNotification{
		Kind: "preview-warning", Timeline: previewTimeline(env), PreviewCreatedAt: previewCreatedAt(env), Environment: name, ContextID: l.ExpiresAt.UTC().Format(time.RFC3339Nano),
		PullRequest: env.PullRequest, URLs: env.URLs, Message: message + leaseMessage(env),
	})
	if err != nil {
		return err
	}
	updated := *l
	updated.Warned = true
	next := *env
	next.PreviewLease = &updated
	return ah.appStore.SaveAppEnvironment(ctx, p, &next)
}

func (ah *appHandler) runPreviewLeases(ctx context.Context) {
	if ah.projectStore == nil || ah.appStore == nil {
		return
	}
	ctx = kube.WorkspaceWrite(ctx)
	projects, err := ah.projectStore.List(ctx)
	if err != nil {
		return
	}
	now := time.Now()
	for _, p := range projects {
		apps, err := ah.appStore.ListApps(ctx, p.Metadata.Name)
		if err != nil {
			continue
		}
		for _, a := range apps {
			previews, err := ah.appStore.ListAppPreviews(ctx, a.ProjectName, a.Name)
			if err != nil {
				continue
			}
			for _, env := range previews {
				l := env.PreviewLease
				if l == nil || l.ExpiresAt.IsZero() || l.ExpiresAt.After(now.Add(time.Hour)) || l.Warned && l.ExpiresAt.After(now) {
					continue
				}
				if err := ah.reconcilePreview(ctx, a, env.EnvName, now); err != nil {
					slog.Warn("preview reconciliation failed", "project", a.ProjectName, "app", a.Name, "preview", env.EnvName, "error", err)
				}
			}
		}
	}
}
