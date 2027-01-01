package domain

// ValueSection groups developer fields without changing their Helm paths.
type ValueSection struct {
	ID          string `json:"id" yaml:"id"`
	Title       string `json:"title" yaml:"title"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Expanded    bool   `json:"expanded" yaml:"expanded,omitempty"`
}

// TemplateOverride is an org/platform-level Helm values overlay layered on top of
// a template's own DefaultValues/EnvValues and below a developer's per-app
// overrides at publish. Platform engineers author it from the template UI to
// apply org-specific defaults (e.g. resource limits, env values) to a chart
// WITHOUT forking the upstream template.
//
// It is stored as its own org resource — separate from the template's ConfigMap —
// so an external template sync (which overwrites the template body) never clobbers
// it. Shape mirrors tpl.TemplateSpec.DefaultValues/EnvValues so the publisher can
// merge them into the same platform layer.
type TemplateOverride struct {
	// DefaultValues applies to every environment.
	DefaultValues map[string]any `json:"defaultValues,omitempty" yaml:"defaultValues,omitempty"`
	// EnvValues holds per-environment overlays keyed by environment name,
	// layered after DefaultValues.
	EnvValues map[string]map[string]any `json:"envValues,omitempty" yaml:"envValues,omitempty"`
	// ClusterValues holds per-cluster overlays keyed by cluster ref, layered
	// after EnvValues. Env-agnostic: a cluster's block applies in every env that
	// deploys to it — for cloud-intrinsic structured annotations (e.g. an
	// Azure-internal-LB or AWS-NLB annotation) that token substitution can't
	// express. Simple per-cluster values can instead use ((platform.cluster)) or
	// cluster-scoped ((vars.*)).
	ClusterValues map[string]map[string]any `json:"clusterValues,omitempty" yaml:"clusterValues,omitempty"`
	// PreviewDefaultValues is a default Helm values overlay applied to EVERY
	// preview of apps built from this template, layered on top of the base env's
	// composition and BELOW the app's own preview override (apps can modify/
	// extend). Preview-only — does not affect stable envs. Sync-safe.
	PreviewDefaultValues map[string]any `json:"previewDefaultValues,omitempty" yaml:"previewDefaultValues,omitempty"`
	// Metadata holds operator-set display-metadata overrides (title/category/
	// description) that win over the template's own. Lets operators fix
	// auto-import mistakes on read-only synced/built-in templates from the UI
	// without editing the source — stored here so a re-sync can't clobber it.
	Metadata *TemplateMetadataOverride `json:"metadata,omitempty" yaml:"metadata,omitempty"`
	// Images holds the per-service image mapping (external-CD / Kargo wiring)
	// when set from the UI for a read-only synced/built-in template. When
	// non-empty it REPLACES the template's own image mapping at read + publish,
	// so operators can wire up CD for a BYO chart without editing its source.
	// Mirrors tpl.TemplateImage; the server layer converts.
	Images []TemplateImageOverride `json:"images,omitempty" yaml:"images,omitempty"`
	// DeveloperValues holds the developer-facing values projection when set from the
	// UI for a read-only synced/built-in template. When non-empty it REPLACES the
	// template's own projection at read, so an operator can curate which values a
	// developer sees for a BYO chart without editing its source. Mirrors
	// tpl.ValueField; the server layer converts.
	DeveloperValueSections []ValueSection       `json:"developerValueSections,omitempty" yaml:"developerValueSections,omitempty"`
	DeveloperValues        []ValueFieldOverride `json:"developerValues,omitempty" yaml:"developerValues,omitempty"`
	// DeliveryMode overrides the template's default app delivery mode ("pipeline"
	// or "direct") for read-only synced/built-in templates, so an operator can
	// mark a synced off-the-shelf chart (valkey, redis, postgres) "direct" without
	// editing its source. Empty = no override (use the template's own). Sync-safe.
	DeliveryMode string `json:"deliveryMode,omitempty" yaml:"deliveryMode,omitempty"`
	// Disabled retires the template from active use: the gallery marks it
	// disabled and app creation refuses it, while EXISTING apps built from it
	// keep working (values editing, publishing, upgrades are untouched — apps
	// pin chart versions, not gallery entries). This is how an operator
	// "removes" a built-in template: built-ins ship on disk inside the image,
	// so deletion isn't a mechanism — a sync-safe flag is. Reversible via the
	// same PATCH that set it.
	Disabled bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
}

// TemplateMetadataOverride carries display-metadata overrides. Each field is
// applied only when non-empty (an empty string means "no override — use the
// template's own value").
type TemplateMetadataOverride struct {
	Title       string `json:"title,omitempty" yaml:"title,omitempty"`
	Category    string `json:"category,omitempty" yaml:"category,omitempty"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
}

// TemplateImageOverride mirrors tpl.TemplateImage for storage in a sync-safe
// override (domain must not import tpl). The server layer converts between them.
type TemplateImageOverride struct {
	Name              string `json:"name" yaml:"name"`
	Repository        string `json:"repository" yaml:"repository"`
	TagKey            string `json:"tagKey" yaml:"tagKey"`
	TagPattern        string `json:"tagPattern,omitempty" yaml:"tagPattern,omitempty"`
	SelectionStrategy string `json:"selectionStrategy,omitempty" yaml:"selectionStrategy,omitempty"`
}

// ValueFieldOverride mirrors tpl.ValueField for storage in a sync-safe override
// (domain must not import tpl). The server layer converts between them.
type ValueFieldOverride struct {
	Section     string   `json:"section,omitempty" yaml:"section,omitempty"`
	Path        string   `json:"path" yaml:"path"`
	Mirrors     []string `json:"mirrors,omitempty" yaml:"mirrors,omitempty"`
	Title       string   `json:"title,omitempty" yaml:"title,omitempty"`
	Type        string   `json:"type,omitempty" yaml:"type,omitempty"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Required    bool     `json:"required,omitempty" yaml:"required,omitempty"`
	Default     any      `json:"default,omitempty" yaml:"default,omitempty"`
	Options     []string `json:"options,omitempty" yaml:"options,omitempty"`
	Min         *float64 `json:"min,omitempty" yaml:"min,omitempty"`
	Max         *float64 `json:"max,omitempty" yaml:"max,omitempty"`
	Pattern     string   `json:"pattern,omitempty" yaml:"pattern,omitempty"`
}

// IsEmpty reports whether the metadata override carries nothing.
func (m *TemplateMetadataOverride) IsEmpty() bool {
	return m == nil || (m.Title == "" && m.Category == "" && m.Description == "")
}

// IsEmpty reports whether the override carries nothing — used to decide whether
// to persist a ConfigMap at all (an empty override is deleted, not stored).
func (o *TemplateOverride) IsEmpty() bool {
	if o == nil {
		return true
	}
	if len(o.DefaultValues) > 0 {
		return false
	}
	for _, ev := range o.EnvValues {
		if len(ev) > 0 {
			return false
		}
	}
	for _, cv := range o.ClusterValues {
		if len(cv) > 0 {
			return false
		}
	}
	if len(o.PreviewDefaultValues) > 0 {
		return false
	}
	if len(o.Images) > 0 {
		return false
	}
	if len(o.DeveloperValueSections) > 0 || len(o.DeveloperValues) > 0 {
		return false
	}
	if o.DeliveryMode != "" {
		return false
	}
	// A bare Disabled:true is a real override — dropping it here would make
	// Save() delete the ConfigMap and silently re-enable the template.
	if o.Disabled {
		return false
	}
	return o.Metadata.IsEmpty()
}
