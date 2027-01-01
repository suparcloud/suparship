package server

import (
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
)

// This file defines app-oriented API DTOs. Routes and handlers that serve
// these types are registered in rbac.go via appHandler. Legacy service-oriented
// DTOs in inventory.go, services.go, previews.go, and promote.go are retained
// for backwards compatibility; see docs/migration-app-model.md.

// --- Shared sub-DTOs ---

// AppTemplateRefDTO is the serialized form of the template an app was created
// from. Both name and version are exposed so callers can reproduce the exact
// template state without probing the templates endpoint.
type AppTemplateRefDTO struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// AppSecretRefDTO is the serialized representation of a secret reference bound
// to an app. No plaintext secret values are included; only the reference path.
type AppSecretRefDTO struct {
	Name      string `json:"name"`
	SecretRef string `json:"secretRef"`
}

// ComponentSummaryDTO describes a single runtime component within an app
// (e.g. "web", "worker", "cron"). It is a read-only view; mutations go through
// the app spec update endpoint.
type ComponentSummaryDTO struct {
	PreviewOverrides map[string]domain.PreviewOverride `json:"previewOverrides,omitempty"`
	Name             string                            `json:"name"`
	Type             string                            `json:"type"`
	Enabled          bool                              `json:"enabled"`
	ExposeMode       string                            `json:"exposeMode,omitempty"`
	// Template is the component's own template name (every component carries one
	// in the unified model).
	Template string `json:"template,omitempty"`
	// TemplateVersion is the chart version this component is PINNED to — the
	// version the publisher actually renders from. Returned so an edit can round-
	// trip it back on PATCH instead of silently re-pinning to registry latest.
	TemplateVersion string `json:"templateVersion,omitempty"`
	// LatestVersion is the newest archived version of THIS component's template.
	// Empty means the template is not version-managed (a built-in with no
	// archives), in which case no upgrade affordance should be shown.
	LatestVersion string `json:"latestVersion,omitempty"`
	// UpgradeAvailable reports that LatestVersion is newer than TemplateVersion
	// (the APP-WIDE pin).
	UpgradeAvailable bool `json:"upgradeAvailable,omitempty"`
	// EnvUpgradeAvailable reports, per environment that pins THIS component to
	// a different version than the app-wide pin, whether LatestVersion is newer
	// than that env's effective version. Envs without an entry follow
	// UpgradeAvailable. Lets the UI show the badge for the selected env rather
	// than for the app-wide pin.
	EnvUpgradeAvailable map[string]bool `json:"envUpgradeAvailable,omitempty"`
	// Values is the component's base Helm values overlay (all environments) — its
	// value-based config, editable on the app detail page (composed apps).
	Values map[string]any `json:"values,omitempty"`
	// EnvValues holds this component's per-environment overlay overrides keyed by
	// env name (each deep-merged over Values for that env at publish). Populated
	// from EnvironmentDefaults[env].ComponentValues[name] so the detail page can
	// edit per-env component values.
	EnvValues map[string]map[string]any `json:"envValues,omitempty"`
	// InheritAppVars / EnvVars expose the component's APP-WIDE env policy for the
	// detail page (inherit all app vars, or a curated subset).
	InheritAppVars *bool                `json:"inheritAppVars,omitempty"`
	EnvVars        []ComponentEnvVarDTO `json:"envVars,omitempty"`
	// EnvEnvVars holds this component's per-environment variable overrides keyed
	// by env name — each layered over InheritAppVars/EnvVars for that env only
	// (posture replaced when set, entries merged by name). Populated from
	// EnvironmentDefaults[env].ComponentEnvVars[name].
	EnvEnvVars map[string]ComponentEnvOverrideDTO `json:"envEnvVars,omitempty"`
	// Images exposes the component's Kargo image bindings (repo + tag-key).
	Images []ComponentImageDTO `json:"images,omitempty"`
	// Stateful reports whether this component renders as its own prune-disabled
	// Application (a database/cache).
	Stateful                    bool   `json:"stateful,omitempty"`
	ReleaseValidationDataPolicy string `json:"releaseValidationDataPolicy,omitempty"`
	// EnabledInPreview reports the EFFECTIVE preview inclusion for this component
	// (explicit PreviewEnabled, else the type default). The detail page shows a
	// "no preview" badge when false. PreviewEnabled carries the raw stored override
	// (nil when defaulting) so the editor can distinguish default from explicit.
	EnabledInPreview           bool  `json:"enabledInPreview"`
	PreviewEnabled             *bool `json:"previewEnabled,omitempty"`
	ReleaseValidationEnabled   *bool `json:"releaseValidationEnabled,omitempty"`
	EnabledInReleaseValidation bool  `json:"enabledInReleaseValidation"`
}

// AppReleaseRefDTO identifies the deployed release version for one environment
// instance. All fields are optional; a nil release means nothing has been
// promoted to that environment yet.
type AppReleaseRefDTO struct {
	Image  string `json:"image,omitempty"`
	Tag    string `json:"tag,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// AppStatusSummaryDTO is a coarse runtime health summary for one environment
// instance, derived from cluster observations. Phase matches the domain
// Status* constants (e.g. "running", "degraded", "not-deployed").
type AppStatusSummaryDTO struct {
	Clusters     []domain.ClusterRuntimeStatus `json:"clusters,omitempty"`
	Phase        string                        `json:"phase"`
	Replicas     int32                         `json:"replicas"`
	Available    int32                         `json:"available"`
	LastDeployed string                        `json:"lastDeployed,omitempty"`
	Diagnostics  []DiagnosticDTO               `json:"diagnostics,omitempty"`
	// Components is the per-component live health of a composed app (keyed by
	// component name). Empty for single-component apps. Lets the UI show which
	// component of a composed app is degraded.
	Components []ComponentRuntimeStatusDTO `json:"components,omitempty"`
}

// ComponentRuntimeStatusDTO is one composed component's live health.
type ComponentRuntimeStatusDTO struct {
	Component string `json:"component"`
	Phase     string `json:"phase"`
	Replicas  int32  `json:"replicas"`
	Available int32  `json:"available"`
	// Image/Tag: what this component's workload is actually running. Lets the
	// UI flag a composed app whose components ended up on different tags.
	Image string `json:"image,omitempty"`
	Tag   string `json:"tag,omitempty"`
}

// DiagnosticDTO is one human-readable problem report surfaced from the
// delivery pipeline (ArgoCD / External Secrets).
type DiagnosticDTO struct {
	Source  string `json:"source"`
	Level   string `json:"level"`
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	Hint    string `json:"hint,omitempty"`
	Cluster string `json:"cluster,omitempty"`
}

// PreviewMetaDTO carries preview-specific metadata embedded in an environment
// summary. It is non-nil only when EnvType == "preview".
type PreviewMetaDTO struct {
	// PreviewName is the logical name of the preview (e.g. "pr-42").
	PreviewName string `json:"previewName"`
	// BaseEnv is the stable environment this preview was cloned from (e.g.
	// "staging"). Empty for previews created before this was tracked; the UI then
	// falls back to the default base env (first stable env).
	BaseEnv string `json:"baseEnv,omitempty"`
	// CreatedAt is the RFC 3339 creation timestamp of the preview.
	CreatedAt string `json:"createdAt,omitempty"`
}

// --- Environment summary ---

// AppEnvironmentSummaryDTO is the per-environment state of an app. It combines
// the desired release intent (what should be running) with the live runtime
// status observed from the cluster (what is actually running).
//
// EnvType is one of "staging", "prod", "preview". When EnvType is "preview",
// the Preview field is populated with additional metadata.
type AppEnvironmentSummaryDTO struct {
	EnvName string `json:"envName"`
	EnvType string `json:"envType"`
	// Order is the position in the promotion pipeline (lower = earlier; the first
	// stable env is the default preview base env). Preview envs have Order 0.
	Order     int    `json:"order"`
	Namespace string `json:"namespace"`
	// URLs are the ingress hostnames assigned to this environment instance.
	// Always a non-nil slice; empty when no ingress has been provisioned.
	URLs    []string            `json:"urls"`
	Release *AppReleaseRefDTO   `json:"release,omitempty"`
	Status  AppStatusSummaryDTO `json:"status"`
	Preview *PreviewMetaDTO     `json:"preview,omitempty"`
	// Deploy reports whether a direct-delivery app deploys to this env (effective:
	// explicit opt-in/out, else base default-on / higher default-off). Always true
	// for pipeline apps. IsBase marks the base (lowest-Order stable) env, which
	// deploys by default. Both drive the per-env deploy toggles in the UI.
	Deploy bool `json:"deploy"`
	IsBase bool `json:"isBase"`
	// PinnedTag / PinnedFrom report that this stable env is pinned to a specific
	// image (e.g. a PR preview promoted without merging): CD is paused for the env
	// until it's unpinned. Empty when not pinned.
	PinnedTag  string `json:"pinnedTag,omitempty"`
	PinnedFrom string `json:"pinnedFrom,omitempty"`
	// Suspended reports that this env's workload is scaled down via the suspend
	// op (env stays published; resume brings it back). Absent when running.
	Suspended bool `json:"suspended,omitempty"`
}

// --- App summary (list view) ---

// AppSummaryDTO is the condensed view of an app used in list responses. It
// surfaces the primary stable-environment status and URLs so the dashboard can
// render a useful row without a separate detail fetch.
//
// Status is the aggregate across the app's deployed stable environments
// (summaryPhase); URLs are the union of those environments' ingress URLs.
// Environments carries per-env status so list views need no separate per-app
// request. Components are included so callers can distinguish single- from
// multi-component apps without a detail fetch.
type AppSummaryDTO struct {
	Name        string            `json:"name"`
	Project     string            `json:"project"`
	DisplayName string            `json:"displayName,omitempty"`
	Description string            `json:"description,omitempty"`
	Template    AppTemplateRefDTO `json:"template"`
	// Status is the aggregate runtime status across deployed stable environments.
	Status AppStatusSummaryDTO `json:"status"`
	// URLs are the primary ingress hostnames (stable environments only).
	URLs []string `json:"urls"`
	// Environments is the per-environment status in promotion order (stable envs
	// by Order, previews last). Mirrors AppDetailDTO.Environments.
	Environments []AppEnvironmentSummaryDTO `json:"environments"`
	Components   []ComponentSummaryDTO      `json:"components"`
}

// --- App detail (single-app view) ---

// AppDetailDTO is the full view of an app, including all environment instances,
// component topology, template reference, curated values, and secret refs.
// Secret values are never included; only reference strings are returned.
type AppDetailDTO struct {
	PreviewDependencies         map[string][]domain.PreviewDependency `json:"previewDependencies,omitempty"`
	PreviewStorage              map[string][]domain.PreviewMount      `json:"previewStorage,omitempty"`
	LegacyService               bool                                  `json:"legacyService,omitempty"`
	DeploymentAlertDelayMinutes int                                   `json:"deploymentAlertDelayMinutes,omitempty"`
	SlackChannel                string                                `json:"slackChannel,omitempty"`
	GitHubRepository            string                                `json:"githubRepository,omitempty"`
	Name                        string                                `json:"name"`
	Project                     string                                `json:"project"`
	DisplayName                 string                                `json:"displayName,omitempty"`
	Description                 string                                `json:"description,omitempty"`
	Template                    AppTemplateRefDTO                     `json:"template"`
	// Values holds the curated (non-secret) template input values.
	Values     map[string]any        `json:"values"`
	SecretRefs []AppSecretRefDTO     `json:"secretRefs"`
	Components []ComponentSummaryDTO `json:"components"`
	// Environments includes stable (staging, prod) and preview instances.
	Environments []AppEnvironmentSummaryDTO `json:"environments"`
	// ClusterOverrides surfaces stored per-(env, cluster) value overrides keyed
	// env → cluster, so the UI can edit them. Only populated for envs that have
	// any. Mirrors what the edit PATCH accepts.
	ClusterOverrides map[string]map[string]domain.ClusterValueOverride `json:"clusterOverrides,omitempty"`
	// TargetClusters surfaces the per-env cluster-targeting selection keyed by
	// environment name → cluster names. A value of ["*"] means all of the env's
	// clusters (tracks the env); an explicit list means that subset; an omitted
	// env inherits the env default. Only populated for envs that set one.
	TargetClusters map[string][]string `json:"targetClusters,omitempty"`
	NextTargets    map[string][]string `json:"nextTargets,omitempty"`
	// RawValues surfaces the app-level freeform Helm values overlay so the UI can
	// edit it. Omitted when unset.
	RawValues map[string]any `json:"rawValues,omitempty"`
	// EnvTemplateVersions surfaces env-scoped template version pins, keyed env
	// name → component name → version (reserved "" component key = the
	// app-level pin of a component-less app). Present only while envs diverge —
	// converged pins fold into the app-wide component versions.
	EnvTemplateVersions map[string]map[string]string `json:"envTemplateVersions,omitempty"`
	// EnvRawValues surfaces per-environment overlays keyed by env name, for envs
	// that have one. Mirrors what the edit PATCH accepts.
	EnvRawValues map[string]map[string]any `json:"envRawValues,omitempty"`
	// CD surfaces the app's continuous-delivery settings (external-CD tag
	// ownership) so the UI can render and edit the toggle. Always present.
	CD CDConfigDTO `json:"cd"`
	// Images surfaces the app's per-slot image repository bindings so the UI can
	// render and edit them. Omitted when the app has none.
	Images []AppImageBindingDTO `json:"images,omitempty"`
	// DeliveryMode is "pipeline" (Kargo + promotion) or "direct" (deploy each env
	// from values, no Kargo). Always present; "" is treated as pipeline.
	DeliveryMode string `json:"deliveryMode"`
	// PreviewsEnabled reports whether this app supports preview (ephemeral PR)
	// environments. Defaults to true on create; editable via the update endpoint.
	PreviewsEnabled bool `json:"previewsEnabled"`
	// TemplateLatestVersion is the newest archived version of the app's PRIMARY
	// template. Empty when that template isn't version-managed.
	TemplateLatestVersion string `json:"templateLatestVersion,omitempty"`
	// UpgradesAvailable counts the components with a newer template version. The
	// app-level upgrade affordance keys off this, so it works for a composed app
	// whose components sit on different templates.
	UpgradesAvailable int `json:"upgradesAvailable,omitempty"`
	// EnvUpgradesAvailable is UpgradesAvailable computed per stable environment
	// against that env's EFFECTIVE versions (env pin, else app-wide pin).
	EnvUpgradesAvailable map[string]int `json:"envUpgradesAvailable,omitempty"`
	// TemplateVersions lists the archived versions of every template this app's
	// components use, keyed by template name, newest first. Served here so the
	// upgrade picker needs no extra round-trips (one per distinct template).
	TemplateVersions map[string][]TemplateVersionDTO `json:"templateVersions,omitempty"`
}

// CDConfigDTO mirrors domain.CDConfig on the wire. When Managed is true an
// external CD controller (Kargo) owns the deployed image tag and the publisher
// preserves it across republishes (see domain.CDConfig). The tag-keys are
// declared by the template's image slots; the repository each slot watches is
// bound per-app via the Images field, not here.
type CDConfigDTO struct {
	ReleaseValidationManaged *bool `json:"releaseValidationManaged,omitempty"`
	// PromotionSources is a read-only resolved target-to-source map; empty values are Warehouse roots.
	PromotionSources             map[string]string   `json:"promotionSources,omitempty"`
	ReleaseValidationMode        *string             `json:"releaseValidationMode,omitempty"`
	ReleaseValidationEnvironment *string             `json:"releaseValidationEnvironment,omitempty"`
	Verification                 map[string][]string `json:"verification,omitempty"`
	Managed                      bool                `json:"managed"`
	// AutoPromote opts a pipeline app into automatic promotion to prod once
	// staging is healthy (see domain.CDConfig.AutoPromote).
	AutoPromote bool `json:"autoPromote"`
	// ImagesConfigured reports that the user has saved a CD image selection at
	// least once (see domain.CDConfig.ImagesConfigured). Read-only from the UI's
	// standpoint — the server sets it whenever an image selection is submitted; it
	// tells the Images panel that an empty selection means "watch nothing" rather
	// than the template-inherited default.
	ImagesConfigured bool `json:"imagesConfigured"`
}

// AppImageBindingDTO mirrors domain.AppImageBinding on the wire: a chart image
// (discovered in the app's Helm values, identified by TagKey) the app has
// selected for external CD. No repository — it's read from the values at publish.
type AppImageBindingDTO struct {
	Name              string `json:"name"`
	TagKey            string `json:"tagKey"`
	TagPattern        string `json:"tagPattern,omitempty"`
	SelectionStrategy string `json:"selectionStrategy,omitempty"`
}

// --- Response wrappers ---

// AppListResponse is the JSON body for GET /api/v1/projects/{project}/apps.
type AppListResponse struct {
	Project string          `json:"project"`
	Apps    []AppSummaryDTO `json:"apps"`
}

// AppDetailResponse is the JSON body for GET /api/v1/projects/{project}/apps/{app}.
type AppDetailResponse struct {
	App AppDetailDTO `json:"app"`
}

// AppEnvironmentsResponse is the JSON body for
// GET /api/v1/projects/{project}/apps/{app}/environments.
type AppEnvironmentsResponse struct {
	Project      string                     `json:"project"`
	AppName      string                     `json:"appName"`
	Environments []AppEnvironmentSummaryDTO `json:"environments"`
}

// AppEnvironmentResponse is the JSON body for
// GET /api/v1/projects/{project}/apps/{app}/environments/{env}.
type AppEnvironmentResponse struct {
	Environment AppEnvironmentSummaryDTO `json:"environment"`
}

// --- App creation request / response ---

// ComponentCreateDTO allows callers to explicitly define a component when
// creating an app. When the Components list is omitted from the request body,
// the handler derives a default component from the template category.
// ComponentCreateDTO represents a component as specified in the create-app
// request body. When absent from the request, the handler derives a default
// component from the template category.
type ComponentCreateDTO struct {
	// Name must be a valid DNS label (lowercase alphanumeric and hyphens).
	Name string `json:"name"`
	// Type must be one of "web", "worker", or "cron".
	Type string `json:"type"`
	// Enabled controls whether this component is active. Defaults to true.
	Enabled bool `json:"enabled"`
	// ExposeMode selects which routing profile (disabled/internal/external)
	// the chart should use for this component. Empty is treated as
	// "disabled" — the component runs without any ingress.
	ExposeMode string `json:"exposeMode,omitempty"`
	// Template, when set, gives this component its OWN chart — the app becomes a
	// composition of components each rendered by its own template (api→web-service,
	// worker→worker, migrate→job). Omitted = inherit the app-level template. An
	// app is composed when EVERY component sets this (all-or-nothing, enforced by
	// domain.ValidateComposedComponents).
	Template *ComponentTemplateDTO `json:"template,omitempty"`
	// Values is this component's Helm values overlay, deep-merged onto its chart's
	// values at publish (value-based, schema-agnostic config — image, port,
	// command, resources, etc. in the shape THIS chart expects). Mirrors the
	// app-level rawValues.
	Values map[string]any `json:"values,omitempty"`
	// InheritAppVars controls whether the component blanket-envFroms the app-wide
	// <app>-config + <app>-secrets. nil/true = inherit (default); false = the
	// component sees only its EnvVars (+ addon/extra sources).
	InheritAppVars *bool `json:"inheritAppVars,omitempty"`
	// EnvVars is the component's curated env: each entry a literal value or a
	// selected/renamed key of <app>-config (fromConfig) / <app>-secrets (fromSecret).
	EnvVars []ComponentEnvVarDTO `json:"envVars,omitempty"`
	// Images binds this component's container image(s) for Kargo CD: the repo to
	// watch and the tag-key path in this component's own values overlay.
	Images []ComponentImageDTO `json:"images,omitempty"`
	// Stateful marks a database/cache component: it renders as its own prune-
	// disabled ArgoCD Application (lifecycle decoupled from the app's auto-sync).
	Stateful                    bool   `json:"stateful,omitempty"`
	ReleaseValidationDataPolicy string `json:"releaseValidationDataPolicy,omitempty"`
	// PreviewEnabled overrides whether this component is included in preview envs.
	// Omit (nil) for the type default (web/worker on; stateful + job/cron off).
	PreviewEnabled           *bool `json:"previewEnabled,omitempty"`
	ReleaseValidationEnabled *bool `json:"releaseValidationEnabled,omitempty"`
}

// ComponentEnvVarDTO is one curated env entry (exactly one source set).
type ComponentEnvVarDTO struct {
	Name       string `json:"name"`
	Value      string `json:"value,omitempty"`
	FromConfig string `json:"fromConfig,omitempty"`
	FromSecret string `json:"fromSecret,omitempty"`
}

// ComponentEnvOverrideDTO is one environment's override of a component's
// variable settings (read side of EnvironmentDefaults[env].ComponentEnvVars).
type ComponentEnvOverrideDTO struct {
	InheritAppVars *bool                `json:"inheritAppVars,omitempty"`
	EnvVars        []ComponentEnvVarDTO `json:"envVars,omitempty"`
}

// ComponentEnvVarsPatchDTO patches ONE component's env-var settings on update
// without resending the whole components list (which would replace structure).
// The component-variables drawer uses this so a variables tweak can't collide
// with structural edits.
type ComponentEnvVarsPatchDTO struct {
	// InheritAppVars, when non-nil, sets the inherit toggle.
	InheritAppVars *bool `json:"inheritAppVars,omitempty"`
	// EnvVars, when non-nil, REPLACES the component's env-var list ([] clears).
	EnvVars *[]ComponentEnvVarDTO `json:"envVars,omitempty"`
}

// ComponentImageDTO is one composed-component image selection for Kargo CD. The
// repository is discovered from the component's values (keyed by TagKey); it is
// carried here only as a legacy/BYO fallback.
type ComponentImageDTO struct {
	Name              string `json:"name,omitempty"`
	TagKey            string `json:"tagKey"`
	Repository        string `json:"repository,omitempty"`
	TagPattern        string `json:"tagPattern,omitempty"`
	SelectionStrategy string `json:"selectionStrategy,omitempty"`
}

// ComponentTemplateDTO names a per-component template for a composed app. Version
// is optional; when empty the handler pins it from the resolved template.
type ComponentTemplateDTO struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

// createAppRequest is the JSON body for POST /api/v1/projects/{project}/apps.
// Template is required; all other fields are optional unless the referenced
// template marks specific inputs as required.
type createAppRequest struct {
	// ServiceApplications gives new workspace services separate Argo CD identities.
	ServiceApplications bool `json:"serviceApplications,omitempty" yaml:"serviceApplications,omitempty"`

	DeploymentAlertDelayMinutes int    `json:"deploymentAlertDelayMinutes,omitempty"`
	SlackChannel                string `json:"slackChannel,omitempty"`
	GitHubRepository            string `json:"githubRepository,omitempty"`
	// Name is the unique identifier for the app within the project.
	// Must be a valid DNS label (lowercase alphanumeric and hyphens, 2–63 chars).
	Name string `json:"name"`
	// DisplayName is a human-friendly label shown in the UI.
	DisplayName string `json:"displayName,omitempty"`
	// Description provides optional context about the app's purpose.
	Description string `json:"description,omitempty"`
	// Template is the name of the golden-path template to create this app from.
	Template string `json:"template"`
	// Values holds curated template input values (no secrets).
	Values map[string]any `json:"values"`
	// SecretRefs maps secret input names to Kubernetes Secret references.
	// Values are resolved at runtime; no plaintext secrets are accepted.
	SecretRefs []AppSecretRefDTO `json:"secretRefs"`
	// ComponentToggles overrides the enabled state of optional (non-required)
	// components declared in the template. Keys are component names; values
	// are the desired enabled state. Required components ignore this field.
	// When absent, the template's defaultEnabled value is used for each
	// component. Has no effect when Components is also supplied.
	ComponentToggles map[string]bool `json:"componentToggles,omitempty"`
	// Components is optional and bypasses the template-derived component
	// initialisation entirely when provided. Prefer ComponentToggles for
	// templates that declare a spec.components section. When absent, the
	// handler initialises components from the template via ComponentToggles.
	Components []ComponentCreateDTO `json:"components,omitempty"`
	// NamespaceScope controls whether this app deploys into a dedicated
	// namespace ("app", default) or the shared project namespace ("project").
	NamespaceScope string `json:"namespaceScope,omitempty"`
	// NamespacePattern overrides org/project defaults. Only applies when
	// NamespaceScope is "app". Tokens: {org}, {project}, {app}, {env}.
	NamespacePattern string `json:"namespacePattern,omitempty"`
	// RawValues is an optional freeform Helm values overlay deep-merged onto the
	// generated chart values at publish. String leaves may reference
	// ((platform.*))/((vars.*)) tokens. No secrets.
	RawValues map[string]any `json:"rawValues,omitempty"`
	// TargetClusters selects, per environment, which of the env's clusters this
	// app deploys to, keyed by environment name → cluster names. A value of
	// ["*"] means all of the env's clusters (tracks the env); an explicit list
	// means that subset; an omitted env inherits the env default. Cluster names
	// must be members of that env's registered ClusterRefs.
	TargetClusters map[string][]string `json:"targetClusters,omitempty"`
	// CD configures external-CD (Kargo) ownership of the image tag. Optional;
	// omit to leave it disabled.
	CD *CDConfigDTO `json:"cd,omitempty"`
	// Images binds the template's image slots to concrete repositories for this
	// app, keyed by slot Name. Optional; omit for the legacy single-image flow.
	Images []AppImageBindingDTO `json:"images,omitempty"`
	// DeliveryMode is "pipeline" (default) or "direct". Omit to inherit the
	// template's declared default (else pipeline).
	DeliveryMode string `json:"deliveryMode,omitempty"`
	// EnvConfig holds app-level (all-environments) non-secret env vars set at
	// creation (the create wizard's "Environment variables" section). Unlike
	// secrets, these are committed to Git (the app's ConfigMap), so they ride
	// along in the create request. SecretRefs may also be supplied here.
	EnvConfig *EnvConfigDTO `json:"envConfig,omitempty"`
	// EnvConfigByEnv holds per-environment config-var overrides keyed by env name,
	// each winning over EnvConfig for that env.
	EnvConfigByEnv map[string]EnvConfigDTO `json:"envConfigByEnv,omitempty"`
	// EnvComponentValues holds per-(env, component) Helm values overlays set at
	// creation, keyed env → component → overlay. A new app deploys to its base env
	// only, so the create wizard populates just that env; other envs are tuned later
	// via the per-component editor. Folded into EnvironmentDefaults[env].ComponentValues
	// after Create (mirrors the update path). Component-level values are per-env only —
	// there is no all-envs component base set at creation.
	EnvComponentValues map[string]map[string]map[string]any `json:"envComponentValues,omitempty"`
	// EnvComponentEnvVars holds per-(env, component) variable overrides set at
	// creation, keyed env → component → settings, layered over the component's
	// app-wide InheritAppVars/EnvVars for that env only. Folded into
	// EnvironmentDefaults[env].ComponentEnvVars after Create.
	EnvComponentEnvVars map[string]map[string]ComponentEnvVarsPatchDTO `json:"envComponentEnvVars,omitempty"`
}

// createAppResponse is the JSON body returned on a successful app creation.
// The full app detail (including default environments) is included so the
// caller does not need a subsequent GET.
type createAppResponse struct {
	App AppDetailDTO `json:"app"`
}

// updateAppRequest is the JSON body for PATCH /api/v1/projects/{p}/apps/{a}.
// Every field is a pointer so absent = leave unchanged (vs. present-but-empty
// = clear). Only metadata + template input Values are editable here; the
// template name is immutable and the version is changed via the dedicated
// upgrade-template endpoint. Components/addons/namespace are not yet editable.
type previewOverridePatch struct {
	Service  string                 `json:"service"`
	BaseEnv  string                 `json:"baseEnv"`
	Override domain.PreviewOverride `json:"override"`
}

type updateAppRequest struct {
	PreviewOverride             *previewOverridePatch `json:"previewOverride,omitempty"`
	RemoveComponent             string                `json:"removeComponent,omitempty"`
	DeploymentAlertDelayMinutes *int                  `json:"deploymentAlertDelayMinutes,omitempty"`
	SlackChannel                *string               `json:"slackChannel,omitempty"`
	GitHubRepository            *string               `json:"githubRepository,omitempty"`
	ComponentValidationPolicies map[string]string     `json:"componentValidationPolicies,omitempty"`
	DisplayName                 *string               `json:"displayName,omitempty"`
	Description                 *string               `json:"description,omitempty"`
	Values                      *map[string]any       `json:"values,omitempty"`
	// Template, when set, must equal the current template name — editing the
	// template here is rejected (use upgrade-template for the version).
	Template string `json:"template,omitempty"`
	// ClusterOverrides, when non-nil, replaces the per-(env, cluster) value
	// overrides keyed env → cluster. Only meaningful for fan-out ("all" mode)
	// environments; each entry is deep-merged over the env values for that
	// cluster at publish. Omit to leave existing overrides untouched.
	ClusterOverrides map[string]map[string]domain.ClusterValueOverride `json:"clusterOverrides,omitempty"`
	// TargetClusters, when non-nil, updates the supplied environments’ cluster-targeting
	// selection keyed by environment name → cluster names. A value of ["*"]
	// means all of the env's clusters (tracks the env); an explicit list means
	// that subset; an empty list inherits the default and omitted environments stay unchanged. Cluster names
	// must be members of that env's registered ClusterRefs.
	TargetClusters map[string][]string `json:"targetClusters,omitempty"`
	// RawValues, when non-nil, replaces the app-level freeform Helm values
	// overlay. Send an empty object to clear it.
	RawValues *map[string]any `json:"rawValues,omitempty"`
	// EnvRawValues, when non-nil, replaces per-environment freeform Helm values
	// overlays keyed by environment name. Each entry overrides (deep-merges over)
	// the app-level RawValues at publish. Omit to leave existing overlays intact.
	EnvRawValues map[string]map[string]any `json:"envRawValues,omitempty"`
	// Components, when non-nil, REPLACES the app's component list (edit-composed:
	// add / remove / retemplate). Each component's template is resolved+pinned and
	// composed invariants validated, exactly as at create. Turning an app composed
	// (≥2 components) or back to single flips the render mode; the publisher prunes
	// the stale-mode tree. Omit to leave components unchanged.
	Components []ComponentCreateDTO `json:"components,omitempty"`
	// ComponentValues, when non-nil, sets the base (all-env) Helm values overlay
	// for the named composed components (keyed by component name). Only the named
	// components are changed; others are left intact. Unknown names are rejected.
	ComponentValues map[string]map[string]any `json:"componentValues,omitempty"`
	// EnvComponentValues, when non-nil, sets per-(env, component) Helm values
	// overlays keyed env → component → overlay, each deep-merged over the
	// component's base Values for that env only. Only the named (env, component)
	// pairs are changed; an empty overlay clears that pair's override.
	EnvComponentValues map[string]map[string]map[string]any `json:"envComponentValues,omitempty"`
	// ComponentEnvVars patches the named components' env-var settings
	// (inheritAppVars + curated/added envVars) without touching component
	// structure — the component-variables drawer's write path.
	ComponentEnvVars map[string]ComponentEnvVarsPatchDTO `json:"componentEnvVars,omitempty"`
	// EnvComponentEnvVars patches per-(env, component) variable overrides keyed
	// env → component → patch, each layered over the component's app-wide
	// settings for that env only (the variables drawer's "<env> only" scope).
	// InheritAppVars sets/clears the env's posture override; EnvVars replaces
	// the env's entry list ([] clears). A patch that leaves the pair empty
	// removes it. Only the named pairs change.
	EnvComponentEnvVars map[string]map[string]ComponentEnvVarsPatchDTO `json:"envComponentEnvVars,omitempty"`
	// CD, when non-nil, replaces the app's continuous-delivery settings
	// (external-CD tag ownership). Omit to leave unchanged.
	CD *CDConfigDTO `json:"cd,omitempty"`
	// Images, when non-nil, replaces the app's per-slot image repository
	// bindings (keyed by slot Name). Send an empty array to clear them; omit to
	// leave unchanged.
	Images *[]AppImageBindingDTO `json:"images,omitempty"`
	// ComponentImages, when non-nil, replaces the Kargo image selection of the named
	// composed components (keyed by component name → its image selections). Lets the
	// single app-level Images panel manage a composed app's per-component images.
	// Omit to leave unchanged; a component mapped to an empty array clears it.
	ComponentImages map[string][]ComponentImageDTO `json:"componentImages,omitempty"`
	// DeliveryMode, when non-empty, switches the app's delivery mode ("pipeline"
	// or "direct"). Omit to leave unchanged.
	DeliveryMode string `json:"deliveryMode,omitempty"`
	// DeployEnvs, for direct-delivery apps, opts environments in/out of being
	// deployed, keyed by env name → deploy. Applied to each env's per-env Deploy
	// flag and re-published (opting in writes the env; opting out leaves a running
	// env in place — use the undeploy endpoint to remove it). Omit to leave
	// unchanged.
	DeployEnvs map[string]bool `json:"deployEnvs,omitempty"`
	// PreviewsEnabled, when non-nil, toggles whether this app supports preview
	// (ephemeral PR) environments. Omit to leave unchanged.
	PreviewsEnabled *bool `json:"previewsEnabled,omitempty"`
}

// updateAppResponse mirrors createAppResponse for the edit endpoint.
type updateAppResponse struct {
	App AppDetailDTO `json:"app"`
}

// --- App-scoped preview DTOs ---

// AppPreviewSummaryDTO is the app-oriented view of a single preview environment.
// Unlike the service-scoped PreviewDTO, this type references the owning app by
// name rather than the internal service name, and embeds a full status summary.
type AppPreviewSummaryDTO struct {
	Lease       *domain.PreviewLease `json:"lease,omitempty"`
	PullRequest int                  `json:"pullRequest,omitempty"`
	Name        string               `json:"name"`
	AppName     string               `json:"appName"`
	Project     string               `json:"project"`
	Namespace   string               `json:"namespace"`
	// BaseEnv is the stable env this preview clones (e.g. "staging"). Empty for
	// previews created before this was tracked.
	BaseEnv string              `json:"baseEnv,omitempty"`
	Status  AppStatusSummaryDTO `json:"status"`
	// URLs are the ingress hostnames assigned to this preview instance.
	// Always a non-nil slice; empty when no ingress has been provisioned.
	URLs []string `json:"urls"`
	// Release is the deployed release for this preview, when available.
	Release   *AppReleaseRefDTO `json:"release,omitempty"`
	CreatedAt string            `json:"createdAt,omitempty"`
}

// AppPreviewsResponse is the JSON body for app-scoped preview list responses
// (GET /api/v1/projects/{project}/apps/{app}/previews).
type AppPreviewsResponse struct {
	Policy   rbac.PreviewPolicy     `json:"policy"`
	Project  string                 `json:"project"`
	AppName  string                 `json:"appName"`
	Previews []AppPreviewSummaryDTO `json:"previews"`
}

// CreateAppPreviewRequest is the JSON body for
// POST /api/v1/projects/{project}/apps/{app}/previews.
//
// Name accepts a raw identifier such as a Git branch name ("feature/my-branch")
// or PR ref ("PR-42"). It is sanitized deterministically via
// domain.SanitizePreviewName before validation and storage.
type CreateAppPreviewRequest struct {
	Overrides map[string]domain.PreviewOverride `json:"overrides,omitempty"`
	Services  []string                          `json:"services,omitempty"`
	Duration  string                            `json:"duration,omitempty"`
	// PullRequest optionally links this preview to a GitHub PR in the configured repository.
	PullRequest int    `json:"pullRequest,omitempty"`
	Name        string `json:"name"`
	// BaseEnv is the stable environment the preview clones (cluster + per-env
	// config/secrets). Optional — defaults to the project's first stable env by
	// promotion order (conventionally "staging"). Pass "prod" to base a preview
	// on prod. Must name an existing stable env of the app.
	BaseEnv string `json:"baseEnv,omitempty"`
	// ImageTag overrides the image tag for this preview (every image the app's
	// template maps). Optional — when empty the preview inherits the base env's
	// image. CI typically passes the tag it just built for the PR (e.g. the
	// commit SHA). Re-POSTing with a new tag re-publishes the preview (upsert).
	ImageTag string `json:"imageTag,omitempty"`
}

// --- App-scoped promotion DTOs ---

// PromotionTargets is an optional destination override. An explicit empty
// list restores environment defaults. Previous guards against stale reviews.
type PromotionTargets struct {
	Clusters       []string `json:"clusters"`
	Previous       []string `json:"previous"`
	Remember       bool     `json:"remember"`
	ConfirmRemoval bool     `json:"confirmRemoval"`
}

// AppPromoteRequest is the JSON body for
// POST /api/v1/projects/{project}/apps/{app}/promote.
// TargetEnvironment must be the logical name of an environment that exists in
// the project and is higher in the promotion order than the current one.
type AppPromoteRequest struct {
	Targets *PromotionTargets `json:"targets,omitempty"`
	// Freight selects an immutable release already verified upstream.
	Freight           string `json:"freight,omitempty"`
	TargetEnvironment string `json:"targetEnvironment"`
	// Redeploy re-runs the promotion of the release the target environment
	// already holds, rewriting its image tags in Git. Use it to repair an
	// environment whose values lost the promoted tag. Freight must be empty.
	Redeploy bool `json:"redeploy,omitempty"`
}

// KargoPromotionDTO describes a Kargo Promotion CR created by the promote endpoint.
// It is populated only when the server is configured with a KargoPromoter;
// otherwise Release is populated instead (in-store fallback).
type KargoPromotionDTO struct {
	// Name is the Kargo Promotion CR name (deterministically generated).
	Name string `json:"name"`
	// Stage is the Kargo Stage (= target environment) being promoted to.
	Stage string `json:"stage"`
	// Freight is the Kargo Freight name being promoted.
	Freight string `json:"freight"`
	// Phase is the initial observed phase ("Pending", "Running", etc.).
	Phase string `json:"phase,omitempty"`
}

// AppPromoteResponse is the JSON body returned on a successful app promotion.
// When Kargo is configured, KargoPromotion is populated and Release is nil.
// Without Kargo, Release is populated with the in-store release copy result.
type AppPromoteResponse struct {
	Project     string `json:"project"`
	App         string `json:"app"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	Namespace   string `json:"namespace"`
	Message     string `json:"message"`
	// Mechanism describes how the promotion was carried out: "kargo" when a
	// Kargo Promotion CR drove it through the GitOps pipeline, or "in-store" for
	// the direct store release-copy fallback used when no Kargo promoter is
	// wired (local/dev installs). Lets the UI label a non-pipeline promotion so
	// it's never mistaken for a real Kargo-driven rollout.
	Mechanism string `json:"mechanism"`
	// Release is the release bundle copied in the store (no-Kargo fallback).
	Release *AppReleaseRefDTO `json:"release,omitempty"`
	// KargoPromotion is populated when a Kargo Promotion CR was created.
	KargoPromotion *KargoPromotionDTO `json:"kargoPromotion,omitempty"`
	// Warning is set when the promotion succeeded but the CD pipeline could
	// not run it (the release shipped via GitOps directly). Human-friendly,
	// with the raw platform error appended for bug reports.
	Warning string `json:"warning,omitempty"`
}

// KargoPromotionStatusResponse is the JSON body for
// GET /api/v1/projects/{project}/apps/{app}/promotions/{name}.
// It returns the current observed phase of a Kargo Promotion CR, enabling the
// UI to poll for live status updates without subscribing to server-sent events.
type KargoPromotionStatusResponse struct {
	// Available reports whether live Kargo status is being served. False when no
	// kargoStatusReader is wired (e.g. local/dev without Kargo) — the rest of the
	// fields are then zero and the UI should treat CD status as unavailable
	// rather than surfacing an error.
	Available bool `json:"available"`
	// Name is the Kargo Promotion CR name.
	Name string `json:"name"`
	// Stage is the target Kargo Stage (= target environment).
	Stage string `json:"stage"`
	// Freight is the Freight name being promoted.
	Freight string `json:"freight"`
	// Phase is the current observed phase: "Pending", "Running", "Succeeded", "Failed".
	Phase string `json:"phase"`
}

// KargoStageStatusDTO is the per-stage view returned by the pipeline endpoint.
type KargoStageStatusDTO struct {
	// StageName is the full Kargo Stage name, e.g. "color-app-staging".
	StageName string `json:"stageName"`
	// EnvName is the suparship environment name (e.g. "staging").
	EnvName string `json:"envName"`
	// Phase is "Steady", "Promoting", or "NotReady".
	Phase string `json:"phase"`
	// Health is "Healthy", "Unhealthy", or "Unknown".
	Health string `json:"health"`
	// CurrentFreight is the abbreviated freight name currently running.
	CurrentFreight string `json:"currentFreight,omitempty"`
	// AvailableFreightCount is the number of new freights waiting to be
	// promoted into this stage. A non-zero value means a new image/commit
	// is available but has not yet been promoted.
	AvailableFreightCount int `json:"availableFreightCount"`
	// Issue is a human-friendly explanation (with raw detail) of why this
	// stage needs attention — e.g. a failed promotion step. Empty when fine.
	Issue string `json:"issue,omitempty"`
}

// KargoWarehouseDTO is the warehouse (image discovery) view on the pipeline.
type KargoWarehouseDTO struct {
	// Exists reports whether the app's Warehouse has been provisioned.
	Exists bool `json:"exists"`
	// Ready is false while artifact discovery is failing.
	Ready bool `json:"ready"`
	// Issue is a human-friendly explanation (with raw detail) when not ready.
	Issue string `json:"issue,omitempty"`
}

// KargoCDSummaryDTO is the one-line rollup of the app's CD pipeline state the
// UI can badge without interpreting stages itself.
type KargoCDSummaryDTO struct {
	// State is "active" (pipeline flowing), "setting_up" (provisioning /
	// waiting for the first release), or "attention" (something is broken —
	// Message says what, in human terms).
	State string `json:"state"`
	// Message explains setting_up/attention states in plain language.
	Message string `json:"message,omitempty"`
}

// KargoAppPipelineResponse is the JSON body for
// GET /api/v1/projects/{project}/apps/{app}/kargo/stages.
type KargoAppPipelineResponse struct {
	// Available reports whether live Kargo pipeline status is being served. False
	// when no kargoPipelineReader is wired — Stages is then empty and the UI
	// degrades to a plain env switcher rather than rendering an empty pipeline.
	Available bool `json:"available"`
	// Stages is ordered staging → prod (matches the promotion chain).
	Stages []KargoStageStatusDTO `json:"stages"`
	// Warehouse is the image-discovery side of the pipeline (nil when the
	// reader cannot report it).
	Warehouse *KargoWarehouseDTO `json:"warehouse,omitempty"`
	// Summary is the rollup badge state for the app page.
	Summary *KargoCDSummaryDTO `json:"summary,omitempty"`
}

// --- Rollback DTOs ---

// RollbackCandidateImageDTO is one image (repo + tag) a freight carries.
type RollbackCandidateImageDTO struct {
	Repository string `json:"repository,omitempty"`
	Tag        string `json:"tag,omitempty"`
}

// RollbackCandidateDTO is one previously-deployed Kargo freight of an env.
type RollbackCandidateDTO struct {
	// Freight is the Kargo Freight name — what POST .../rollback takes.
	Freight string `json:"freight"`
	// Images are the freight's images (a composed app's shared warehouse can
	// carry one per component repository).
	Images []RollbackCandidateImageDTO `json:"images"`
	// DiscoveredAt is when the Warehouse discovered the build (RFC 3339) —
	// Kargo keeps no per-entry promotion timestamp.
	DiscoveredAt string `json:"discoveredAt,omitempty"`
	// Current marks the freight the env is running now (not a rollback target).
	Current bool `json:"current,omitempty"`
}

// RollbackCandidatesResponse is the JSON body for
// GET .../apps/{app}/environments/{env}/rollback-candidates. Available=false
// (no Kargo integration, direct-delivery app, or an unreadable stage) means
// rollback simply isn't offered — not an error.
type RollbackCandidatesResponse struct {
	Available  bool                   `json:"available"`
	Candidates []RollbackCandidateDTO `json:"candidates"`
}

// --- Deployment history DTOs ---

// AppDeploymentHistoryEntryDTO represents a single ArgoCD sync event in the
// deployment history of one app environment.
type AppDeploymentHistoryEntryDTO struct {
	// ID is the ArgoCD-assigned sequence number; higher = more recent.
	ID int64 `json:"id"`
	// Revision is the Git commit SHA that was synced.
	Revision string `json:"revision,omitempty"`
	// DeployedAt is the RFC 3339 timestamp when the sync completed.
	DeployedAt string `json:"deployedAt,omitempty"`
	// DeployStartedAt is the RFC 3339 timestamp when the sync began (may be empty).
	DeployStartedAt string `json:"deployStartedAt,omitempty"`
	// RepoURL is the source Git repository URL.
	RepoURL string `json:"repoURL,omitempty"`
	// Path is the path within the repository that was synced.
	Path string `json:"path,omitempty"`
	// TargetRevision is the Git ref (branch/tag/commit) tracked by the Application.
	TargetRevision string `json:"targetRevision,omitempty"`
}

// AppDeploymentHistoryResponse is the JSON body for
// GET /api/v1/projects/{project}/apps/{app}/environments/{env}/history.
type AppDeploymentHistoryResponse struct {
	// Available reports whether deployment history is being served. False when no
	// deploymentHistoryReader is wired (e.g. fake/local dev without ArgoCD) — the
	// UI renders "history unavailable" rather than an error.
	Available   bool   `json:"available"`
	Project     string `json:"project"`
	App         string `json:"app"`
	Environment string `json:"environment"`
	// History is in reverse-chronological order (most recent first).
	// Empty slice when no syncs have occurred yet.
	History []AppDeploymentHistoryEntryDTO `json:"history"`
}
