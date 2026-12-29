// Package servicemigration inventories legacy project data and prepares shadow service records.
package servicemigration

import (
	"fmt"
	"sort"

	"github.com/suparcloud/suparship/internal/domain"
)

// ServiceMapping keeps logical service identity separate from legacy workload identity.
type ServiceMapping struct {
	ID             string                `json:"id"`
	Project        string                `json:"project"`
	App            string                `json:"app"`
	Component      string                `json:"component,omitempty"`
	ComponentAlias string                `json:"componentAlias,omitempty"`
	DisplayName    string                `json:"displayName"`
	Template       domain.AppTemplateRef `json:"template"`
	Stack          string                `json:"stack,omitempty"`
	Enabled        bool                  `json:"enabled"`
	Stateful       bool                  `json:"stateful"`
	CoupledGroup   string                `json:"coupledGroup,omitempty"`
}

func stableID(project, app, component string) string {
	return domain.StableServiceID(project, app, component)
}

// Catalog maps a plain app to one service and each composed component to its
// own service, retaining disabled and stateful components for compatibility.
func Catalog(projectName string, apps []*domain.App) ([]ServiceMapping, error) {
	out := make([]ServiceMapping, 0)
	seen := map[string]bool{}
	for _, app := range apps {
		if app == nil || app.Name == "" || app.ProjectName != projectName || seen[app.Name] {
			return nil, fmt.Errorf("invalid or duplicate app identity in project %q", projectName)
		}
		seen[app.Name] = true
		base := ServiceMapping{Project: projectName, App: app.Name, Stack: app.Spec.Stack,
			DisplayName: app.Spec.DisplayName, Enabled: true, Template: app.Spec.Template,
			ID: stableID(projectName, app.Name, "")}
		if base.DisplayName == "" {
			base.DisplayName = app.Name
		}
		if !app.Spec.IsComposed() {
			if len(app.Spec.Components) == 1 {
				c := app.Spec.Components[0]
				base.ComponentAlias = c.Name
				base.Enabled = c.Enabled
				base.Stateful = c.Stateful
				if c.Template != nil {
					base.Template = *c.Template
				}
			}
			out = append(out, base)
			continue
		}
		components := map[string]bool{}
		for _, c := range app.Spec.Components {
			if c.Name == "" || components[c.Name] {
				return nil, fmt.Errorf("ambiguous component identity in app %q", app.Name)
			}
			components[c.Name] = true
			m := base
			m.Component = c.Name
			m.ComponentAlias = c.Name
			m.DisplayName = base.DisplayName + " / " + c.Name
			m.ID = stableID(projectName, app.Name, c.Name)
			m.Enabled = c.Enabled
			m.Stateful = c.Stateful
			if c.Template != nil {
				m.Template = *c.Template
			}
			// Stateful dependencies have separate legacy lifecycle and no automatic updates.
			if !c.Stateful {
				m.CoupledGroup = base.ID
			}
			out = append(out, m)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
