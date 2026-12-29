package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/suparcloud/suparship/internal/envconfig"
)

const ServiceStorageVersion = "suparship.io/v1alpha1"

// StableServiceID is derived exclusively from physical compatibility
// coordinates so identity survives logical project and storage migration.
func StableServiceID(project, app, component string) string {
	raw, _ := json.Marshal([]string{project, app, component})
	sum := sha256.Sum256(raw)
	return "svc-" + hex.EncodeToString(sum[:20])
}

// StandaloneServiceSpec owns the chart and values for a single-chart service.
// The optional Component retains its single workload's original settings.
type StandaloneServiceSpec struct {
	Template   AppTemplateRef      `json:"template"`
	Values     map[string]any      `json:"values,omitempty"`
	RawValues  map[string]any      `json:"rawValues,omitempty"`
	SecretRefs []AppSecretRef      `json:"secretRefs,omitempty"`
	Images     []AppImageBinding   `json:"images,omitempty"`
	EnvConfig  envconfig.EnvConfig `json:"envConfig,omitempty"`
}

// ServiceRecord is a persisted chart-backed service definition. Shared
// deployment configuration remains in its atomic ServiceUnit.
type ServiceRecord struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Spec       *ComponentSpec         `json:"spec,omitempty"`
	Standalone *StandaloneServiceSpec `json:"standalone,omitempty"`
}

// ServiceUnit persists independent service definitions and shared settings in
// one transaction. Its physical source coordinates remain the contract for
// existing GitOps publisher, environment records and v1 clients.
type ServiceUnit struct {
	APIVersion     string            `json:"apiVersion"`
	Kind           string            `json:"kind"`
	SourceProject  string            `json:"sourceProject"`
	SourceApp      string            `json:"sourceApp"`
	Shared         AppSpec           `json:"shared"`
	Services       []ServiceRecord   `json:"services"`
	AppliedReviews map[string]string `json:"appliedReviews,omitempty"`
	ReviewReceipts map[string]bool   `json:"reviewReceipts,omitempty"`
}

func NewServiceUnit(app *App) (ServiceUnit, error) {
	if app == nil || app.ProjectName == "" || app.Name == "" {
		return ServiceUnit{}, fmt.Errorf("missing service deployment identity")
	}
	unit := ServiceUnit{APIVersion: ServiceStorageVersion, Kind: "ServiceUnit", SourceProject: app.ProjectName, SourceApp: app.Name, Shared: app.Spec,
		AppliedReviews: app.AppliedReviews, ReviewReceipts: app.ReviewReceipts}
	unit.Shared.Components = nil
	if !app.Spec.IsComposed() {
		record := ServiceRecord{ID: StableServiceID(app.ProjectName, app.Name, ""), Name: app.Name,
			Standalone: &StandaloneServiceSpec{Template: app.Spec.Template, Values: app.Spec.Values, RawValues: app.Spec.RawValues, SecretRefs: app.Spec.SecretRefs, Images: app.Spec.Images, EnvConfig: app.Spec.EnvConfig}}
		if len(app.Spec.Components) == 1 {
			c := app.Spec.Components[0]
			record.Spec = &c
		}
		unit.Shared.Template = AppTemplateRef{}
		unit.Shared.Values = nil
		unit.Shared.RawValues = nil
		unit.Shared.SecretRefs = nil
		unit.Shared.Images = nil
		unit.Shared.EnvConfig = envconfig.EnvConfig{}
		unit.Services = []ServiceRecord{record}
	} else {
		for _, c := range app.Spec.Components {
			c := c
			unit.Services = append(unit.Services, ServiceRecord{ID: StableServiceID(app.ProjectName, app.Name, c.Name), Name: c.Name, Spec: &c})
		}
	}
	if _, err := unit.App(); err != nil {
		return ServiceUnit{}, err
	}
	return unit, nil
}

// App returns the compatibility deployment view, preserving component order,
// legacy overrides, and operation receipts.
func (u ServiceUnit) App() (*App, error) {
	if u.APIVersion != ServiceStorageVersion || u.Kind != "ServiceUnit" || u.SourceProject == "" || u.SourceApp == "" || (len(u.Services) == 0 && !u.Shared.Composed) || len(u.Shared.Components) != 0 {
		return nil, fmt.Errorf("invalid canonical service unit")
	}
	app := &App{Name: u.SourceApp, ProjectName: u.SourceProject, Spec: u.Shared, AppliedReviews: u.AppliedReviews, ReviewReceipts: u.ReviewReceipts}
	if len(u.Services) == 1 && !u.Shared.Composed {
		s := u.Services[0]
		if s.Standalone == nil || s.Name != u.SourceApp || s.ID != StableServiceID(u.SourceProject, u.SourceApp, "") {
			return nil, fmt.Errorf("invalid standalone service record")
		}
		c := s.Standalone
		app.Spec.Template = c.Template
		app.Spec.Values = c.Values
		app.Spec.RawValues = c.RawValues
		app.Spec.SecretRefs = c.SecretRefs
		app.Spec.Images = c.Images
		app.Spec.EnvConfig = c.EnvConfig
		if s.Spec != nil {
			app.Spec.Components = []ComponentSpec{*s.Spec}
		}
		return app, nil
	}
	seen := map[string]bool{}
	for _, s := range u.Services {
		if s.Spec == nil || s.Standalone != nil || s.Name == "" || s.Spec.Name != s.Name || seen[s.Name] || s.ID != StableServiceID(u.SourceProject, u.SourceApp, s.Name) {
			return nil, fmt.Errorf("invalid or duplicate composed service record")
		}
		seen[s.Name] = true
		app.Spec.Components = append(app.Spec.Components, *s.Spec)
	}
	return app, nil
}
