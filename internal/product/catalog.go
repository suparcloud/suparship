package product

import (
	"cmp"
	"errors"
	"slices"

	"github.com/suparcloud/suparship/internal/domain"
)

// CatalogProject and CatalogService omit charts, configuration, secret
// references and grants. The caller must authorize the source scopes first.
type CatalogProject struct {
	CanDevelop    bool             `json:"canDevelop"`
	CanManage     bool             `json:"canManage"`
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	DisplayName   string           `json:"displayName,omitempty"`
	SourceProject string           `json:"sourceProject,omitempty"`
	SourceApp     string           `json:"sourceApp,omitempty"`
	Services      []CatalogService `json:"services"`
}
type CatalogService struct {
	PreviewEnabled  bool   `json:"previewEnabled"`
	ID              string `json:"id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	Stateful        bool   `json:"stateful"`
	Enabled         bool   `json:"enabled"`
	SourceComponent string `json:"sourceComponent,omitempty"`
}

func Catalog(plan ImportPlan) []CatalogProject {
	projects := make([]CatalogProject, 0, len(plan.Projects))
	aliases := map[string]SourceAlias{}
	for _, alias := range plan.Aliases {
		key := alias.ServiceID
		if key == "" {
			key = alias.ProjectID
		}
		aliases[key] = alias
	}
	for _, p := range plan.Projects {
		source := aliases[p.ID]
		view := CatalogProject{ID: p.ID, Name: p.Slug, DisplayName: p.DisplayName, SourceProject: source.Scope, SourceApp: source.App, Services: []CatalogService{}}
		for _, s := range plan.Services {
			if s.ProjectID == p.ID {
				component := domain.ComponentSpec{Template: &s.Spec.Template, Type: s.Spec.Type, Stateful: s.Spec.Stateful, PreviewEnabled: s.Spec.PreviewEnabled}
				view.Services = append(view.Services, CatalogService{ID: s.ID, PreviewEnabled: p.PreviewsEnabled && component.EnabledInPreview(), Name: s.Slug, Kind: cmp.Or(string(s.Spec.Type), "workload"), SourceComponent: aliases[s.ID].Component, Enabled: s.Spec.Enabled, Stateful: s.Spec.Stateful})
			}
		}
		slices.SortFunc(view.Services, func(a, b CatalogService) int { return cmp.Compare(a.Name, b.Name) })
		projects = append(projects, view)
	}
	SortCatalog(projects)
	return projects
}
func SortCatalog(projects []CatalogProject) {
	slices.SortFunc(projects, func(a, b CatalogProject) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) })
}

var ErrAmbiguous = errors.New("ambiguous selector; use its stable ID")

func FindProject(projects []CatalogProject, key string) (CatalogProject, error) {
	var match *CatalogProject
	for _, p := range projects {
		if p.ID == key || p.Name == key {
			if match != nil {
				return CatalogProject{}, ErrAmbiguous
			}
			match = &p
		}
	}
	if match == nil {
		return CatalogProject{}, ErrNotFound
	}
	return *match, nil
}
func FindService(project CatalogProject, key string) (CatalogService, error) {
	var match *CatalogService
	for _, s := range project.Services {
		if s.ID == key || s.Name == key {
			if match != nil {
				return CatalogService{}, ErrAmbiguous
			}
			match = &s
		}
	}
	if match == nil {
		return CatalogService{}, ErrNotFound
	}
	return *match, nil
}
