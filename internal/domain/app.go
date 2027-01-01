package domain

import (
	"fmt"
	"sort"
	"time"

	"github.com/suparcloud/suparship/internal/envconfig"
)

// AppEnvironmentType classifies the kind of environment an app is running in.
// Only the three values below are valid in MVP.
type AppEnvironmentType string

const (
	AppEnvStaging AppEnvironmentType = "staging"
	AppEnvProd    AppEnvironmentType = "prod"
	AppEnvPreview AppEnvironmentType = "preview"
)

// PreviewOverrideKey is the reserved AppSpec.EnvironmentDefaults key holding the
// per-app "preview band": values/env/secrets applied to every preview on top of
// its base env. It is not a real environment — no stable env may use this name.
const PreviewOverrideKey = "preview"

// DeliveryMode controls how an app is delivered across its environments.
type DeliveryMode string

const (
	// DeliveryPipeline (the default; "" is treated as this) wires the CI-image
	// promotion pipeline: a Kargo Warehouse watches the image, Stages promote it
	// staging→prod, and only the first env deploys on create.
	DeliveryPipeline DeliveryMode = "pipeline"
	// DeliveryDirect deploys each environment directly from its own Helm values —
	// no Kargo, no promotion. The image is a pinned tag in values. Intended for
	// off-the-shelf / external software (valkey, redis, postgres). Every stable
	// env deploys from create; editing an env's values re-deploys just that env.
	DeliveryDirect DeliveryMode = "direct"
)

// NamespaceScope controls where an app's workloads are deployed.
type NamespaceScope string

const (
	// NamespaceScopeApp gives the app a dedicated namespace per environment
	// (default — safe for preview teardown and RBAC).
	NamespaceScopeApp NamespaceScope = "app"
	// NamespaceScopeProject shares the project's namespace across apps in the
	// same environment. Requires the project to have a NamespacePattern set,
	// or the org ResourceNaming.ProjectNamespace to be configured.
	NamespaceScopeProject NamespaceScope = "project"
)

// ParseAppEnvironmentType converts a raw string into an AppEnvironmentType,
// returning an error if the value is not one of the known MVP values.
func ParseAppEnvironmentType(s string) (AppEnvironmentType, error) {
	switch AppEnvironmentType(s) {
	case AppEnvStaging, AppEnvProd, AppEnvPreview:
		return AppEnvironmentType(s), nil
	default:
		return "", fmt.Errorf("unknown app environment type %q: must be one of staging, prod, preview", s)
	}
}

// Valid reports whether t is a recognised AppEnvironmentType.
func (t AppEnvironmentType) Valid() bool {
	_, err := ParseAppEnvironmentType(string(t))
	return err == nil
}

// ComponentType classifies the runtime role of a component within an app.
// web, worker, and cron cover the primary MVP deployment patterns.
type ComponentType string

const (
	ComponentWeb    ComponentType = "web"
	ComponentWorker ComponentType = "worker"
	ComponentCron   ComponentType = "cron"
	// ComponentJob is a one-shot component that runs to completion (a Kubernetes
	// Job) rather than a long-running Deployment — e.g. a database migration
	// (`alembic upgrade head`). Its command/args come from ComponentSpec; its
	// chart renders the Job as an ArgoCD PreSync hook so it runs before the
	// long-running components roll out.
	ComponentJob ComponentType = "job"
)

// ParseComponentType converts a raw string into a ComponentType,
// returning an error if the value is not one of the known MVP values.
func ParseComponentType(s string) (ComponentType, error) {
	switch ComponentType(s) {
	case ComponentWeb, ComponentWorker, ComponentCron, ComponentJob:
		return ComponentType(s), nil
	default:
		return "", fmt.Errorf("unknown component type %q: must be one of web, worker, cron, job", s)
	}
}

// Valid reports whether t is a recognised ComponentType.
func (t ComponentType) Valid() bool {
	_, err := ParseComponentType(string(t))
	return err == nil
}

// OneShot reports whether t is a run-to-completion / scheduled workload (job or
// cron) rather than a long-running one (web/worker). One-shot components have no
// steady-state running pods, so live status must not read their absence as
// "not deployed".
func (t ComponentType) OneShot() bool {
	return t == ComponentJob || t == ComponentCron
}

// AppTemplateRef identifies the golden-path template an app was created from.
type AppTemplateRef struct {
	// Name is the template identifier (e.g. "web-service").
	Name string `json:"name" yaml:"name"`
	// Version pins the template at a specific release. Empty means latest.
	Version string `json:"version,omitempty" yaml:"version,omitempty"`
}

// AppSecretRef maps a template secret input to a Kubernetes Secret key.
// No plaintext secret values are stored; only references are persisted.
type AppSecretRef struct {
	// Name matches the secret input name declared in the template schema.
	Name string `json:"name" yaml:"name"`
	// SecretRef is the reference in "k8s-secret-name.key" format resolved at runtime.
	SecretRef string `json:"secretRef" yaml:"secretRef"`
}

// ExposeMode declares how a component is reachable from outside the cluster.
// The exact ingress class and TLS issuer come from the org's RoutingProfiles
// keyed by the mode name; the component only declares its tier.
type ExposeMode string

const (
	// ExposeDisabled means no ingress is created for the component.
	ExposeDisabled ExposeMode = "disabled"
	// ExposeInternal routes the component through the org's "internal"
	// routing profile (e.g. internal load balancer, internal CA).
	ExposeInternal ExposeMode = "internal"
	// ExposeExternal routes the component through the org's "external"
	// routing profile (e.g. public ingress, public CA like Let's Encrypt).
	ExposeExternal ExposeMode = "external"
)

// ParseExposeMode converts a raw string into an ExposeMode, returning an
// error for unknown values. Empty string is treated as ExposeDisabled.
func ParseExposeMode(s string) (ExposeMode, error) {
	if s == "" {
		return ExposeDisabled, nil
	}
	switch ExposeMode(s) {
	case ExposeDisabled, ExposeInternal, ExposeExternal:
		return ExposeMode(s), nil
	default:
		return "", fmt.Errorf("unknown expose mode %q: must be one of disabled, internal, external", s)
	}
}

// Valid reports whether m is a recognised ExposeMode. Empty (zero value) is
// treated as ExposeDisabled and is valid.
func (m ExposeMode) Valid() bool {
	_, err := ParseExposeMode(string(m))
	return err == nil
}

// ComponentSpec describes a single runtime unit within an app (e.g. web
// server, background worker, or scheduled job). Components are user-declared:
// a plain single-chart app has none (the chart defines its own workloads); a
// composed app declares one per chart source. Everything workload-shaped
// (image, replicas, resources, scaling, ports) lives in the component's own
// Values overlay, in the shape ITS chart expects.
type ComponentSpec struct {
	PreviewOverrides map[string]PreviewOverride `json:"previewOverrides,omitempty" yaml:"previewOverrides,omitempty"`
	// Name uniquely identifies the component within the app (e.g. "web", "worker").
	Name string `json:"name" yaml:"name"`
	// Type classifies the runtime role. One of web, worker, cron.
	Type ComponentType `json:"type" yaml:"type"`
	// Enabled controls whether this component is active. Disabled components
	// are not deployed to any environment.
	Enabled bool `json:"enabled" yaml:"enabled"`
	// ExposeMode selects which routing profile (disabled/internal/external)
	// the chart should use for this component. The exact ingress class and
	// TLS issuer come from the org's RoutingProfiles map keyed by this name;
	// ExposeDisabled (the zero value) means no ingress is created.
	ExposeMode ExposeMode `json:"exposeMode,omitempty" yaml:"exposeMode,omitempty"`
	// Template, when set, gives this component its OWN chart — the app is then a
	// composition of heterogeneous components, each rendered by its own template
	// as a separate Helm source in one multi-source ArgoCD Application (e.g.
	// api→web-service, worker→worker, migrate→job). nil = inherit the app's
	// AppSpec.Template (the single-chart behaviour). An app is in "composed mode"
	// when at least one component sets this. See AppSpec.IsComposed.
	Template *AppTemplateRef `json:"template,omitempty" yaml:"template,omitempty"`
	// Values is this component's own Helm values overlay, deep-merged onto its
	// chart's values at publish (the value-based, schema-agnostic config, mirroring
	// the app-level RawValues). It is how a composed component sets its image, port,
	// command, resources, etc. — always in the shape ITS chart expects. Only
	// meaningful for composed components (those with a Template); the publisher
	// applies it per component.
	Values map[string]any `json:"values,omitempty" yaml:"values,omitempty"`
	// InheritAppVars controls whether this component blanket-envFroms the two
	// app-wide objects <app>-config + <app>-secrets (getting EVERY app var). nil or
	// true = inherit (today's behaviour); false = the component sees ONLY the vars
	// in EnvVars (plus addon connection secrets and any EnvFrom* extras) — so a db
	// component need not be exposed to every web var.
	InheritAppVars *bool `json:"inheritAppVars,omitempty" yaml:"inheritAppVars,omitempty"`
	// EnvVars is the component's own variable list. Its meaning follows
	// InheritAppVars:
	//   - inheriting (nil/true) + literal entries: extend/override — the
	//     publisher renders <app>-<component>-config as the app/env resolved
	//     vars MERGED with these literals (literal wins) and points the
	//     component's ((platform.configMapName)) at it; the secret token
	//     stays app-wide. Source-mapped entries are rejected in this mode.
	//   - curated (false): the explicit list — each entry a literal or a key
	//     selected (and optionally renamed) from the app's <app>-config /
	//     <app>-secrets, rendered into the component's own curated
	//     <app>-<component>-config / -secrets objects.
	EnvVars []ComponentEnvVar `json:"envVars,omitempty" yaml:"envVars,omitempty"`
	// Images binds this component's container image(s) for Kargo: the repository to
	// watch and the tag-key path (in this component's own values overlay) where the
	// promoted tag is written. Explicit because composed components are often BYO
	// charts with no template-declared images to infer from. Empty = no CD tracking
	// for this component.
	Images []ComponentImage `json:"images,omitempty" yaml:"images,omitempty"`
	// Stateful marks a component (a database/cache — an "addon") whose lifecycle
	// must be decoupled from the app's shared auto-sync. Instead of a source in the
	// composed multi-source Application (which has one Application-level Prune:true
	// policy), it renders as its OWN ArgoCD Application with prune DISABLED. NOTE:
	// this protects against sync-time prune/drift, NOT against Application deletion
	// on component removal — surviving PVCs additionally require the chart to mark
	// them helm.sh/resource-policy: keep. Typically paired with InheritAppVars:false
	// and no Images (so it deploys pinned/direct, not Kargo-promoted).
	Stateful bool `json:"stateful,omitempty" yaml:"stateful,omitempty"`
	// ReleaseValidationDataPolicy is retain (default) or disposable. Disposable
	// validation components must render without persistent storage.
	ReleaseValidationDataPolicy string `json:"releaseValidationDataPolicy,omitempty" yaml:"releaseValidationDataPolicy,omitempty"`
	// PreviewEnabled controls whether this component is included when a preview
	// (ephemeral PR) environment is created for the app. nil = the type default
	// (see EnabledInPreview): web/worker preview by default; stateful (DB/cache)
	// and one-shot job/cron components don't (no throwaway DBs or re-run migrations
	// per PR). Set explicitly to override for this service.
	PreviewEnabled *bool `json:"previewEnabled,omitempty" yaml:"previewEnabled,omitempty"`
	// ReleaseValidationEnabled defaults to true, independently of preview policy.
	ReleaseValidationEnabled *bool `json:"releaseValidationEnabled,omitempty" yaml:"releaseValidationEnabled,omitempty"`
}

// EnabledInPreview reports whether this component is rendered into a preview env.
// An explicit PreviewEnabled wins; otherwise the type default applies — long-
// running services (web/worker) preview by default, one-shot (job/cron) and
// stateful (database/cache) components do not.
func (c ComponentSpec) EnabledInPreview() bool {
	if c.IsPVC() {
		return false
	}
	if c.PreviewEnabled != nil {
		return *c.PreviewEnabled
	}
	return !c.Type.OneShot() && !c.Stateful
}

// ComponentImage marks one of a composed component's container images as managed
// by external CD (Kargo). Like AppImageBinding it is a SELECTION keyed by TagKey:
// the repository is discovered from the component's effective values (chart
// defaults ⊕ its Values overlay) at publish, so the user picks images from a
// checklist rather than hand-typing repositories.
type ComponentImage struct {
	// Name is the discovered image's logical slot (display only; the match key is
	// TagKey). Optional.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// TagKey is the dotted Helm values path — in this component's own values.yaml —
	// where the promoted tag is written (e.g. "image.tag"). This is the selection
	// key matched against the discovered images.
	TagKey string `json:"tagKey" yaml:"tagKey"`
	// Repository is normally derived from discovery. It is retained only as a
	// legacy/BYO fallback: when a stored image's TagKey no longer matches any
	// discovered image, the publisher watches this repository directly. Empty for
	// discovery-selected images. Optional.
	Repository string `json:"repository,omitempty" yaml:"repository,omitempty"`
	// TagPattern optionally overrides Kargo's tag allow-list (allowTags).
	TagPattern string `json:"tagPattern,omitempty" yaml:"tagPattern,omitempty"`
	// SelectionStrategy optionally overrides how Kargo picks the tag to promote
	// ("NewestBuild", "SemVer", "Digest", "Lexical").
	SelectionStrategy string `json:"selectionStrategy,omitempty" yaml:"selectionStrategy,omitempty"`
}

// ComponentEnvVar is one entry in a component's curated environment. Name is the
// env-var name the container sees. Exactly one source must be set:
//   - Value      — a literal value.
//   - FromConfig — a key of the app's <app>-config ConfigMap (selection + rename).
//   - FromSecret — a key of the app's <app>-secrets Secret (selection + rename).
type ComponentEnvVar struct {
	Name       string `json:"name" yaml:"name"`
	Value      string `json:"value,omitempty" yaml:"value,omitempty"`
	FromConfig string `json:"fromConfig,omitempty" yaml:"fromConfig,omitempty"`
	FromSecret string `json:"fromSecret,omitempty" yaml:"fromSecret,omitempty"`
}

// ComponentEnvOverride is ONE environment's override of a component's variable
// settings (EnvironmentOverride.ComponentEnvVars[component]). It layers on top
// of the component's app-wide ComponentSpec.InheritAppVars / EnvVars for that
// env only: InheritAppVars replaces the posture when set; EnvVars are merged
// by name over the app-wide list (this env wins). Resolved at publish via
// AppForEnvComponentEnvVars.
type ComponentEnvOverride struct {
	InheritAppVars *bool             `json:"inheritAppVars,omitempty" yaml:"inheritAppVars,omitempty"`
	EnvVars        []ComponentEnvVar `json:"envVars,omitempty" yaml:"envVars,omitempty"`
}

// IsEmpty reports whether the override carries nothing (so the (env, component)
// pair can be dropped).
func (o ComponentEnvOverride) IsEmpty() bool {
	return o.InheritAppVars == nil && len(o.EnvVars) == 0
}

// MergeComponentEnvVars layers override entries over base by variable name:
// an entry present in both takes the override's definition (source and all),
// base order is kept, and override-only entries are appended in their order.
func MergeComponentEnvVars(base, override []ComponentEnvVar) []ComponentEnvVar {
	if len(override) == 0 {
		return append([]ComponentEnvVar(nil), base...)
	}
	byName := make(map[string]ComponentEnvVar, len(override))
	for _, e := range override {
		byName[e.Name] = e
	}
	out := make([]ComponentEnvVar, 0, len(base)+len(override))
	seen := make(map[string]struct{}, len(base))
	for _, e := range base {
		seen[e.Name] = struct{}{}
		if o, ok := byName[e.Name]; ok {
			out = append(out, o)
			continue
		}
		out = append(out, e)
	}
	for _, e := range override {
		if _, dup := seen[e.Name]; dup {
			continue
		}
		seen[e.Name] = struct{}{}
		out = append(out, e)
	}
	return out
}

// EffectiveComponentEnvVars returns the posture and variable list a component
// renders with in envName: the app-wide settings with that env's
// ComponentEnvOverride (if any) layered on top.
func EffectiveComponentEnvVars(app *App, c ComponentSpec, envName string) (inherit *bool, vars []ComponentEnvVar) {
	inherit, vars = c.InheritAppVars, c.EnvVars
	if app == nil {
		return inherit, vars
	}
	ov, ok := app.Spec.EnvironmentDefaults[envName].ComponentEnvVars[c.Name]
	if !ok || ov.IsEmpty() {
		return inherit, vars
	}
	if ov.InheritAppVars != nil {
		v := *ov.InheritAppVars
		inherit = &v
	}
	vars = MergeComponentEnvVars(vars, ov.EnvVars)
	return inherit, vars
}

// applyComponentEnvOverride layers ov onto c in place: posture replaced when
// set, entries merged by name (ov wins).
func applyComponentEnvOverride(c *ComponentSpec, ov ComponentEnvOverride) {
	if ov.IsEmpty() {
		return
	}
	if ov.InheritAppVars != nil {
		v := *ov.InheritAppVars
		c.InheritAppVars = &v
	}
	c.EnvVars = MergeComponentEnvVars(c.EnvVars, ov.EnvVars)
}

// AppForPreviewComponentEnvVars returns the app as a PREVIEW of baseEnv renders
// it: every component carries its base-env effective variable settings
// (app-wide ⊕ EnvironmentDefaults[baseEnv]), the all-previews band,
// followed by the service defaults for this base and the lease overrides. Returns app
// itself when nothing overrides.
func AppForPreviewComponentEnvVars(app *App, baseEnv string) *App {
	if app == nil {
		return nil
	}
	base := AppForEnvComponentEnvVars(app, baseEnv)
	band := app.Spec.EnvironmentDefaults[PreviewOverrideKey].ComponentEnvVars
	scoped := false
	for _, c := range base.Spec.Components {
		for _, o := range app.PreviewLayers(c, baseEnv) {
			if len(o.Vars) > 0 {
				scoped = true
			}
		}
	}
	if len(band) == 0 && !scoped {
		return base
	}
	out := *base
	out.Spec.Components = make([]ComponentSpec, len(base.Spec.Components))
	copy(out.Spec.Components, base.Spec.Components)
	for i := range out.Spec.Components {
		c := &out.Spec.Components[i]
		if ov, ok := band[c.Name]; ok {
			applyComponentEnvOverride(c, ov)
		}
		for _, o := range app.PreviewLayers(*c, baseEnv) {
			entries := make([]ComponentEnvVar, 0, len(o.Vars))
			for k, v := range o.Vars {
				entries = append(entries, ComponentEnvVar{Name: k, Value: v})
			}
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
			if len(entries) > 0 {
				c.EnvVars = MergeComponentEnvVars(c.EnvVars, entries)
			}
		}
	}
	return &out
}

// AppForEnvComponentEnvVars returns the app as it renders for envName with
// every component carrying its EFFECTIVE variable settings (app-wide ⊕ this
// env's override). Returns app itself when the env overrides nothing, so the
// publisher can keep reading ComponentSpec.InheritAppVars/EnvVars unchanged —
// the same shape as AppForEnvTemplateVersions.
func AppForEnvComponentEnvVars(app *App, envName string) *App {
	if app == nil {
		return nil
	}
	overrides := app.Spec.EnvironmentDefaults[envName].ComponentEnvVars
	if len(overrides) == 0 {
		return app
	}
	out := *app
	out.Spec.Components = make([]ComponentSpec, len(app.Spec.Components))
	copy(out.Spec.Components, app.Spec.Components)
	for i := range out.Spec.Components {
		c := &out.Spec.Components[i]
		if _, ok := overrides[c.Name]; !ok {
			continue
		}
		c.InheritAppVars, c.EnvVars = EffectiveComponentEnvVars(app, *c, envName)
	}
	return &out
}

// CuratesSecrets reports whether any component opts out of the app-wide vars and
// selects a SUBSET of app secret keys (a FromSecret entry) into its own
// <app>-<component>-secrets — app-wide OR in any environment's override. The
// publish adapter uses this to decide whether to pay for listing secret KEY
// NAMES per scope (needed only for the data[] projection) — the app-wide
// secret uses whole-item dataFrom and needs no names.
func (s AppSpec) CuratesSecrets() bool {
	curates := func(inherit *bool, vars []ComponentEnvVar) bool {
		if inherit == nil || *inherit {
			return false
		}
		for _, e := range vars {
			if e.FromSecret != "" {
				return true
			}
		}
		return false
	}
	for _, c := range s.Components {
		if curates(c.InheritAppVars, c.EnvVars) {
			return true
		}
	}
	app := &App{Spec: s}
	for envName, ov := range s.EnvironmentDefaults {
		if len(ov.ComponentEnvVars) == 0 && envName != PreviewOverrideKey {
			continue
		}
		for _, c := range app.Spec.Components {
			if curates(EffectiveComponentEnvVars(app, c, envName)) {
				return true
			}
		}
		// A preview of this env layers the preview band on the env's effective
		// settings; the composite may curate a secret neither layer does alone.
		if envName != PreviewOverrideKey {
			for _, c := range AppForPreviewComponentEnvVars(app, envName).Spec.Components {
				if curates(c.InheritAppVars, c.EnvVars) {
					return true
				}
			}
		}
	}
	return false
}

// AppMetadata carries optional labelling and annotation data attached to an
// app spec. Both maps are optional; nil and empty are treated equivalently.
type AppMetadata struct {
	// Labels are arbitrary key/value pairs used for filtering and grouping.
	Labels map[string]string `json:"labels,omitempty" yaml:"labels,omitempty"`
	// Annotations are arbitrary key/value pairs used for tooling and auditing.
	Annotations map[string]string `json:"annotations,omitempty" yaml:"annotations,omitempty"`
}

// EnvironmentOverride holds per-environment tuning applied on top of the
// app-level defaults. Only non-zero fields override the app-level value.
type EnvironmentOverride struct {
	// Values overrides specific template input values for this environment.
	Values map[string]any `json:"values,omitempty" yaml:"values,omitempty"`
	// EnvConfig holds env vars and secret refs specific to this app+environment
	// combination (App Environment level of the hierarchy — wins all other levels).
	EnvConfig envconfig.EnvConfig `json:"envConfig,omitempty" yaml:"envConfig,omitempty"`
	// PreviewEnvConfig holds env vars for PREVIEWS WHOSE BASE ENV IS THIS
	// environment, overlaid on the base env's merged vars at preview publish —
	// so previews of staging and previews of production can differ. Layered
	// ABOVE the legacy all-previews band (EnvironmentDefaults["preview"].
	// EnvConfig), which keeps applying beneath for back-compat.
	PreviewEnvConfig envconfig.EnvConfig `json:"previewEnvConfig,omitempty" yaml:"previewEnvConfig,omitempty"`
	// RawValues is a freeform Helm values overlay for this environment, deep-merged
	// on top of the app-level RawValues and the generated chart values at publish
	// time (env wins). String leaves may reference ((platform.*))/((vars.*)) tokens,
	// resolved per (env, cluster). No secrets.
	RawValues map[string]any `json:"rawValues,omitempty" yaml:"rawValues,omitempty"`
	// ComponentValues holds per-component freeform Helm values overlays for this
	// environment, keyed by component name — deep-merged on top of each composed
	// component's base ComponentSpec.Values for this env only (env wins). String
	// leaves may reference ((platform.*))/((vars.*)) tokens. No secrets. Only
	// meaningful for composed apps (each component is its own chart source).
	ComponentValues map[string]map[string]any `json:"componentValues,omitempty" yaml:"componentValues,omitempty"`
	// ComponentEnvVars overrides composed components' variable settings for THIS
	// environment only, keyed by component name — layered over each
	// component's app-wide InheritAppVars/EnvVars (posture replaced when set,
	// entries merged by name, this env wins). Resolved via
	// AppForEnvComponentEnvVars at publish. Previews do not project component
	// variables (they use the app-wide preview objects).
	ComponentEnvVars map[string]ComponentEnvOverride `json:"componentEnvVars,omitempty" yaml:"componentEnvVars,omitempty"`
	// TemplateVersions pins template versions for THIS environment only, keyed
	// by component name (the reserved key "" pins the app-level template of a
	// component-less BYO app). An env-scoped upgrade writes here so e.g. staging
	// runs a new chart version while production stays on the app-wide pin; once
	// every stable env converges on one version the upgrade handler folds it
	// into the app-wide pin and clears these. Resolved via
	// AppForEnvTemplateVersions at publish; previews follow their base env.
	TemplateVersions map[string]string `json:"templateVersions,omitempty" yaml:"templateVersions,omitempty"`
	// ClusterOverrides holds per-cluster value overrides keyed by cluster name,
	// applied on top of this env override for apps in a fan-out environment
	// (deployMode "all"). Each cluster's published values.yaml is the env values
	// deep-merged with its ClusterOverrides entry. Only meaningful in "all" mode.
	ClusterOverrides map[string]ClusterValueOverride `json:"clusterOverrides,omitempty" yaml:"clusterOverrides,omitempty"`
	// TargetClusters selects which of the environment's clusters this app deploys
	// to, overriding the env-level DeployMode default. nil/empty = inherit the env
	// default (active cluster, or all when the env is DeployMode="all"). The
	// sentinel []string{"*"} = all of the env's ClusterRefs (tracks the env).
	// Otherwise an explicit subset of the env's ClusterRefs (one or many).
	// Resolved via ResolveAppClusterTargets.
	TargetClusters []string `json:"targetClusters,omitempty" yaml:"targetClusters,omitempty"`
	// After a one-off rollout, restore the saved selection at the next promotion.
	// A non-nil empty slice means inherit the environment default.
	NextTargets *[]string `json:"nextTargets,omitempty" yaml:"nextTargets,omitempty"`
	// Deploy opts this environment in or out for the app. nil = default: for a
	// direct app the base env (lowest Order) deploys and higher envs are opt-in;
	// for a pipeline app every env is in the promotion chain.
	//
	// Setting it false decommissions the env for this app: the publisher stops
	// deploying it AND (for pipeline apps) drops it from the Kargo chain —
	// publishKargoCRs skips it, re-linking the neighbours below so the previous
	// env becomes terminal. Toggling the flag alone does not remove a running
	// workload; the explicit undeploy action (handleUndeployAppEnv) sets it false
	// AND removes the env's GitOps files (incl. its Kargo stage). See
	// AppSpec.DeploysToEnv.
	Deploy *bool `json:"deploy,omitempty" yaml:"deploy,omitempty"`
	// PinnedImageTag pins this environment to a specific image tag (e.g. a PR
	// preview's tag "pr-712-aae62d96") promoted without merging. While set, the
	// publisher writes this tag into the env's values.yaml on every republish and
	// Kargo auto-promotion to this stage is paused — so newer Warehouse freight
	// does NOT override it. Cleared by unpinning, which resumes normal CD.
	PinnedImageTag string `json:"pinnedImageTag,omitempty" yaml:"pinnedImageTag,omitempty"`
	// PinnedFrom records the preview (or source) the pinned tag came from. It is
	// the user-facing "is this env pinned?" flag (a transient restore write sets
	// PinnedImageTag but leaves this empty). Empty when not pinned.
	PinnedFrom string `json:"pinnedFrom,omitempty" yaml:"pinnedFrom,omitempty"`
	// PrePinImageTag captures the env's deployed image tag at the moment it was
	// pinned, so unpinning can restore it instead of leaving the pinned image in
	// place (the publisher would otherwise preserve the committed pinned tag).
	PrePinImageTag string `json:"prePinImageTag,omitempty" yaml:"prePinImageTag,omitempty"`
	// Suspend, when non-nil and true, suspends this environment's workload: the
	// publisher writes the template's suspend values key (or the "suspend"
	// convention default) as true so the chart scales it down, while the env
	// stays published (no data loss, unlike undeploy). nil/false = running.
	// Works for pipeline and direct apps; toggled by the suspend/resume ops.
	Suspend *bool `json:"suspend,omitempty" yaml:"suspend,omitempty"`
}

// ClusterValueOverride holds a per-(env, cluster) Helm values overlay, applied
// on top of the environment's overlay when publishing that cluster (fan-out
// deployMode "all"). String leaves may use ((platform.*))/((vars.*)) tokens.
type ClusterValueOverride struct {
	// Composed charts have independent values schemas. Scope each overlay to its component.
	ComponentValues map[string]map[string]any `json:"componentValues,omitempty" yaml:"componentValues,omitempty"`
	Values          map[string]any            `json:"values,omitempty" yaml:"values,omitempty"`
}

// AllClustersSentinel is the EnvironmentOverride.TargetClusters value meaning
// "all of the environment's clusters" — resolved dynamically against the env's
// current ClusterRefs so adding a cluster to the env extends a "*" app to it.
const AllClustersSentinel = "*"

// ResolveAppClusterTargets resolves the cluster names an app deploys to in one
// environment. Inputs:
//   - sel:        the app's EnvironmentOverride.TargetClusters (per-env override)
//   - envDefault: the env's DeployMode targets (OrgEnvironment.ResolveDeployTargets)
//   - envRefs:    the env's full ClusterRefs (every allowed cluster)
//
// Precedence:
//   - no selection (nil/empty) → envDefault (inherit the env's DeployMode)
//   - ["*"]                    → envRefs (all of the env's clusters)
//   - explicit list           → sel ∩ envRefs, order preserved, dups/unknowns
//     dropped (a stale ref can never generate a phantom Application)
//
// The result preserves envRefs/envDefault ordering and is deduplicated.
func ResolveAppClusterTargets(sel, envDefault, envRefs []string) []string {
	if len(sel) == 0 {
		return dedupe(envDefault)
	}
	for _, s := range sel {
		if s == AllClustersSentinel {
			return dedupe(envRefs)
		}
	}
	allowed := make(map[string]bool, len(envRefs))
	for _, r := range envRefs {
		allowed[r] = true
	}
	seen := make(map[string]bool, len(sel))
	out := make([]string, 0, len(sel))
	for _, s := range sel {
		if allowed[s] && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// AppSpec is the desired configuration for an app. It is deterministic and
// serializable: the same inputs always produce byte-identical output.
//
// Secret values MUST NOT appear here; use SecretRefs or EnvConfig.SecretRefs instead.
type AppSpec struct {
	PreviewStorage map[string][]PreviewMount `json:"previewStorage,omitempty" yaml:"previewStorage,omitempty"`
	// ServiceLayout is persisted on new projects so a failed initial Git
	// publish can retry without falling back to legacy values paths.
	ServiceLayout bool `json:"serviceLayout,omitempty" yaml:"serviceLayout,omitempty"`
	// ServiceApplications gives new workspace services separate Argo CD identities.
	ServiceApplications bool `json:"serviceApplications,omitempty" yaml:"serviceApplications,omitempty"`

	// Empty integration destinations inherit organization defaults.
	// DeploymentAlertDelayMinutes overrides the organization delay; zero inherits.
	DeploymentAlertDelayMinutes int    `json:"deploymentAlertDelayMinutes,omitempty" yaml:"deploymentAlertDelayMinutes,omitempty"`
	SlackChannel                string `json:"slackChannel,omitempty" yaml:"slackChannel,omitempty"`
	GitHubRepository            string `json:"githubRepository,omitempty" yaml:"githubRepository,omitempty"`
	// renderComposed preserves the source app rendering mode in filtered copies.
	// It is never persisted or exposed by the API.
	renderComposed bool
	Composed       bool `json:"composed,omitempty" yaml:"composed,omitempty"`

	// DisplayName is a human-friendly label shown in the UI.
	DisplayName string `json:"displayName,omitempty" yaml:"displayName,omitempty"`
	// Description provides optional context about the app's purpose.
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	// Template is the golden-path template this app was created from.
	Template AppTemplateRef `json:"template" yaml:"template"`
	// Values holds curated template input values (no secrets).
	// Keys correspond to Input.name fields in the template schema.
	Values map[string]any `json:"values,omitempty" yaml:"values,omitempty"`
	// SecretRefs maps secret input names to Kubernetes Secret references.
	// Values are resolved at runtime by the target cluster.
	SecretRefs []AppSecretRef `json:"secretRefs,omitempty" yaml:"secretRefs,omitempty"`
	// Components describes the runtime units that make up this app.
	// When empty, the component topology is derived from the template defaults.
	// Components are internal units: the default UI shows app-level health only;
	// individual components are surfaced in advanced views. Hidden from top-level
	// navigation. See docs/app-model.md — "Component — internal runtime unit".
	Components []ComponentSpec `json:"components,omitempty" yaml:"components,omitempty"`
	// EnvironmentDefaults holds per-environment overrides keyed by environment
	// name (e.g. "staging", "prod"). Only set fields override app-level values.
	// The reserved key PreviewOverrideKey ("preview") holds the per-app preview
	// band applied to every preview on top of its base env.
	EnvironmentDefaults map[string]EnvironmentOverride `json:"environmentDefaults,omitempty" yaml:"environmentDefaults,omitempty"`
	// PreviewsEnabled retains the legacy project opt-out. Use CanPreview
	// for effective eligibility, including standalone services.
	PreviewsEnabled bool `json:"previewsEnabled" yaml:"previewsEnabled"`
	// Metadata carries optional labels and annotations for the app spec.
	Metadata *AppMetadata `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// EnvConfig holds cross-cutting env vars and secret refs that apply to all
	// environments of this app (App level of the hierarchy).
	// These are loaded via envFrom and are overridden by App Environment level.
	// Component-specific vars should use ComponentSpec.Config instead, which
	// renders as direct env: entries and wins over all envFrom layers.
	EnvConfig envconfig.EnvConfig `json:"envConfig,omitempty" yaml:"envConfig,omitempty"`
	// RawValues is a freeform Helm values overlay (escape hatch) deep-merged on
	// top of the generated chart values at publish time, below any per-env
	// RawValues. String leaves may reference ((platform.*))/((vars.*)) tokens, resolved
	// per (env, cluster). No secrets — use SecretRefs/EnvConfig.SecretRefs.
	RawValues map[string]any `json:"rawValues,omitempty" yaml:"rawValues,omitempty"`
	// NamespaceScope controls whether this app deploys into a dedicated app
	// namespace ("app", default) or the shared project namespace ("project").
	// Empty is treated as "app".
	NamespaceScope NamespaceScope `json:"namespaceScope,omitempty" yaml:"namespaceScope,omitempty"`
	// NamespacePattern overrides the org/project defaults for app namespace
	// naming. Only applies when NamespaceScope is "app".
	// Tokens: {org}, {project}, {app}, {env}.
	// Empty: inherits from project, org environment, or org-level defaults.
	NamespacePattern string `json:"namespacePattern,omitempty" yaml:"namespacePattern,omitempty"`
	// Stack is the name of the stack this app belongs to within its project
	// (empty = the app sits directly in the project, not in any stack). A stack
	// is a logical grouping of tightly-coupled apps that share an override layer
	// (org → project → stack → app), optionally a namespace, and batch lifecycle
	// actions. Membership is just this label — the app keeps its own identity,
	// ArgoCD Application, and Kargo pipeline.
	Stack string `json:"stack,omitempty" yaml:"stack,omitempty"`
	// CD holds continuous-delivery settings for this app.
	CD CDConfig `json:"cd,omitempty" yaml:"cd,omitempty"`
	// Images is the set of chart images this app has selected for external CD
	// (Kargo) management. Images are DISCOVERED from the app's effective Helm
	// values (every image block with a repository); the user picks which ones CD
	// should watch/promote, so unrelated images (sidecars, init, proxy) are simply
	// left out. Each entry identifies a discovered image by its tag key; the
	// repository is read from the Helm values at publish (not stored here, so it
	// never drifts). Empty = no image is CD-managed (no Kargo Warehouse).
	Images []AppImageBinding `json:"images,omitempty" yaml:"images,omitempty"`
	// DeliveryMode controls how the app is delivered across environments:
	// "pipeline" (default) uses Kargo + staging→prod promotion; "direct" deploys
	// each env straight from its values with no Kargo or promotion (off-the-shelf
	// software with a pinned image tag). Empty is treated as pipeline.
	DeliveryMode DeliveryMode `json:"deliveryMode,omitempty" yaml:"deliveryMode,omitempty"`
}

// IsDirect reports whether the app deploys each environment directly from its
// values (no Kargo, no promotion). Empty DeliveryMode means pipeline.
func (s AppSpec) IsDirect() bool { return s.DeliveryMode == DeliveryDirect }

// IsComposed reports whether the app renders as a multi-source composition —
// true when it has MORE THAN ONE component. In the unified model every component
// carries its own Template (one template = one component), so the render choice
// is by count: a 1-component app renders from its single chart via the
// single-source path (AppSpec.Template, the primary mirror = Components[0].Template);
// a ≥2-component app renders one multi-source ArgoCD Application with a chart
// source per component. Two components using the same template (api + frontend
// both web-service) are still two sources.
func (s AppSpec) IsComposed() bool {
	return s.renderComposed || s.Composed || len(s.Components) > 1
}

// BackfillComponentTemplates stamps any component whose Template is nil (a legacy
// single-template app saved before the unified model) with the app's primary
// AppSpec.Template, so every component carries a Template uniformly. No-op when a
// component already has its own Template or when AppSpec.Template is empty.
// Idempotent — called on load (app stores) and safe to call repeatedly.
// AppForEnvTemplateVersions returns the app as it should render for envName:
// when the env pins template versions (EnvironmentOverride.TemplateVersions,
// written by an env-scoped upgrade), a COPY is returned with those versions
// applied to the matching components' Template.Version and — via
// SyncPrimaryTemplate — the AppSpec.Template mirror the single-source render
// path reads. The reserved "" key pins the app-level template of a
// component-less BYO app. With no overrides the app itself is returned, so the
// hot path allocates nothing. Callers must treat the result as read-only shared
// state either way.
func AppForEnvTemplateVersions(app *App, envName string) *App {
	if app == nil {
		return nil
	}
	pins := app.Spec.EnvironmentDefaults[envName].TemplateVersions
	if len(pins) == 0 {
		return app
	}
	out := *app
	out.Spec.Components = make([]ComponentSpec, len(app.Spec.Components))
	copy(out.Spec.Components, app.Spec.Components)
	for i := range out.Spec.Components {
		v, ok := pins[out.Spec.Components[i].Name]
		if !ok || v == "" || out.Spec.Components[i].Template == nil {
			continue
		}
		t := *out.Spec.Components[i].Template
		t.Version = v
		out.Spec.Components[i].Template = &t
	}
	if v := pins[""]; v != "" && len(out.Spec.Components) == 0 {
		out.Spec.Template.Version = v
	}
	out.Spec.SyncPrimaryTemplate()
	return &out
}

func (s *AppSpec) BackfillComponentTemplates() {
	if s.Template.Name == "" {
		return
	}
	for i := range s.Components {
		if s.Components[i].Template == nil {
			t := s.Template
			s.Components[i].Template = &t
		}
	}
}

// SyncPrimaryTemplate mirrors AppSpec.Template from the app's PRIMARY component,
// the counterpart to BackfillComponentTemplates: components are where a template
// pin is authored (one template = one component), and AppSpec.Template is the
// mirror the single-source render path reads (publisher writeAppTree). Every path
// that rewrites Components must call this so the two never drift.
//
// The primary is the component whose Template.Name already matches
// AppSpec.Template.Name, else Components[0]. Matching by name first keeps a
// composed app's mirror pinned to the same template when components are added,
// removed, or reordered — Components[0] alone would make the mirror hop to a
// different chart on an unrelated edit. No-op when the app has no components
// (a BYO/passthrough app, where AppSpec.Template is the only pin there is).
func (s *AppSpec) SyncPrimaryTemplate() {
	if len(s.Components) == 0 {
		return
	}
	primary := -1
	for i := range s.Components {
		if s.Components[i].Template == nil {
			continue
		}
		if primary < 0 {
			primary = i
		}
		if s.Components[i].Template.Name == s.Template.Name {
			primary = i
			break
		}
	}
	if primary < 0 {
		return // no component carries a template — nothing to mirror
	}
	s.Template = *s.Components[primary].Template
}

// EffectiveComponents returns the app's components for display and per-component
// editing. In the unified model every app is a list of components; a legacy
// single-source app that has no stored components yields ONE synthesized primary
// component from AppSpec.Template, so the component-based UI always has a row to
// render (its overlay is the app-level rawValues, edited app-level). Apps that
// already carry components — composed or modern single-source — return them as-is.
func (a *App) EffectiveComponents() []ComponentSpec {
	if len(a.Spec.Components) > 0 {
		return a.Spec.Components
	}
	if a.Spec.Template.Name == "" {
		return nil
	}
	t := a.Spec.Template
	return []ComponentSpec{{
		Name:     a.Name,
		Type:     ComponentWeb,
		Enabled:  true,
		Template: &t,
	}}
}

// ComposedComponents returns the app's components in deterministic (name-sorted)
// order for composed rendering. Only meaningful when IsComposed is true.
func (s AppSpec) ComposedComponents() []ComponentSpec {
	out := append([]ComponentSpec(nil), s.Components...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// CanPreview honors the legacy project opt-out, then derives availability
// from service eligibility. Chart-only projects have one implicit service.
func (s AppSpec) CanPreview() bool {
	if !s.PreviewsEnabled {
		return false
	}
	for _, c := range s.Components {
		if c.EnabledInPreview() {
			return true
		}
	}
	return len(s.Components) == 0 && !s.IsComposed()
}

// PreviewComponents returns the ordered chart sources rendered for a composed preview.
func (s AppSpec) PreviewComponents() []ComponentSpec {
	var included []ComponentSpec
	for _, c := range s.ComposedComponents() {
		if c.Template != nil && c.EnabledInPreview() {
			included = append(included, c)
		}
	}
	return included
}

// ComponentRouteName is the instance name used for a composed service's host.
func (a *App) ComponentRouteName(c ComponentSpec) string { return a.Name + "-" + c.Name }

// StatefulComponents returns the composed components marked Stateful (name-sorted).
// Each renders as its own prune-disabled ArgoCD Application rather than a source in
// the shared multi-source Application.
func (s AppSpec) StatefulComponents() []ComponentSpec {
	var out []ComponentSpec
	for _, c := range s.ComposedComponents() {
		if c.Stateful && c.Template != nil {
			out = append(out, c)
		}
	}
	return out
}

// DeploysToEnv reports whether a direct-delivery app should deploy (publish) to
// the named environment. An explicit per-env Deploy override wins; otherwise the
// default is "deploy the base env, not the higher ones" — isBase is true for the
// base env (lowest Order). Callers determine which env is base.
func (s AppSpec) DeploysToEnv(envName string, isBase bool) bool {
	if ov, ok := s.EnvironmentDefaults[envName]; ok && ov.Deploy != nil {
		return *ov.Deploy
	}
	return isBase
}

// AppImageBinding marks one discovered chart image as managed by external CD
// (Kargo). It carries no repository: the repository is read from the effective
// Helm values at publish, keyed by TagKey, so changing the image in values is
// followed automatically with no stale snapshot.
type AppImageBinding struct {
	// Name is the discovered image's logical name (component name, "image", or a
	// service key) — for display and as a secondary match alongside TagKey.
	Name string `json:"name" yaml:"name"`
	// TagKey is the dotted Helm values path of this image's tag (e.g.
	// "components.web.image.tag"). It is the stable identity of the selected
	// image and where Kargo writes the promoted tag.
	TagKey string `json:"tagKey" yaml:"tagKey"`
	// TagPattern optionally overrides Kargo's tag allow-list (allowTags).
	TagPattern string `json:"tagPattern,omitempty" yaml:"tagPattern,omitempty"`
	// SelectionStrategy optionally overrides how Kargo picks the tag to promote
	// ("NewestBuild", "SemVer", "Digest", "Lexical").
	SelectionStrategy string `json:"selectionStrategy,omitempty" yaml:"selectionStrategy,omitempty"`
}

// CDConfig configures who owns the deployed image tag in the published
// values.yaml. When Managed is true, an external CD controller (Kargo) drives
// the image tag: it commits the discovered/promoted tag into values.yaml and
// the publisher PRESERVES that committed tag on every subsequent republish,
// instead of re-rendering the create-time seed from the app's stored overrides.
// Without this, any republish (a values save, rename, config change, or a
// promote of another env) would overwrite the live tag and roll the deployment
// back to the seed. Preservation applies only to stable (non-preview)
// environments — preview envs always deploy the tag from their own pipeline.
//
// Which values tag-keys Kargo manages is declared by the template's image slots
// (tpl.TemplateSpec.Images); which repository each slot watches is bound per-app
// via AppSpec.Images. Not
// configured here, so a chart with one or many services is handled uniformly.
type CDConfig struct {
	ReleaseValidationManaged bool `json:"releaseValidationManaged,omitempty" yaml:"releaseValidationManaged,omitempty"`
	// ReleaseValidationEnvironment opts into an independent validation root.
	ReleaseValidationEnvironment string `json:"releaseValidationEnvironment,omitempty" yaml:"releaseValidationEnvironment,omitempty"`
	// Empty or persistent retains workloads; ephemeral removes them between runs.
	ReleaseValidationMode string `json:"releaseValidationMode,omitempty" yaml:"releaseValidationMode,omitempty"`
	// Verification maps environment names to AnalysisTemplates in the Kargo project namespace.
	Verification map[string][]string `json:"verification,omitempty" yaml:"verification,omitempty"`

	// Managed enables external-CD tag ownership (see CDConfig docs). Default
	// false preserves the legacy behaviour where the platform writes the tag.
	Managed bool `json:"managed,omitempty" yaml:"managed,omitempty"`
	// AutoPromote enables Suparship downstream scheduling after source verification.
	// First deployments are prepared inactive before promotion.
	AutoPromote bool `json:"autoPromote,omitempty" yaml:"autoPromote,omitempty"`
	// ImagesConfigured records that the user has explicitly reviewed and saved the
	// CD image selection (the Images panel). Once true, an EMPTY image selection —
	// AppSpec.Images for a single-source app, or a component's ComponentSpec.Images —
	// means "watch nothing": disabling CD for a template-declared image PERSISTS
	// instead of reverting to the auto-bound template default. While false (never
	// configured), an empty selection auto-binds the template-declared images so the
	// Warehouse is healthy with zero config. Set by the API whenever an image
	// selection is submitted; preserved across CD-only edits.
	ImagesConfigured bool `json:"imagesConfigured,omitempty" yaml:"imagesConfigured,omitempty"`
}

// App is a deployable unit owned by a project. It combines identity metadata
// with an AppSpec that describes what should be deployed.
//
// Runtime state for each environment is tracked separately in AppEnvironment.
type App struct {
	// Render-only lease, populated on a preview copy.
	RenderingPreview *PreviewLease `json:"-" yaml:"-"`
	TargetProject    string        `json:"-" yaml:"-"` // Public project identity from migration metadata. ProjectName remains the storage owner.
	LegacyService    bool          `json:"-" yaml:"-"`
	// StoreVersion protects concurrent desired-state writes; never persisted in Git.
	StoreVersion   string            `json:"-" yaml:"-"`
	AppliedReviews map[string]string `json:"appliedReviews,omitempty" yaml:"-"`
	// ReviewReceipts are append-only completion records, saved atomically with
	// desired state so a historical merge cannot be reapplied after restart.
	ReviewReceipts map[string]bool `json:"reviewReceipts,omitempty" yaml:"-"`
	// Name is the unique identifier for this app within its project.
	Name string `json:"name" yaml:"name"`
	// ProjectName is the owning project.
	ProjectName string `json:"projectName" yaml:"projectName"`
	// Spec holds the desired configuration for this app.
	Spec AppSpec `json:"spec" yaml:"spec"`
}

// AppReleaseRef is a lightweight, serializable pointer to a deployed release.
// It captures enough information to identify what version is running without
// storing the full deployment manifest.
type AppReleaseRef struct {
	// Image is the fully-qualified container image reference including tag or digest.
	Image string `json:"image,omitempty" yaml:"image,omitempty"`
	// Tag is the image tag or semantic version string (e.g. "v1.2.3", "pr-42-abc1234").
	Tag string `json:"tag,omitempty" yaml:"tag,omitempty"`
	// Commit is the Git commit SHA that produced this release, if known.
	Commit string `json:"commit,omitempty" yaml:"commit,omitempty"`
}

// AppRuntimeStatus is a summary of the live runtime state for one app
// environment instance. It is derived from cluster observations and MUST NOT
// be stored as desired config.
type AppRuntimeStatus struct {
	// Clusters contains independent workload observations before aggregation.
	Clusters []ClusterRuntimeStatus `json:"clusters,omitempty"`
	// Phase is a coarse health indicator. One of the domain Status* constants.
	Phase string `json:"phase"`
	// Replicas is the total number of desired pod replicas.
	Replicas int32 `json:"replicas"`
	// Available is the number of ready replicas.
	Available int32 `json:"available"`
	// LastDeployed is the RFC 3339 timestamp of the most recent successful sync.
	LastDeployed string `json:"lastDeployed,omitempty"`
	// Diagnostics are human-readable problem reports gathered from the
	// delivery pipeline (ArgoCD Application conditions/health, ExternalSecret
	// status). Empty when everything is healthy. Surfaced so an operator can
	// understand a stuck/"not deployed" env without leaving suparship.
	Diagnostics []Diagnostic `json:"diagnostics,omitempty"`
	// Components is the per-component live health of a composed app (each
	// component's own workloads, keyed by component name). Empty for single-
	// component apps, where the env-level fields above already describe the sole
	// workload. Lets the UI show which component of a composed app is degraded.
	Components []ComponentRuntimeStatus `json:"components,omitempty"`
}

// ClusterRuntimeStatus describes a single target. Unknown means no observation.
type ClusterRuntimeStatus struct {
	ClusterRef   string                   `json:"clusterRef"`
	Phase        string                   `json:"phase"`
	Replicas     int32                    `json:"replicas"`
	Available    int32                    `json:"available"`
	LastDeployed string                   `json:"lastDeployed,omitempty"`
	Image        string                   `json:"image,omitempty"`
	Tag          string                   `json:"tag,omitempty"`
	Components   []ComponentRuntimeStatus `json:"components,omitempty"`
}

// ComponentRuntimeStatus is one composed component's live health — the same
// coarse phase + replica counts as the env-level status, but scoped to that one
// component's workloads (selected by its app.kubernetes.io/instance label).
type ComponentRuntimeStatus struct {
	// Component is the suparship component name (ComponentSpec.Name).
	Component string `json:"component"`
	// Phase is a coarse health indicator. One of the domain Status* constants.
	Phase string `json:"phase"`
	// Replicas is the total number of desired pod replicas for this component.
	Replicas int32 `json:"replicas"`
	// Available is the number of ready replicas for this component.
	Available int32 `json:"available"`
	// Image is the container image the component's workload is running, and
	// Tag its tag part. Composed apps are meant to run one tag across every
	// component, but Kargo selects per subscription, so a freight can be split;
	// exposing the tag per component lets the UI show that instead of hiding
	// it behind the first component's tag.
	Image string `json:"image,omitempty"`
	Tag   string `json:"tag,omitempty"`
}

// WorkloadInstance identifies one component's running workloads for live-status
// and log queries: the component name plus the app.kubernetes.io/instance label
// its pods carry (the Helm release name suparship uses for that component).
type WorkloadInstance struct {
	// Component is the suparship component name (ComponentSpec.Name).
	Component string
	// Instance is the app.kubernetes.io/instance label value (the Helm release
	// name) selecting this component's pods.
	Instance string
	// OneShot marks a job/cron component that has no long-running workload — after
	// a Job runs to completion (or between CronJob fires) there are no pods, so a
	// running-replica query yields zero. Such a component must NOT be read as
	// "not deployed" nor drag a composed app's aggregate health down.
	OneShot bool
	// CDBound marks a component with at least one Kargo image binding — its tag
	// is promoted, so it takes part in "do all components run the same
	// release" checks. A stateful component on a stock image does not.
	CDBound bool
}

// WorkloadInstances returns each enabled component's workload identity. A
// single-source app (one component) uses the app name as its Helm release, so its
// sole workload is labelled instance={app}. A composed app gives each component
// its own release {app}-{component} — matching the publisher's per-component
// ReleaseName — so each is labelled instance={app}-{component}. This is the stable
// handle status/log queries select on (composed workloads are NOT labelled
// instance={app}).
func (a *App) WorkloadInstances() []WorkloadInstance {
	enabled := make([]ComponentSpec, 0, len(a.Spec.Components))
	for _, c := range a.Spec.Components {
		if c.Enabled {
			enabled = append(enabled, c)
		}
	}
	if !a.Spec.IsComposed() {
		comp := ""
		oneShot := false
		if len(enabled) > 0 {
			comp = enabled[0].Name
			oneShot = enabled[0].Type.OneShot()
		} else if len(a.Spec.Components) > 0 {
			comp = a.Spec.Components[0].Name
			oneShot = a.Spec.Components[0].Type.OneShot()
		}
		return []WorkloadInstance{{Component: comp, Instance: a.Name, OneShot: oneShot, CDBound: len(a.Spec.Images) > 0}}
	}
	out := make([]WorkloadInstance, 0, len(enabled))
	for _, c := range enabled {
		out = append(out, WorkloadInstance{Component: c.Name, Instance: a.Name + "-" + c.Name, OneShot: c.Type.OneShot(), CDBound: len(c.Images) > 0})
	}
	return out
}

// InstanceForComponent returns the instance label for a named component, or ""
// when the component isn't one of the app's enabled components.
func (a *App) InstanceForComponent(component string) string {
	for _, wi := range a.WorkloadInstances() {
		if wi.Component == component {
			return wi.Instance
		}
	}
	return ""
}

// DiagnosticLevel classifies a Diagnostic by severity.
type DiagnosticLevel string

const (
	DiagnosticError   DiagnosticLevel = "error"
	DiagnosticWarning DiagnosticLevel = "warning"
	// DiagnosticInfo is non-failure context (e.g. a per-cluster status
	// breakdown for a fan-out environment).
	DiagnosticInfo DiagnosticLevel = "info"
)

// Diagnostic is one problem report about an app environment's delivery,
// gathered from ArgoCD / External Secrets. Title is a short summary; Detail
// is the raw upstream message; Hint is suparship's plain-language suggestion
// for fixing it (may be empty when no pattern matched).
type Diagnostic struct {
	// Source identifies where the diagnostic came from, e.g. "argocd",
	// "argocd-platform", "external-secrets".
	Source string `json:"source"`
	// Level is "error" or "warning".
	Level DiagnosticLevel `json:"level"`
	// Title is a short human-readable summary.
	Title string `json:"title"`
	// Detail is the raw upstream message.
	Detail string `json:"detail,omitempty"`
	// Hint is suparship's suggested fix, when a known pattern matched.
	Hint string `json:"hint,omitempty"`
	// Cluster names the destination cluster this diagnostic came from, set when
	// an env fans out to more than one cluster so the operator can tell which
	// cluster is unhealthy. Empty for single-cluster envs.
	Cluster string `json:"cluster,omitempty"`
}

// AppEnvironment is a running instance of an App in a specific environment.
// It combines the desired release intent (what should be running) with the
// live runtime status observed from the cluster (what is actually running).
//
// Key rules:
//   - Desired config lives in App/AppSpec — it is stored in Git-backed
//     ConfigMaps and describes *what should be deployed*.
//   - Runtime state (Status, URLs) lives here — it is derived from live cluster
//     observations and MUST NOT be stored back as desired config.
//   - Environment is a runtime context for an app, not a top-level navigation
//     object. Developers navigate to the app, then switch environment.
//
// See docs/app-model.md — "Environment — runtime context, not a navigation object".
type AppEnvironment struct {
	PreviewLease *PreviewLease `json:"previewLease,omitempty"`
	// PullRequest links a preview to a GitHub PR for deployment updates.
	PullRequest int `json:"pullRequest,omitempty"`
	// AppName is the parent app this instance belongs to.
	AppName string `json:"appName"`
	// ProjectName is the owning project.
	ProjectName string `json:"projectName"`
	// EnvName is the logical environment name (e.g. "staging", "prod", "pr-42").
	EnvName string `json:"envName"`
	// EnvType classifies the environment as staging, prod, or preview.
	// This is a soft hint for UI rendering only. Pipeline ordering is
	// controlled by Order, not by this field.
	EnvType AppEnvironmentType `json:"envType"`
	// BaseEnv is the stable environment a preview was cloned from (e.g.
	// "staging"). Set only for preview instances; empty for stable envs. Lets the
	// UI group a preview under the environment it derives from.
	BaseEnv string `json:"baseEnv,omitempty"`
	// Order defines the position of this environment in the promotion pipeline.
	// Lower values are deployed earlier (e.g. staging=1, prod=2). Preview
	// environments always have Order=0 and are excluded from the pipeline chain.
	Order int `json:"order,omitempty"`
	// Namespace is the Kubernetes namespace for this environment instance.
	// Convention: {app}-{envName} for all environments, e.g. "hello-staging",
	// "hello-prod", "hello-pr-42".
	Namespace string `json:"namespace"`
	// Release is the release currently targeted for this environment.
	// Nil means no release has been promoted here yet.
	Release *AppReleaseRef `json:"release,omitempty"`
	// URLs are the ingress hostnames assigned to this environment instance.
	URLs []string `json:"urls,omitempty"`
	// Status is the live runtime health summary observed from the cluster.
	Status AppRuntimeStatus `json:"status"`
}

// DisposableInValidation applies only to the selected ephemeral validator.
func (c ComponentSpec) DisposableInValidation(cd CDConfig, env string) bool {
	return c.Stateful && c.ReleaseValidationDataPolicy == "disposable" && cd.EphemeralValidation() && env == cd.ReleaseValidationEnvironment
}

// EnabledInReleaseValidation includes every component unless explicitly opted out.
func (c ComponentSpec) EnabledInReleaseValidation() bool {
	return c.ReleaseValidationEnabled == nil || *c.ReleaseValidationEnabled
}

// AppForReleaseValidation returns an environment-scoped copy; stable environments
// and stored component definitions remain untouched.
func AppForReleaseValidation(app *App, env string) *App {
	if env == "" || env != app.Spec.CD.ReleaseValidationEnvironment || !app.Spec.IsComposed() {
		return app
	}
	out := *app
	out.Spec.renderComposed = true
	out.Spec.Components = make([]ComponentSpec, 0, len(app.Spec.Components))
	for _, c := range app.Spec.Components {
		if c.EnabledInReleaseValidation() {
			out.Spec.Components = append(out.Spec.Components, c)
		}
	}
	return &out
}

// StandaloneServiceName keeps standalone Application names consistent
// with the split renderer when the project gains a second service.
func (s AppSpec) StandaloneServiceName() string {
	if s.ServiceApplications && !s.IsComposed() && len(s.Components) == 1 {
		return s.Components[0].Name
	}
	return ""
}

type PreviewTimeline struct {
	RequestedAt time.Time  `json:"requestedAt"`
	PublishedAt *time.Time `json:"publishedAt,omitempty"`
	SyncedAt    *time.Time `json:"syncedAt,omitempty"`
	ReadyAt     *time.Time `json:"readyAt,omitempty"`
	FailedAt    *time.Time `json:"failedAt,omitempty"`
	Failure     string     `json:"failure,omitempty"`
}

type PreviewLease struct {
	Timeline  *PreviewTimeline           `json:"timeline,omitempty"`
	CreatedAt *time.Time                 `json:"createdAt,omitempty"`
	Overrides map[string]PreviewOverride `json:"overrides,omitempty"`
	Storage   map[string][]PreviewMount  `json:"storage,omitempty"`
	StorageID string                     `json:"storageID,omitempty"`
	Services  []string                   `json:"services,omitempty"`
	Owner     string                     `json:"owner"`
	ExpiresAt time.Time                  `json:"expiresAt"`
	Warned    bool                       `json:"warned,omitempty"`
}
