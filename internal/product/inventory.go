package product

import (
	"github.com/suparcloud/suparship/internal/domain"
	"sort"
)

// Inventory is deliberately allowlisted. ImportPlan contains sensitive configuration.
type Inventory struct {
	Projects       []ProjectInventory `json:"projects"`
	AccessBindings int                `json:"accessBindings"`
	TokenScopes    int                `json:"tokenScopes"`
	Stacks         int                `json:"stacks"`
}
type ProjectInventory struct {
	DirectDelivery bool                   `json:"directDelivery"`
	ID             string                 `json:"id"`
	Name           string                 `json:"name"`
	SecretRefs     int                    `json:"secretRefCount"`
	Environments   []EnvironmentInventory `json:"environments"`
	Services       []ServiceInventory     `json:"services"`
}
type EnvironmentInventory struct {
	TargetClusters   []string `json:"targetClusters"`
	Name             string   `json:"name"`
	Order            int      `json:"order"`
	SecretRefs       int      `json:"secretRefCount"`
	ClusterOverrides int      `json:"clusterOverrideCount"`
}
type ServiceInventory struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Stateful             bool     `json:"stateful"`
	Enabled              bool     `json:"enabled"`
	SecretRefs           int      `json:"secretRefCount"`
	ClusterOverrides     int      `json:"clusterOverrideCount"`
	EnvironmentOverrides []string `json:"environmentOverrides"`
}

// Inventory reports stored layers, not effective runtime values or cutover readiness.
func (plan ImportPlan) Inventory(source LegacyImportInput) Inventory {
	specs := make(map[string]domain.AppSpec)
	for _, a := range source.Apps {
		specs[LegacyProjectID(a.ProjectName, a.Name)] = a.Spec
	}
	out := Inventory{AccessBindings: len(plan.AccessBindings), TokenScopes: len(plan.TokenScopes), Stacks: len(plan.LegacyStacks)}
	for _, p := range plan.Projects {
		spec := specs[p.ID]
		row := ProjectInventory{DirectDelivery: spec.IsDirect(), ID: p.ID, Name: p.Slug, SecretRefs: secretCount(p.Configuration) + secretCount(p.PreviewConfiguration)}
		for _, e := range plan.Environments {
			if e.ProjectID != p.ID {
				continue
			}
			row.Environments = append(row.Environments, EnvironmentInventory{
				Name: e.Slug, Order: e.Order, SecretRefs: secretCount(e.Configuration) + secretCount(e.PreviewConfiguration),
				ClusterOverrides: len(e.Configuration.ClusterOverrides),
				TargetClusters:   spec.EnvironmentDefaults[e.Slug].TargetClusters,
			})
		}
		for _, s := range plan.Services {
			if s.ProjectID != p.ID {
				continue
			}
			spec := s.Spec
			item := ServiceInventory{ID: s.ID, Name: s.Slug, Stateful: spec.Stateful, Enabled: spec.Enabled, SecretRefs: secretCount(spec.Configuration), ClusterOverrides: len(spec.Configuration.ClusterOverrides)}
			for name, o := range spec.EnvironmentOverrides {
				item.EnvironmentOverrides = append(item.EnvironmentOverrides, name)
				item.ClusterOverrides += len(o.Configuration.ClusterOverrides)
				item.SecretRefs += secretCount(o.Configuration)
			}
			sort.Strings(item.EnvironmentOverrides)
			row.Services = append(row.Services, item)
		}
		sort.Slice(row.Services, func(i, j int) bool { return row.Services[i].Name < row.Services[j].Name })
		sort.Slice(row.Environments, func(i, j int) bool {
			a, b := row.Environments[i], row.Environments[j]
			if a.Order == b.Order {
				return a.Name < b.Name
			}
			return a.Order < b.Order
		})
		out.Projects = append(out.Projects, row)
	}
	sort.Slice(out.Projects, func(i, j int) bool { return out.Projects[i].ID < out.Projects[j].ID })
	return out
}

func secretCount(c Configuration) int { return len(c.SecretRefs) + len(c.EnvConfig.SecretRefs) }
