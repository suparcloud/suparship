// Package server provides the suparship HTTP API server.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/suparcloud/suparship/internal/assistant"
	"github.com/suparcloud/suparship/internal/audit"
	"github.com/suparcloud/suparship/internal/auth"
	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/envconfig"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/k8s"
	"github.com/suparcloud/suparship/internal/license"
	"github.com/suparcloud/suparship/internal/localuser"
	"github.com/suparcloud/suparship/internal/preview"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/registry"
	"github.com/suparcloud/suparship/internal/runtime"
	"github.com/suparcloud/suparship/internal/seal"
	"github.com/suparcloud/suparship/internal/secrets"
	"github.com/suparcloud/suparship/internal/secrets/hcvault"
	"github.com/suparcloud/suparship/internal/secrets/onepassword"
	"github.com/suparcloud/suparship/internal/session"
	"github.com/suparcloud/suparship/internal/token"
	"github.com/suparcloud/suparship/internal/tpl"
	"github.com/suparcloud/suparship/internal/tpl/credstore"
	"github.com/suparcloud/suparship/internal/tpl/registrysync"
)

const shutdownTimeout = 5 * time.Second

// clusterPoolAdapter bridges *k8s.ClusterClientPool to the sealClientPool
// interface expected by secretsHandler and clusterHandler.
type clusterPoolAdapter struct {
	pool *k8s.ClusterClientPool
}

func (a *clusterPoolAdapter) GetKubeClient(ctx context.Context, clusterName string) (kubernetes.Interface, error) {
	return a.pool.Get(ctx, clusterName)
}

// GitOpsPublisher commits app manifests to the GitOps repository. When nil,
// app creation only persists to the store and no git commit is performed.
// Implementations must be safe for concurrent use.
type GitOpsPublisher interface {
	// PublishApp writes app.yaml and values.yaml for the first bound stable
	// environment (and all preview environments) to the GitOps repo on initial
	// app creation. Higher stable environments receive their files only when an
	// explicit promotion is triggered via PublishAppEnv.
	PublishApp(ctx context.Context, app *domain.App, envs []*domain.AppEnvironment) error
	// PublishAppEnv writes app.yaml and values.yaml for a single environment to
	// the GitOps repo. Called on every explicit promotion so the target env's
	// files are present before Kargo / ArgoCD act on the promotion.
	PublishAppEnv(ctx context.Context, app *domain.App, env *domain.AppEnvironment) error
	// PublishAppPreview writes a preview's app.yaml + values.yaml + ConfigMap +
	// ExternalSecret to the GitOps repo. The preview reuses baseEnv's cluster,
	// per-env config and vault (its secret/config items are read from baseEnv's
	// vault — no per-preview vault is created). imageTag, when non-empty,
	// overrides the image tag for every image the app's template maps (else the
	// base env's image is inherited). Called when a preview is created or
	// re-published.
	PublishAppPreview(ctx context.Context, app *domain.App, preview *domain.EnvironmentInstance, baseEnv, imageTag string) error
	// UnpublishApp removes all GitOps files for an app (app + platform
	// resource directories, Kargo CRs) and commits + pushes the deletion.
	// It is a no-op if no files exist for the app.
	UnpublishApp(ctx context.Context, projectName, appName string) error
	// RemoveAppEnv removes a single environment's GitOps files for an app so
	// ArgoCD prunes that env's workload, leaving other envs and apps intact.
	// The explicit "remove from cluster" action for a direct-delivery env.
	RemoveAppEnv(ctx context.Context, projectName, appName, envName string) error
	ProjectNameChecker
}

type ProjectNameChecker interface {
	ProjectExists(context.Context, string) (bool, error)
}

// ArgoAppGate reports whether a generated ArgoCD Application exists for an
// app's environment. The promotion path uses it to refuse a Kargo promotion
// whose argocd-update step would target a nonexistent Application — that
// promotion updates git, deploys nothing, and reports success. Implementations
// must be safe for concurrent use.
type ArgoAppGate interface {
	HasAppForEnv(ctx context.Context, projectName, appName, envName string) (bool, error)
}

// ArgoChainNudger triggers immediate ArgoCD reconciliation of the lazy
// generators between a publish and a materialized Application: the root app
// syncing _infra (which creates {env}-composed), the {env}-composed root
// (which creates the composed Application), and the per-env ApplicationSets
// ({env}, {env}-platform — the single-source Application and the platform
// env objects). Without nudging, a FIRST promotion to an env waits on up to
// three independent ~3-minute poll cycles. Implemented by
// kube.ArgoCDStatusReader. Best-effort; must be safe for concurrent use.
type ArgoChainNudger interface {
	RefreshAppsByName(ctx context.Context, names []string) error
	RefreshAppSets(ctx context.Context, appSetNames []string) error
}

// KargoPromoter creates Kargo Promotion CRs to advance freight through the
// promotion pipeline. When nil the app promotion endpoint falls back to the
// in-store release copy (MVP stub). Implementations must be safe for concurrent use.
type KargoPromoter interface {
	// CreatePromotion creates a Kargo Promotion CR to advance the current
	// freight from fromStage to toStage in projectNS (= Kargo project namespace).
	//
	// Returns kube.ErrKargoNoFreight when fromStage has no freight to promote.
	CreatePromotion(ctx context.Context, projectNS, appName, fromStage, toStage string) (KargoPromotionResult, error)
}

// KargoStatusReader reads the live status of Kargo Promotion CRs. When nil,
// the GET promotion-status endpoint is disabled. Implementations must be safe
// for concurrent use.
type KargoStatusReader interface {
	// GetPromotionStatus returns the current observed status of a Kargo
	// Promotion CR identified by promotionName within projectNS.
	GetPromotionStatus(ctx context.Context, projectNS, promotionName string) (KargoPromotionResult, error)
}

// KargoPipelineReader reads the live status of Kargo Stage CRs for pipeline
// visibility (phase, health, available freight count). When nil, the pipeline
// status endpoint is disabled. Implementations must be safe for concurrent use.
type KargoPipelineReader interface {
	// ListAppStageStatuses returns the Kargo Stage statuses that belong to
	// appName within projectNS. Stage names follow the "{appName}-{envName}"
	// convention; the returned slice is ordered by env name.
	ListAppStageStatuses(ctx context.Context, projectNS, appName string) ([]KargoStageStatusResult, error)
}

// KargoStageStatusResult is the DTO returned by KargoPipelineReader.
type KargoStageStatusResult struct {
	// PromotionName identifies the active or last completed promotion.
	PromotionName string
	// StageName is the full Kargo Stage name, e.g. "color-app-staging".
	StageName string
	// EnvName is the suparship environment name derived from the stage name.
	EnvName string
	// Phase is the current stage phase: "Steady", "Promoting", "NotReady".
	Phase string
	// Health is the aggregated health: "Healthy", "Unhealthy", "Unknown".
	Health string
	// CurrentFreight is the Freight name currently running in this stage.
	CurrentFreight string
	// AvailableFreightCount is how many new Freight items are waiting to be
	// promoted into this stage. >0 means a new image/commit is available.
	AvailableFreightCount int
	// Issue is the raw Kargo condition message when the stage needs attention
	// (failed promotion step, health problem). Empty when fine.
	Issue string
}

// KargoWarehouseReader is an optional extension of KargoPipelineReader: reads
// the app Warehouse's observed status so the pipeline endpoint can report
// image-discovery problems (registry unreachable, bad credentials) before a
// user ever hits Promote. Detected via type assertion on the pipeline reader.
type KargoWarehouseReader interface {
	// GetWarehouseStatus reports the Warehouse for appName in projectNS.
	GetWarehouseStatus(ctx context.Context, projectNS, appName string) (KargoWarehouseStatusResult, error)
}

// KargoWarehouseStatusResult is the DTO returned by KargoWarehouseReader.
type KargoWarehouseStatusResult struct {
	// Exists reports whether the Warehouse CR is present.
	Exists bool
	// Ready is false while artifact discovery is failing.
	Ready bool
	// Issue is the raw condition message when not ready.
	Issue string
}

// KargoPromotionResult is the DTO returned by KargoPromoter.CreatePromotion.
type KargoPromotionResult struct {
	// Name is the generated Kargo Promotion CR name.
	Name string
	// Stage is the target Stage (= target environment name).
	Stage string
	// Freight is the Freight name that was promoted.
	Freight string
	// Phase is the initial observed Promotion phase (e.g. "Pending").
	Phase string
}

// DeploymentHistoryEntry is one sync event from the ArgoCD Application history.
type DeploymentHistoryEntry struct {
	// ID is the ArgoCD sequence number for this sync event.
	ID int64
	// Revision is the Git commit SHA that was synced.
	Revision string
	// DeployedAt is the RFC 3339 timestamp when the sync completed.
	DeployedAt string
	// DeployStartedAt is the RFC 3339 timestamp when the sync began (may be empty).
	DeployStartedAt string
	// RepoURL is the source Git repository URL.
	RepoURL string
	// Path is the path within the repository that was synced.
	Path string
	// TargetRevision is the Git ref (branch/tag/commit) tracked by the Application.
	TargetRevision string
}

// DeploymentHistoryReader reads the ArgoCD sync history for an app/environment.
// When nil, the deployment history endpoint returns 501. Implementations must
// be safe for concurrent use.
type DeploymentHistoryReader interface {
	// GetAppDeploymentHistory returns the sync history for the ArgoCD Application
	// "{projectName}-{appName}-{envName}" in reverse-chronological order (most
	// recent first). The project prefix is required to disambiguate apps of the
	// same name across projects. Returns an empty slice (not an error) when no
	// history is available.
	GetAppDeploymentHistory(ctx context.Context, projectName, appName, envName string) ([]DeploymentHistoryEntry, error)
}

// AppDiagnosticsReader reads failure signals from one ArgoCD Application CR
// (conditions, non-healthy health message, failed sync) as domain.Diagnostics.
// When nil, the app status simply carries no diagnostics. Implementations must
// be safe for concurrent use.
type AppDiagnosticsReader interface {
	// GetAppDiagnostics returns diagnostics for the named ArgoCD Application.
	// source labels the origin (e.g. "argocd", "argocd-platform"). Returns an
	// empty slice (not an error) when the app is absent or healthy.
	GetAppDiagnostics(ctx context.Context, argoAppName, source string) ([]domain.Diagnostic, error)
}

// ReadinessProber is a named readiness check injected into the server.
// Each prober is called by GET /readyz; any non-nil error marks the
// server as not ready.
type ReadinessProber struct {
	// Name is the human-readable check name included in the readyz JSON response.
	Name string
	// Check is the probe function. It should complete quickly (< 2 s).
	Check func(ctx context.Context) error
}

// GitOpsActivatorFunc is called after GitOps configuration is saved through
// the settings API. It receives the saved config and the resolved credentials
// (empty strings for public repos or when none are available) and is
// responsible for: registering the repo with ArgoCD, hot-swapping the live
// GitOpsPublisher, and optionally triggering an initial env-infra publish.
//
// The function should be idempotent and treat ArgoCD registration failures as
// non-fatal warnings — ArgoCD may not be installed yet.
// Nil means no activation is wired (safe default for tests).
type GitOpsActivatorFunc func(ctx context.Context, cfg *gitops.RepoConfig, username, password string) error

// PublisherHolder wraps a GitOpsPublisher behind an RW mutex so the live
// publisher can be swapped at runtime when new GitOps config is saved.
// It implements GitOpsPublisher so it can be passed anywhere a publisher is
// expected; the inner publisher is replaced via Swap without restarting the
// server.
type PublisherHolder struct {
	mu sync.RWMutex
	p  GitOpsPublisher
}

// NewPublisherHolder creates a PublisherHolder with an optional initial publisher.
// Pass nil when no publisher is configured at startup.
func NewPublisherHolder(initial GitOpsPublisher) *PublisherHolder {
	return &PublisherHolder{p: initial}
}

// PublishApp implements GitOpsPublisher. It delegates to the currently held
// publisher; if none is set it returns nil (no-op).
func (h *PublisherHolder) PublishApp(ctx context.Context, app *domain.App, envs []*domain.AppEnvironment) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	return p.PublishApp(ctx, app, envs)
}

// PublishAppEnv implements GitOpsPublisher. It delegates to the currently held
// publisher; if none is set it returns nil (no-op).
func (h *PublisherHolder) PublishAppEnv(ctx context.Context, app *domain.App, env *domain.AppEnvironment) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	return p.PublishAppEnv(ctx, app, env)
}

// PublishAppPreview implements GitOpsPublisher. It delegates to the currently
// held publisher; if none is set it returns nil (no-op).
func (h *PublisherHolder) PublishAppPreview(ctx context.Context, app *domain.App, preview *domain.EnvironmentInstance, baseEnv, imageTag string) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	return p.PublishAppPreview(ctx, app, preview, baseEnv, imageTag)
}

// UnpublishApp implements GitOpsPublisher. It delegates to the currently held
// publisher; if none is set it returns nil (no-op).
func (h *PublisherHolder) UnpublishApp(ctx context.Context, projectName, appName string) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	return p.UnpublishApp(ctx, projectName, appName)
}

// RemoveAppEnv implements GitOpsPublisher. It delegates to the currently held
// publisher; if none is set it returns nil (no-op).
func (h *PublisherHolder) RemoveAppEnv(ctx context.Context, projectName, appName, envName string) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	return p.RemoveAppEnv(ctx, projectName, appName, envName)
}

// Swap replaces the inner publisher atomically. Subsequent PublishApp calls
// will use the new publisher. Any in-flight call completes against the old one.
func (h *PublisherHolder) Swap(p GitOpsPublisher) {
	h.mu.Lock()
	h.p = p
	h.mu.Unlock()
}

// AppPreviewDeleter removes one app's preview GitOps files (its
// previews/{baseEnv}/{project}/{name}/{app} tree) so ArgoCD prunes the generated
// Application and namespace. It is an optional capability: publishers that
// support it are type-asserted at the delete site, keeping it off the core
// GitOpsPublisher interface (and its many test stubs).
type AppPreviewDeleter interface {
	DeleteAppPreview(ctx context.Context, projectName, previewName, appName, baseEnv string) error
}

// DeleteAppPreview delegates to the held publisher when it implements
// AppPreviewDeleter. Keep the record retryable during publisher outages. This satisfies
// AppPreviewDeleter without widening the GitOpsPublisher interface.
func (h *PublisherHolder) DeleteAppPreview(ctx context.Context, projectName, previewName, appName, baseEnv string) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if d, ok := p.(AppPreviewDeleter); ok {
		return d.DeleteAppPreview(ctx, projectName, previewName, appName, baseEnv)
	}
	return fmt.Errorf("preview cleanup publisher unavailable")
}

// AppDriftDetector reports the gitops files of an app that differ from what
// suparship would publish from its stored state — repo edits or reverts made
// behind suparship's back. Optional publisher capability, asserted through
// PublisherHolder.
type AppDriftDetector interface {
	DetectAppDrift(ctx context.Context, app *domain.App, envs []*domain.AppEnvironment) ([]string, error)
}

// errDriftUnsupported marks a publisher without drift detection.
var errDriftUnsupported = errors.New("drift detection is not supported by the configured publisher")

// DetectAppDrift delegates to the held publisher when it implements
// AppDriftDetector.
func (h *PublisherHolder) DetectAppDrift(ctx context.Context, app *domain.App, envs []*domain.AppEnvironment) ([]string, error) {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if d, ok := p.(AppDriftDetector); ok {
		return d.DetectAppDrift(ctx, app, envs)
	}
	return nil, errDriftUnsupported
}

// TemplateConfigMirrorer writes the template registry + overrides mirror into
// the GitOps repo (config as code). Optional capability of the publisher,
// asserted through PublisherHolder so a hot-reloaded publisher is used.
type TemplateConfigMirrorer interface {
	MirrorTemplateConfig(ctx context.Context) error
}

// MirrorTemplateConfig delegates to the held publisher when it implements
// TemplateConfigMirrorer; a no-op otherwise (no repo configured yet).
func (h *PublisherHolder) MirrorTemplateConfig(ctx context.Context) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if m, ok := p.(TemplateConfigMirrorer); ok {
		return m.MirrorTemplateConfig(ctx)
	}
	return nil
}

// mirrorTemplateConfig runs the mirror after a successful desired-state write.
// Best effort by design: the cluster copy is already saved, so a git failure
// only leaves the mirror stale and is logged, never surfaced as a request
// failure.
func mirrorTemplateConfig(ctx context.Context, m TemplateConfigMirrorer, logger *slog.Logger, what string) {
	if m == nil {
		return
	}
	if err := m.MirrorTemplateConfig(ctx); err != nil && logger != nil {
		logger.Warn("template config mirror failed — cluster state saved, git copy stale",
			"after", what, "error", err)
	}
}

// AppEnvTarget pairs an app with one of its env records for a batched publish.
type AppEnvTarget struct {
	App *domain.App
	Env *domain.AppEnvironment
}

// BatchEnvPublisher writes many apps' env values in one git commit — the batched
// form of PublishAppEnv. Optional capability (like AppPreviewDeleter), asserted
// at the call site, so it stays off the core GitOpsPublisher interface and its
// many test stubs. Callers fall back to per-app PublishAppEnv when unavailable.
type BatchEnvPublisher interface {
	PublishAppsEnv(ctx context.Context, targets []AppEnvTarget) error
}

// PublishAppsEnv delegates to the held publisher when it implements
// BatchEnvPublisher (one clone/commit/push); otherwise it falls back to a
// per-target PublishAppEnv. Lets PublisherHolder satisfy BatchEnvPublisher
// without widening the core GitOpsPublisher interface.
func (h *PublisherHolder) PublishAppsEnv(ctx context.Context, targets []AppEnvTarget) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	if b, ok := p.(BatchEnvPublisher); ok {
		return b.PublishAppsEnv(ctx, targets)
	}
	for _, t := range targets {
		if err := p.PublishAppEnv(ctx, t.App, t.Env); err != nil {
			return err
		}
	}
	return nil
}

// AppPublishTarget bundles an app with its stable envs (full-app publish
// semantics) plus optional focus envs to force-write (e.g. a pinned/suspended
// prod not in the pipeline's first-deploy set), for the batched PublishApps.
type AppPublishTarget struct {
	App       *domain.App
	Envs      []*domain.AppEnvironment
	FocusEnvs []*domain.AppEnvironment
}

// BatchAppPublisher writes many apps' full trees (infra + values + Kargo CRs)
// plus focus envs in one git commit — the batched form of republishApp +
// PublishAppEnv. Optional capability (like BatchEnvPublisher), asserted at the
// call site; callers fall back to per-app publish when unavailable.
type BatchAppPublisher interface {
	PublishApps(ctx context.Context, targets []AppPublishTarget) error
}

// PublishApps delegates to the held publisher when it implements
// BatchAppPublisher (one clone/commit/push). Returns errUnbatched when the held
// publisher lacks the capability, so the caller can fall back to its per-app
// path (which needs store access the holder doesn't have).
func (h *PublisherHolder) PublishApps(ctx context.Context, targets []AppPublishTarget) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	if b, ok := p.(BatchAppPublisher); ok {
		return b.PublishApps(ctx, targets)
	}
	return errUnbatched
}

// errUnbatched signals that the held publisher does not support batched
// PublishApps, so the caller should fall back to its per-app republish path.
var errUnbatched = errors.New("batch app publish unsupported")

// PreviewPublishTarget bundles an app with the preview instance to publish, for
// the batched PublishPreviews (baseEnv + imageTag mirror PublishAppPreview).
type PreviewPublishTarget struct {
	App      *domain.App
	Preview  *domain.EnvironmentInstance
	BaseEnv  string
	ImageTag string
}

// BatchPreviewPublisher writes many previews in one git commit — the batched
// form of PublishAppPreview. Optional capability (like BatchAppPublisher),
// asserted at the call site; callers fall back to per-preview publish when
// unavailable.
type BatchPreviewPublisher interface {
	PublishPreviews(ctx context.Context, targets []PreviewPublishTarget) error
}

// PublishPreviews delegates to the held publisher when it implements
// BatchPreviewPublisher (one clone/commit/push). Returns errUnbatched when the
// held publisher lacks the capability, so the caller can fall back to its
// per-preview path.
func (h *PublisherHolder) PublishPreviews(ctx context.Context, targets []PreviewPublishTarget) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	if b, ok := p.(BatchPreviewPublisher); ok {
		return b.PublishPreviews(ctx, targets)
	}
	return errUnbatched
}

// SecretStoreReconciler recomputes and publishes the full set of ESO
// ClusterSecretStores (global + per-env + per-cluster) to the gitops repo.
// Called by the env/cluster lifecycle hooks so the stores exist before app
// ExternalSecrets reference them.
type SecretStoreReconciler interface {
	ReconcileSecretStores(ctx context.Context) error
}

// ReconcileSecretStores delegates to the held publisher when it implements
// SecretStoreReconciler; otherwise it is a no-op. This lets PublisherHolder
// satisfy SecretStoreReconciler without widening the GitOpsPublisher interface.
func (h *PublisherHolder) ReconcileSecretStores(ctx context.Context) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if r, ok := p.(SecretStoreReconciler); ok {
		return r.ReconcileSecretStores(ctx)
	}
	return nil
}

// SealPublisherHolder wraps a SealedTokenPublisher behind an RW mutex so it
// can be hot-swapped when GitOps config is changed via the settings UI.
type SealPublisherHolder struct {
	mu sync.RWMutex
	p  SealedTokenPublisher
}

// NewSealPublisherHolder creates a holder with an optional initial publisher.
func NewSealPublisherHolder(initial SealedTokenPublisher) *SealPublisherHolder {
	return &SealPublisherHolder{p: initial}
}

// PublishClusterSecretStore implements SealedTokenPublisher.
func (h *SealPublisherHolder) PublishClusterSecretStore(ctx context.Context, params gitops.ClusterSealParams) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	return p.PublishClusterSecretStore(ctx, params)
}

// DeleteClusterSecretStores implements SealedTokenPublisher.
func (h *SealPublisherHolder) DeleteClusterSecretStores(ctx context.Context, clusterName string) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return nil
	}
	return p.DeleteClusterSecretStores(ctx, clusterName)
}

// Swap replaces the inner publisher atomically.
func (h *SealPublisherHolder) Swap(p SealedTokenPublisher) {
	h.mu.Lock()
	h.p = p
	h.mu.Unlock()
}

// Config holds server configuration.
type Config struct {
	ReleaseRunner       http.HandlerFunc
	Assistant           assistant.Config
	ArgoServer          string
	ChangeReviews       *changerequest.Service
	ChangeReviewManager *changerequest.Manager
	Addr                string
	UIDir               string             // optional: path to built frontend assets
	CORSOrigins         []string           // optional: allowed CORS origins
	Authenticator       auth.Authenticator // optional: enables auth endpoints when set
	OrgProvider         rbac.OrgStore      // optional: enables RBAC-protected routes when set (write ops also require OrgStore)
	Templates           []*tpl.Template    // optional: pre-loaded templates for /api/v1/templates
	// ClusterTemplateLoader resolves cluster-stored templates on each
	// request. When non-nil it is merged with Templates so newly imported
	// charts surface in the gallery without restarting the server. Built-in
	// names take precedence on collisions.
	ClusterTemplateLoader   ClusterTemplateLoader
	ProjectStore            project.Store                   // optional: enables service creation when set
	RuntimeProvider         runtime.Provider                // optional: enables runtime inventory when set
	LogsProvider            runtime.LogsProvider            // optional: enables logs endpoint when set
	PreviewStore            preview.Store                   // optional: enables preview endpoints when set
	TokenStore              token.Store                     // optional: enables project API tokens + bearer auth when set
	LocalUserStore          localuser.Store                 // optional: enables invite-provisioned local users (basic-auth escape hatch)
	AdminAuthSecret         auth.SecretRef                  // optional: the (possibly renamed) admin-auth Secret, for the sealed config export
	AppStore                domain.AppStore                 // optional: enables app read endpoints when set
	StackStore              domain.StackStore               // optional: enables stack grouping endpoints when set
	ClusterStore            domain.ClusterStore             // optional: enables /api/v1/clusters endpoints when set
	GitOpsPublisher         GitOpsPublisher                 // optional: commits app manifests to gitops repo on create
	TemplateConfigMirror    TemplateConfigMirrorer          // optional: mirrors template registry + overrides into the gitops repo after each change
	KargoPromoter           KargoPromoter                   // optional: enables real Kargo-backed promotions
	ArgoAppGate             ArgoAppGate                     // optional: blocks Kargo promotions until the target env's Application exists
	ArgoChainNudger         ArgoChainNudger                 // optional: nudges ArgoCD's lazy generators so a first promotion converges in seconds
	KargoStatusReader       KargoStatusReader               // optional: enables GET promotion-status endpoint
	KargoPipelineReader     KargoPipelineReader             // optional: enables GET pipeline-stages endpoint
	DeploymentHistoryReader DeploymentHistoryReader         // optional: enables GET .../environments/{env}/history endpoint
	ArgoProjects            ProjectNameChecker              // optional live AppProject lookup
	AppDiagnosticsReader    AppDiagnosticsReader            // optional: surfaces ArgoCD/ESO failure signals in app env status
	StuckAppManager         StuckAppManager                 // optional: enables platform stuck-app detection + unstick endpoints
	PlatformCredentials     secrets.PlatformCredentialStore // optional override; defaults to the selected VaultStore
	VaultStore              secrets.VaultStore              // optional: enables secret CRUD across global/env/cluster scopes
	SecretsAuditor          secrets.SecretAuditor           // optional: enables audit logging for secret ops (enterprise builds can supply a SIEM sink)
	// OnSecretBackendChanged, when set, is called in the background after the
	// org's secret backend TYPE changes. Apps' ExternalSecrets bake in the store
	// name (and, for Vault, the item-key shape) the backend implies, so they must
	// be re-published or they keep naming the previous backend's store. Wired to
	// republishAllApps in cmd/suparship; nil is a no-op (fake mode, tests).
	OnSecretBackendChanged func(ctx context.Context, reason string)
	ReadinessProbers       []ReadinessProber // optional: checked by GET /readyz
	CookieSecure           bool              // true for production (HTTPS)
	// License reports the active edition and entitled enterprise features. Nil
	// is treated as the community edition. The core only uses it to advertise
	// the edition via GET /api/v1/meta; enterprise builds supply a Validator
	// backed by a signed license key.
	License license.Validator
	// Auditor records audit events for app/project/promotion operations. Nil
	// disables auditing (treated as a no-op). The core defaults to a structured
	// slog auditor in cmd; enterprise builds can supply a SIEM/immutable-store
	// sink. (Secret-mutation auditing is separate — see SecretsAuditor.)
	Auditor audit.Auditor
	// Authorizer decides role-based access for the RBAC middleware. Nil uses the
	// built-in OrgAuthorizer (role hierarchy over the org config). Enterprise
	// builds can supply a custom-role / ABAC / policy-engine implementation.
	Authorizer rbac.Authorizer
	Logger     *slog.Logger
	// UpperLevelEnvWriter, when set, writes Org/Environment/Project runtime
	// ConfigMaps in suparship-system alongside domain-store saves. Requires a
	// live Kubernetes client; omit in unit tests.
	UpperLevelEnvWriter *envconfig.UpperLevelEnvWriter
	// KubeClient is the Kubernetes clientset for prerequisite detection.
	// Nil in fake mode (placeholder data is returned instead).
	KubeClient kubernetes.Interface
	// DynClient is the dynamic Kubernetes client for CRD interactions (ArgoCD, Kargo).
	// Used for the ArgoCD system-project prerequisite check. Nil disables that check.
	DynClient dynamic.Interface
	// ClusterPool builds per-cluster Kubernetes clients from stored kubeconfigs.
	// Used to auto-fetch sealed-secrets certificates on cache miss or refresh.
	// Nil disables auto-fetch (cert must be pre-populated in the ConfigMap).
	ClusterPool *k8s.ClusterClientPool
	// GitOpsConfigStore reads/writes the GitOps repo ConfigMap. Nil disables
	// the /api/v1/gitops/* endpoints.
	GitOpsConfigStore *gitops.ConfigStore
	// GitOpsActivator is called after GitOps config is saved via the settings
	// API to apply it immediately (ArgoCD registration + publisher hot-reload).
	// Nil disables post-save activation (safe for tests and fake mode).
	GitOpsActivator GitOpsActivatorFunc
	// SealedTokenPublisher publishes sealed Connect tokens to the GitOps repo.
	// Nil disables GitOps publishing in the binding flow (binding still saves state).
	SealedTokenPublisher SealedTokenPublisher
	// TemplateRegistryStore reads/writes the template registry ConfigMap.
	// Nil disables the /api/v1/templates/registry and /sources endpoints.
	TemplateRegistryStore *tpl.RegistryStore
	// RegistryStore reads/writes the container registry ConfigMap.
	// Nil disables the /api/v1/registry/* endpoints.
	RegistryStore *registry.Store
	// RegistrySyncEngine drives the external-template sync flow. When nil
	// the registry's read endpoints still work; the /sync POST routes
	// return 503.
	RegistrySyncEngine *registrysync.Engine
	// TemplateCredStore seals UI-submitted external-template-repo
	// credentials into the management cluster as SealedSecret CRs. Nil
	// disables the /credentials and /test-connection endpoints (operators
	// must hand-create Secrets and reference them via existingSecret).
	TemplateCredStore *credstore.Store
}

// Server is the suparship HTTP API server.
type Server struct {
	reviews       *changerequest.Service
	reviewManager *changerequest.Manager
	reviewWake    chan struct{}
	httpServer    *http.Server
	logger        *slog.Logger
	// bg tracks detached background work (async pin/unpin tasks) so graceful
	// shutdown waits for it instead of abandoning it mid git-push. bgCancel
	// cancels the base context those tasks run under once the drain deadline
	// passes.
	bg       *sync.WaitGroup
	bgCancel context.CancelFunc
	// appHandler backs background reconcilers (StartAutoPromoteLoop). Nil when
	// no AppStore was configured.
	appHandler *appHandler
	reads      *readProjection
}

// StartAutoPromoteLoop runs the CD auto-promotion reconciler on a ticker until
// ctx is done (see auto_promote.go for why this is server-driven rather than
// Kargo's autoPromotionEnabled alone). No-op when apps aren't configured or
// interval <= 0; the reconciler itself no-ops per tick when the Kargo pipeline
// reader or promoter is absent, so wiring this unconditionally is safe.
func (s *Server) StartAutoPromoteLoop(ctx context.Context, interval time.Duration) {
	if s.appHandler == nil || interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.appHandler.runEphemeralValidationOnce(ctx)
			}
		}
	}()
	s.logger.Info("cd auto-promotion reconciler enabled", "interval", interval)
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.appHandler.runAutoPromoteOnce(ctx)
			}
		}
	}()
}

// StartCDNotificationLoop observes deployment transitions independently of
// automatic promotion. Manual-only delivery still receives CD notifications.
func (s *Server) StartCDNotificationLoop(ctx context.Context, interval time.Duration) {
	if s.appHandler == nil || interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			s.appHandler.runPreviewLeases(ctx)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		s.appHandler.runCDNotificationsOnce(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.appHandler.runCDNotificationsOnce(ctx)
			}
		}
	}()
}

// New creates a Server from the given Config.
func New(cfg Config) *Server {
	// Dynamic backends implement the strict platform interface directly. Do not
	// wrap their fallback-capable application-secret exporter.
	if cfg.PlatformCredentials == nil && cfg.VaultStore != nil {
		if store, ok := cfg.VaultStore.(secrets.PlatformCredentialStore); ok {
			cfg.PlatformCredentials = store
		} else {
			cfg.PlatformCredentials = secrets.NewPlatformCredentialStore(cfg.VaultStore)
		}
	}
	mux := http.NewServeMux()
	registerRoutes(mux, cfg.ReadinessProbers, cfg.License)

	// Resolve the audit sink once (Nop when none configured) so handlers can
	// record unconditionally.
	auditor := audit.Resolve(cfg.Auditor)

	// Background-task lifecycle: async pin/unpin work runs under bgCtx (survives
	// the request that scheduled it) and is tracked by bgWG so Run's shutdown can
	// drain it. bgCancel is invoked after the drain deadline.
	bgCtx, bgCancel := context.WithCancel(context.Background())
	var bgWG sync.WaitGroup
	reads := newReadProjection()
	asyncRunner := newAsyncRunner(bgCtx, &bgWG)

	var ah *authHandler
	if cfg.Authenticator != nil {
		ah = &authHandler{
			authenticator: cfg.Authenticator,
			sessions:      session.NewStore(sessionTTL),
			tokenStore:    cfg.TokenStore,
			cookieSecure:  cfg.CookieSecure,
			orgProvider:   cfg.OrgProvider,
			kubeClient:    cfg.KubeClient,
			localUsers:    cfg.LocalUserStore,
		}
		if cfg.TokenStore != nil {
			cfg.Logger.Info("API token bearer auth enabled")
		}
		ah.registerRoutes(mux)
		cfg.Logger.Info("auth endpoints enabled")
		if cfg.OrgProvider != nil {
			cfg.Logger.Info("OIDC SSO login enabled when configured (Settings → Auth)")
		}
	}

	if ah != nil {
		th := newTemplateHandler(ah, cfg.Templates, cfg.ClusterTemplateLoader, cfg.Logger)
		th.kubeClient = cfg.KubeClient
		th.registryStore = cfg.TemplateRegistryStore
		th.mirror = cfg.TemplateConfigMirror
		// Same admin-gating shape as the registry handler: when the org
		// provider is wired we require org_admin on DELETE; without it we
		// fall back to plain auth so harnesses without an OrgStore work.
		if cfg.OrgProvider != nil {
			rh := &rbacHandler{auth: ah, orgStore: cfg.OrgProvider, projectStore: cfg.ProjectStore, authz: cfg.Authorizer}
			th.authMiddleware = func(next http.HandlerFunc) http.HandlerFunc {
				return ah.requireAuth(rh.requireOrgAdmin(next))
			}
		}
		th.registerRoutes(mux)
		if cfg.OrgProvider != nil {
			rh := &rbacHandler{auth: ah, orgStore: cfg.OrgProvider, authz: cfg.Authorizer}
			(&assistantHandler{org: cfg.OrgProvider, credentials: platformStore(cfg.VaultStore), config: cfg.Assistant, mux: mux, templates: th, auditor: auditor}).register(ah, rh)
		}
		cfg.Logger.Info("template endpoints enabled", "count", len(cfg.Templates))
	}

	// Carried out of the block below into the Server, for background reconcilers.
	var appH *appHandler
	reviewWake := make(chan struct{}, 1)
	if cfg.OrgProvider != nil && ah != nil {
		rh := &rbacHandler{
			reads:        reads,
			auth:         ah,
			orgStore:     cfg.OrgProvider,
			projectStore: cfg.ProjectStore,
			auditor:      auditor,
			authz:        cfg.Authorizer, // nil → built-in OrgAuthorizer (see authorizer())
		}
		if r, ok := cfg.GitOpsPublisher.(SecretStoreReconciler); ok {
			rh.storeReconciler = r
		}
		rh.argoProjects = cfg.ArgoProjects
		rh.gitProjects = cfg.GitOpsPublisher
		rh.stuckApps = cfg.StuckAppManager
		rh.kubeClient = cfg.KubeClient
		rh.platformCredentials = cfg.PlatformCredentials
		rh.stackStore = cfg.StackStore
		if cfg.ProjectStore != nil {
			rh.serviceHandler = newServiceHandler(cfg.ProjectStore, cfg.Templates, cfg.ClusterTemplateLoader)
			cfg.Logger.Info("service creation endpoint enabled")

			rh.inventoryHandler = newInventoryHandler(cfg.ProjectStore, cfg.RuntimeProvider)
			rh.inventoryHandler.orgProvider = cfg.OrgProvider
			cfg.Logger.Info("inventory endpoints enabled")

			if cfg.PreviewStore != nil {
				rh.previewHandler = newPreviewHandler(cfg.PreviewStore, cfg.ProjectStore, cfg.RuntimeProvider, cfg.OrgProvider)
				cfg.Logger.Info("preview endpoints enabled")
			}

			rh.promoteHandler = newPromoteHandler(cfg.ProjectStore)
			cfg.Logger.Info("promote endpoint enabled")

			if cfg.TokenStore != nil {
				rh.tokenHandler = newTokenHandler(cfg.TokenStore, cfg.ProjectStore)
				cfg.Logger.Info("project API token endpoints enabled")
			}

			if cfg.LogsProvider != nil {
				rh.logsHandler = newLogsHandler(cfg.ProjectStore, cfg.LogsProvider)
				cfg.Logger.Info("logs endpoint enabled")
			}
		}
		if cfg.AppStore != nil {
			rh.appHandler = newAppHandler(cfg.AppStore, cfg.Templates, cfg.ClusterTemplateLoader, cfg.ProjectStore)
			rh.appHandler.auditor = auditor
			rh.appHandler.releaseRunner = cfg.ReleaseRunner
			rh.appHandler.async = asyncRunner
			rh.appHandler.kubeClient = cfg.KubeClient
			rh.appHandler.platformCredentials = cfg.PlatformCredentials
			rh.appHandler.registryStore = cfg.RegistryStore
			rh.appHandler.gitopsConfigStore = cfg.GitOpsConfigStore
			rh.appHandler.argoDefaultURL = cfg.argoDefaultURL
			if cfg.OrgProvider != nil {
				rh.appHandler.orgProvider = cfg.OrgProvider
			}
			if cfg.RuntimeProvider != nil {
				rh.appHandler.runtimeProvider = cfg.RuntimeProvider
				cfg.Logger.Info("app live status enrichment enabled")
			}
			if cfg.LogsProvider != nil {
				rh.appHandler.logsProvider = cfg.LogsProvider
				cfg.Logger.Info("app logs endpoint enabled")
			}
			rh.appHandler.clusterStore = cfg.ClusterStore
			if cfg.ClusterPool != nil {
				rh.appHandler.clusterPool = cfg.ClusterPool
				cfg.Logger.Info("workload-cluster routing enabled — live status + logs read from each env's workload cluster")
			}
			if cfg.VaultStore != nil {
				rh.appHandler.vault = cfg.VaultStore
			}
			rh.appHandler.stackStore = cfg.StackStore
			if cfg.GitOpsPublisher != nil {
				rh.appHandler.gitOpsPublisher = cfg.GitOpsPublisher
				cfg.Logger.Info("app gitops publisher enabled")
			} else {
				cfg.Logger.Info("app gitops publisher not configured — skipping git commits on app create")
			}
			if cfg.KargoPromoter != nil {
				rh.appHandler.kargoPromoter = cfg.KargoPromoter
				cfg.Logger.Info("kargo promoter enabled — promotions will use Kargo Promotion CRs")
			} else {
				cfg.Logger.Info("kargo promoter not configured — using in-store release copy for promotions")
			}
			if cfg.ArgoAppGate != nil {
				rh.appHandler.argoAppGate = cfg.ArgoAppGate
				cfg.Logger.Info("argocd application gate enabled — promotions wait for the target env's Application")
			}
			if cfg.ArgoChainNudger != nil {
				rh.appHandler.argoChainNudger = cfg.ArgoChainNudger
			}
			if cfg.KargoStatusReader != nil {
				rh.appHandler.kargoStatusReader = cfg.KargoStatusReader
				cfg.Logger.Info("kargo status reader enabled — promotion status endpoint active")
			}
			if cfg.KargoPipelineReader != nil {
				rh.appHandler.kargoPipelineReader = cfg.KargoPipelineReader
				cfg.Logger.Info("kargo pipeline reader enabled — stage status endpoint active")
			}
			if cfg.DeploymentHistoryReader != nil {
				rh.appHandler.deploymentHistoryReader = cfg.DeploymentHistoryReader
				cfg.Logger.Info("deployment history reader enabled — history endpoint active")
			}
			if cfg.AppDiagnosticsReader != nil {
				rh.appHandler.diagnosticsReader = cfg.AppDiagnosticsReader
				cfg.Logger.Info("app diagnostics reader enabled — ArgoCD/ESO errors surfaced in app status")
			}
			cfg.Logger.Info("app endpoints enabled")
			appH = rh.appHandler
		}
		if cfg.AppStore != nil && cfg.ProjectStore != nil {
			ech := &envConfigHandler{
				orgStore:         cfg.OrgProvider,
				projectStore:     cfg.ProjectStore,
				appStore:         cfg.AppStore,
				stackStore:       cfg.StackStore,
				upperLevelWriter: cfg.UpperLevelEnvWriter,
				publisher:        cfg.GitOpsPublisher,
				logger:           cfg.Logger,
			}
			if rh.appHandler != nil {
				ech.onAppConfigurationChanged = rh.appHandler.appVariablesChanged
			}
			rh.envConfigHandler = ech
			cfg.Logger.Info("env config endpoints enabled")
		}
		if cfg.AppStore != nil && cfg.VaultStore != nil {
			rh.secretsHandler = &secretsHandler{
				orgStore:         cfg.OrgProvider,
				appStore:         cfg.AppStore,
				vault:            cfg.VaultStore,
				auditor:          cfg.SecretsAuditor,
				logger:           cfg.Logger,
				onBackendChanged: cfg.OnSecretBackendChanged,
			}
			if rh.appHandler != nil {
				rh.secretsHandler.republish = rh.appHandler.republishApp
				rh.secretsHandler.onAppSecretsChanged = rh.appHandler.appSecretsChanged
			}
			if cfg.KubeClient != nil {
				rh.secretsHandler.kubeClient = cfg.KubeClient
				rh.secretsHandler.saTokenStore = NewKubeSATokenStore(cfg.KubeClient)
				rh.secretsHandler.saClientFactory = func(ctx context.Context, token string) (onepassword.SAClient, error) {
					return onepassword.NewSDKClient(ctx, token)
				}
				rh.secretsHandler.vaultTokenStore = NewKubeVaultTokenStore(cfg.KubeClient)
				rh.secretsHandler.vaultProber = func(ctx context.Context, vcfg secrets.HCVaultConfig, token string) error {
					apiClient, err := hcvault.NewAPIClient(hcvault.APIConfig{
						Address:   vcfg.Address,
						Token:     token,
						Mount:     vcfg.EffectiveMount(),
						Namespace: vcfg.Namespace,
						CACert:    vcfg.CACert,
					})
					if err != nil {
						return err
					}
					return hcvault.NewHCVaultStore(apiClient).Probe(ctx, secrets.GlobalScope())
				}
				rh.secretsHandler.certCache = seal.NewK8sCertCache(cfg.KubeClient)
			}
			if cfg.ClusterPool != nil {
				rh.secretsHandler.clusterPool = &clusterPoolAdapter{pool: cfg.ClusterPool}
			}
			if cfg.ClusterStore != nil {
				rh.secretsHandler.clusterStore = cfg.ClusterStore
			}
			if cfg.SealedTokenPublisher != nil {
				rh.secretsHandler.sealPublisher = cfg.SealedTokenPublisher
			}
			cfg.Logger.Info("secrets management endpoints enabled")
		}
		rh.registerRoutes(mux)
		if (cfg.ChangeReviews != nil || cfg.ChangeReviewManager != nil) && rh.appHandler != nil {
			rh.reviewWake = reviewWake
			handler := &changeRequestHandler{service: cfg.ChangeReviews, manager: cfg.ChangeReviewManager, rbac: rh}
			handler.register(mux)
			if cfg.ChangeReviewManager != nil {
				handler.registerSettings(mux)
			}
		}
		cfg.Logger.Info("RBAC-protected routes enabled")

		if cfg.KubeClient != nil {
			tih := &templateImportHandler{
				client: cfg.KubeClient,
				authMiddleware: func(next http.HandlerFunc) http.HandlerFunc {
					return ah.requireAuth(rh.requireOrgAdmin(next))
				},
				logger: cfg.Logger,
			}
			tih.registerRoutes(mux)
			cfg.Logger.Info("template import endpoints enabled")
		}
	}

	if cfg.ClusterStore != nil && ah != nil {
		ch := &clusterHandler{
			reads:     reads,
			store:     cfg.ClusterStore,
			auth:      ah,
			certCache: seal.NewK8sCertCache(cfg.KubeClient),
			logger:    cfg.Logger,
		}
		if cfg.ClusterPool != nil {
			ch.pool = &clusterPoolAdapter{pool: cfg.ClusterPool}
		}
		if r, ok := cfg.GitOpsPublisher.(SecretStoreReconciler); ok {
			ch.storeReconciler = r
		}
		// Secrets cleanup wiring for cluster deletion (all optional).
		ch.sealPublisher = cfg.SealedTokenPublisher
		ch.orgStore = cfg.OrgProvider
		ch.kubeClient = cfg.KubeClient
		ch.registerRoutes(mux)
		cfg.Logger.Info("cluster endpoints enabled")
	}

	oh := &onboardingHandler{
		orgProvider:  cfg.OrgProvider, // OrgStore satisfies OrgProvider
		projectStore: cfg.ProjectStore,
		authEnabled:  cfg.Authenticator != nil,
	}
	if cfg.ClusterStore != nil {
		oh.clusterStore = cfg.ClusterStore
	}
	if cfg.GitOpsConfigStore != nil {
		store := cfg.GitOpsConfigStore
		oh.gitopsCheck = func(ctx context.Context) bool {
			c, err := store.Get(ctx)
			return err == nil && c != nil && c.RepoURL != ""
		}
	}
	mux.HandleFunc("GET /api/v1/onboarding/status", oh.handleStatus)

	if cfg.KubeClient != nil {
		ph := &prerequisitesHandler{client: cfg.KubeClient, dynClient: cfg.DynClient}
		ph.registerRoutes(mux)
		cfg.Logger.Info("prerequisites detection endpoint enabled")
	} else {
		ph := &placeholderPrerequisitesHandler{}
		ph.registerRoutes(mux)
		cfg.Logger.Info("prerequisites detection endpoint enabled (fake mode)")
	}

	if cfg.GitOpsConfigStore != nil && ah != nil {
		gh := &gitopsHandler{
			argoDefaultURL: cfg.argoDefaultURL,
			store:          cfg.GitOpsConfigStore,
			auth:           ah,
			logger:         cfg.Logger,
			activator:      cfg.GitOpsActivator,
		}
		if cfg.ChangeReviews != nil {
			gh.validate = func(repo *gitops.RepoConfig) error {
				return cfg.ChangeReviews.ValidateRepository(repo.RepoURL, repo.ToPublisherConfig().Branch)
			}
		}
		if cfg.ChangeReviewManager != nil {
			gh.validate = func(repo *gitops.RepoConfig) error {
				return cfg.ChangeReviewManager.ValidateRepository(repo.RepoURL, repo.ToPublisherConfig().Branch)
			}
		}
		if cfg.OrgProvider != nil {
			rh := &rbacHandler{auth: ah, orgStore: cfg.OrgProvider, projectStore: cfg.ProjectStore, authz: cfg.Authorizer}
			gh.admin = rh.requireOrgAdmin
		}
		gh.registerRoutes(mux)
		cfg.Logger.Info("gitops config endpoints enabled")
	}

	if cfg.TemplateRegistryStore != nil && ah != nil {
		trh := &templateRegistryHandler{
			store:      cfg.TemplateRegistryStore,
			auth:       ah,
			engine:     cfg.RegistrySyncEngine,
			credStore:  cfg.TemplateCredStore,
			kubeClient: cfg.KubeClient,
			logger:     cfg.Logger,
			mirror:     cfg.TemplateConfigMirror,
		}
		if appH != nil {
			trh.repinner = appH
		}
		// When the org provider is wired we can require org_admin on the
		// write/sync routes; without it we fall back to plain auth so test
		// harnesses without an OrgStore keep working.
		if cfg.OrgProvider != nil {
			rh := &rbacHandler{auth: ah, orgStore: cfg.OrgProvider, projectStore: cfg.ProjectStore, authz: cfg.Authorizer}
			trh.authMiddleware = func(next http.HandlerFunc) http.HandlerFunc {
				return ah.requireAuth(rh.requireOrgAdmin(next))
			}
		}
		trh.registerRoutes(mux)
		cfg.Logger.Info("template registry endpoints enabled",
			"sync_engine", cfg.RegistrySyncEngine != nil,
		)
	}

	if cfg.RegistryStore != nil && ah != nil {
		rgh := &registryHandler{
			orgProvider:  cfg.OrgProvider,
			store:        cfg.RegistryStore,
			auth:         ah,
			logger:       cfg.Logger,
			projectStore: cfg.ProjectStore,
		}
		rgh.registerRoutes(mux)
		cfg.Logger.Info("container registry config endpoints enabled")
	}

	if ah != nil {
		eh := &exportHandler{
			dynClient:             cfg.DynClient,
			reviewManager:         cfg.ChangeReviewManager,
			auth:                  ah,
			orgProvider:           cfg.OrgProvider,
			clusterStore:          cfg.ClusterStore,
			gitopsConfigStore:     cfg.GitOpsConfigStore,
			registryStore:         cfg.RegistryStore,
			templateRegistryStore: cfg.TemplateRegistryStore,
			logger:                cfg.Logger,
			kubeClient:            cfg.KubeClient,
			adminSecret:           cfg.AdminAuthSecret,
		}
		eh.registerRoutes(mux)
		cfg.Logger.Info("config export endpoint enabled")

		chh := &credentialHealthHandler{
			auth:                  ah,
			kubeClient:            cfg.KubeClient,
			orgProvider:           cfg.OrgProvider,
			gitopsConfigStore:     cfg.GitOpsConfigStore,
			registryStore:         cfg.RegistryStore,
			templateRegistryStore: cfg.TemplateRegistryStore,
			logger:                cfg.Logger,
		}
		chh.registerRoutes(mux)
		cfg.Logger.Info("credential health endpoint enabled")
	}

	// Unknown or disabled API endpoints must never fall through to the SPA.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "API endpoint is not available"})
	})
	if cfg.UIDir != "" {
		mux.Handle("/", spaHandler(cfg.UIDir))
		cfg.Logger.Info("serving frontend", "dir", cfg.UIDir)
	}

	var handler http.Handler = reads.mutations(mux)
	if len(cfg.CORSOrigins) > 0 {
		handler = corsMiddleware(cfg.CORSOrigins, handler)
		cfg.Logger.Info("CORS enabled", "origins", cfg.CORSOrigins)
	}

	// Request logging middleware wraps the outermost handler so every
	// request — regardless of path — is logged at Debug level.
	if cfg.Logger != nil {
		handler = requestLogMiddleware(cfg.Logger, handler)
	}

	return &Server{
		httpServer: &http.Server{
			Addr:              cfg.Addr,
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
		},
		logger:        cfg.Logger,
		bg:            &bgWG,
		bgCancel:      bgCancel,
		appHandler:    appH,
		reviews:       cfg.ChangeReviews,
		reviewManager: cfg.ChangeReviewManager,
		reviewWake:    reviewWake,
		reads:         reads,
	}
}

// Handler returns the HTTP handler used by the server. Useful for testing
// with httptest.NewServer without starting a real TCP listener.
func (s *Server) Handler() http.Handler {
	return s.httpServer.Handler
}

// requestLogMiddleware logs every HTTP request at slog.LevelDebug.
// It records method, path, status code, and elapsed time. Health-check
// paths (/healthz, /readyz) are intentionally included so their polling
// cadence is visible when debugging.
func requestLogMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		logger.Debug("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"remote", r.RemoteAddr,
		)
	})
}

// responseRecorder wraps http.ResponseWriter to capture the status code
// written by the handler so it can be included in the access log.
type responseRecorder struct {
	http.ResponseWriter
	status int
}

func (rr *responseRecorder) WriteHeader(code int) {
	rr.status = code
	rr.ResponseWriter.WriteHeader(code)
}

// Run starts the server and blocks until ctx is cancelled, then shuts down
// gracefully.
func (s *Server) Run(ctx context.Context) error {
	readCtx, stopReads := context.WithCancel(ctx)
	defer stopReads()
	s.StartReadModel(readCtx)
	ln, err := net.Listen("tcp", s.httpServer.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.httpServer.Addr, err)
	}

	s.logger.Info("server listening", "addr", ln.Addr().String())

	errCh := make(chan error, 1)
	go func() {
		if err := s.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("server error: %w", err)
	case <-ctx.Done():
		s.logger.Info("shutting down server")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	// Stop accepting connections and drain in-flight HTTP requests first.
	if err := s.httpServer.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("server shutdown: %w", err)
	}

	// Then let already-accepted async pin/unpin tasks finish (a mid-flight git
	// push shouldn't be abandoned). Bounded by the same deadline; if they exceed
	// it, cancel the base context so the remaining tasks unwind.
	s.waitBackground(shutdownTimeout)

	s.logger.Info("server stopped")
	return nil
}

// waitBackground blocks until tracked background tasks finish or the deadline
// passes, then cancels the base context so any stragglers stop. Safe when no
// tasks were ever scheduled.
func (s *Server) waitBackground(timeout time.Duration) {
	if s.bg != nil {
		done := make(chan struct{})
		go func() {
			s.bg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(timeout):
			s.logger.Warn("background tasks did not finish before shutdown deadline")
		}
	}
	if s.bgCancel != nil {
		s.bgCancel()
	}
}

// currentReleaseRedeployer re-runs the target stage's promotion of the release
// it already holds, so its Git values are rewritten.
type currentReleaseRedeployer interface {
	RedeployCurrentRelease(ctx context.Context, project, app, target string) (KargoPromotionResult, error)
}

// verifiedReleasePromoter submits a selected release without publishing or approving it.
type verifiedReleasePromoter interface {
	PromoteVerifiedRelease(context.Context, string, string, string, string, string) (KargoPromotionResult, error)
}

// Preparation must fail closed when an older publisher is installed; unlike
// ordinary publishing, a no-op here cannot safely authorize a promotion.
func (h *PublisherHolder) PrepareAppEnv(ctx context.Context, app *domain.App, env *domain.AppEnvironment) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	preparer, ok := p.(interface {
		PrepareAppEnv(context.Context, *domain.App, *domain.AppEnvironment) error
	})
	if !ok {
		return fmt.Errorf("publisher does not support prepared releases")
	}
	return preparer.PrepareAppEnv(ctx, app, env)
}

func (h *PublisherHolder) SetValidationWorkloads(ctx context.Context, app *domain.App, env *domain.AppEnvironment, active bool) error {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	publisher, ok := p.(validationWorkloadPublisher)
	if !ok {
		return fmt.Errorf("publisher does not support ephemeral validation")
	}
	return publisher.SetValidationWorkloads(ctx, app, env, active)
}

// StartReadModel starts disposable background views. Run calls this automatically;
// embedded Handler users must supply their own lifecycle context.
func (s *Server) StartReadModel(ctx context.Context) { s.reads.start(ctx) }

func (rr *responseRecorder) Unwrap() http.ResponseWriter { return rr.ResponseWriter }
func (rr *responseRecorder) Flush()                      { _ = http.NewResponseController(rr.ResponseWriter).Flush() }

// ReviewValuesRenderer is the optional, read-only publisher capability used to
// preview the same layering/interpolation as direct app-values publication.
type ReviewValuesRenderer interface {
	RenderReviewValues(context.Context, *domain.App, *domain.AppEnvironment, string, []byte) ([]byte, error)
}

func (h *PublisherHolder) RenderReviewValues(ctx context.Context, app *domain.App, env *domain.AppEnvironment, path string, current []byte) ([]byte, error) {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	renderer, ok := p.(ReviewValuesRenderer)
	if !ok {
		return nil, fmt.Errorf("publisher does not support values review rendering")
	}
	return renderer.RenderReviewValues(ctx, app, env, path, current)
}

func (h *PublisherHolder) ProjectExists(ctx context.Context, name string) (bool, error) {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p != nil {
		return p.ProjectExists(ctx, name)
	}
	return false, nil
}

type projectCleaner interface {
	ProjectCleanup(context.Context, string, string, string) (gitops.DeletionPlan, error)
}

func (h *PublisherHolder) ProjectCleanup(ctx context.Context, name, action, revision string) (gitops.DeletionPlan, error) {
	h.mu.RLock()
	p := h.p
	h.mu.RUnlock()
	if p == nil {
		return gitops.DeletionPlan{}, nil
	}
	cleaner, ok := p.(projectCleaner)
	if !ok {
		return gitops.DeletionPlan{}, fmt.Errorf("publisher does not support safe cleanup")
	}
	return cleaner.ProjectCleanup(ctx, name, action, revision)
}

type sharedPublisher interface {
	PublishSharedBinding(context.Context, string, *corev1.PersistentVolume, *corev1.PersistentVolumeClaim) error
}

func (h *PublisherHolder) PublishSharedBinding(ctx context.Context, ref string, pv *corev1.PersistentVolume, pvc *corev1.PersistentVolumeClaim) error {
	h.mu.RLock()
	p, ok := h.p.(sharedPublisher)
	h.mu.RUnlock()
	if !ok {
		return errors.New("GitOps publisher unavailable")
	}
	return p.PublishSharedBinding(ctx, ref, pv, pvc)
}
