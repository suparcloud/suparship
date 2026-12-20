package product

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
)

type LegacyImportInput struct {
	Organization *rbac.Org
	Apps         []*domain.App
	ProjectSlugs map[string]string
	ServiceIDs   map[string]string
	Environments []domain.AppEnvironment
	// Composed preserves archived composed topology when zero or one service remains.
	Composed map[string]bool
}
type SourceAlias struct {
	Scope     string `json:"scope"`
	App       string `json:"app"`
	Component string `json:"component,omitempty"`
	ProjectID string `json:"projectId"`
	ServiceID string `json:"serviceId,omitempty"`
}
type ImportPlan struct {
	Organization   Organization      `json:"organization"`
	Projects       []Project         `json:"projects"`
	Services       []Service         `json:"services"`
	Environments   []Environment     `json:"environments"`
	Teams          []Team            `json:"teams"`
	AccessBindings []AccessBinding   `json:"accessBindings"`
	Aliases        []SourceAlias     `json:"aliases"`
	SourceVersions map[string]string `json:"sourceVersions"`
}

// PlanLegacyImport builds a non-authoritative native inventory. It copies role
// bindings to the exact descendants of their old source scope; wildcards are
// expanded to these same descendants, never to future Projects.
func PlanLegacyImport(input LegacyImportInput) (ImportPlan, error) {
	org := input.Organization
	if org == nil || org.Name == "" {
		return ImportPlan{}, fmt.Errorf("organization required")
	}
	plan := ImportPlan{Organization: Organization{ID: legacyID("organization", org.Name), Slug: org.Name, DisplayName: org.DisplayName, Configuration: Configuration{EnvConfig: org.EnvConfig}}, SourceVersions: map[string]string{}}
	teams := map[string]string{}
	for _, old := range org.Teams {
		if old.Name == "" || teams[old.Name] != "" {
			return ImportPlan{}, fmt.Errorf("duplicate or empty team %q", old.Name)
		}
		team := Team{ID: legacyID("team", org.Name, old.Name), OrganizationID: plan.Organization.ID, Slug: old.Name, DisplayName: old.DisplayName, Members: old.Members}
		teams[old.Name] = team.ID
		plan.Teams = append(plan.Teams, team)
	}
	for _, grant := range org.RoleBindings {
		if !rbac.IsValidRole(grant.Role) || (grant.Team == "") == (grant.Group == "") || grant.Team != "" && teams[grant.Team] == "" || grant.Project == "" {
			return ImportPlan{}, fmt.Errorf("invalid source role binding for %q", grant.Project)
		}
	}
	slugs := map[string]string{}
	serviceIDs := map[string]bool{}
	scopes := map[string]int{}
	for _, app := range input.Apps {
		if app == nil || app.ProjectName == "" || app.Name == "" {
			return ImportPlan{}, fmt.Errorf("source app must identify its scope and name")
		}
		scopes[app.ProjectName]++
	}
	for _, app := range input.Apps {
		id := LegacyProjectID(app.ProjectName, app.Name)
		if _, found := plan.SourceVersions[id]; found {
			return ImportPlan{}, fmt.Errorf("duplicate source app %s/%s", app.ProjectName, app.Name)
		}
		plan.SourceVersions[id] = app.StoreVersion
		slug := app.Name
		if override, ok := input.ProjectSlugs[id]; ok {
			slug = override
		}
		if err := ValidateSlug(slug); err != nil {
			return ImportPlan{}, err
		}
		if previous := slugs[slug]; previous != "" {
			return ImportPlan{}, fmt.Errorf("project slug %q collides: provide an explicit mapping", slug)
		}
		if scopes[slug] > 0 && (slug != app.ProjectName || scopes[slug] > 1) {
			return ImportPlan{}, fmt.Errorf("project slug %q collides with a reserved legacy scope alias", slug)
		}
		slugs[slug] = id
		spec := app.Spec
		project := Project{ID: id, OrganizationID: plan.Organization.ID, Slug: slug, DisplayName: spec.DisplayName, Description: spec.Description, PreviewsEnabled: spec.PreviewsEnabled,
			Configuration: Configuration{EnvConfig: spec.EnvConfig, Values: spec.Values, RawValues: spec.RawValues, SecretRefs: spec.SecretRefs}}
		if project.DisplayName == "" {
			project.DisplayName = app.Name
		}
		preview := spec.EnvironmentDefaults[domain.PreviewOverrideKey]
		project.PreviewConfiguration = Configuration{Values: preview.Values, RawValues: preview.RawValues, EnvConfig: preview.EnvConfig}
		plan.Projects = append(plan.Projects, project)
		plan.Aliases = append(plan.Aliases, SourceAlias{Scope: app.ProjectName, App: app.Name, ProjectID: id})
		bindings := map[string]AccessBinding{}
		for _, grant := range org.RoleBindings {
			if grant.Project != "*" && grant.Project != app.ProjectName {
				continue
			}
			binding := AccessBinding{ProjectID: id, PrincipalType: PrincipalGroup, PrincipalID: grant.Group, Role: grant.Role}
			if grant.Team != "" {
				binding.PrincipalType = PrincipalTeam
				binding.PrincipalID = teams[grant.Team]
			}
			if rbac.RoleLevel(binding.Role) > rbac.RoleLevel(bindings[binding.ID()].Role) {
				bindings[binding.ID()] = binding
			}
		}
		for _, binding := range bindings {
			plan.AccessBindings = append(plan.AccessBindings, binding)
		}
		components := spec.Components
		composed := spec.IsComposed() || input.Composed[id]
		if !composed && len(components) == 0 {
			images := make([]domain.ComponentImage, 0, len(spec.Images))
			for _, image := range spec.Images {
				images = append(images, domain.ComponentImage{Name: image.Name, TagKey: image.TagKey, TagPattern: image.TagPattern, SelectionStrategy: image.SelectionStrategy})
			}
			components = []domain.ComponentSpec{{Name: app.Name, Enabled: true, Template: &spec.Template, Images: images}}
		}
		seen := map[string]bool{}
		for _, component := range components {
			if err := ValidateSlug(component.Name); err != nil {
				return ImportPlan{}, err
			}
			if seen[component.Name] {
				return ImportPlan{}, fmt.Errorf("duplicate service %q in %s", component.Name, id)
			}
			seen[component.Name] = true
			alias := component.Name
			if !composed {
				alias = ""
			}
			serviceID := LegacyServiceID(app.ProjectName, app.Name, alias)
			if existing, ok := input.ServiceIDs[serviceID]; ok {
				serviceID = existing
			}
			if serviceID == "" || serviceIDs[serviceID] {
				return ImportPlan{}, fmt.Errorf("empty or duplicate service ID %q", serviceID)
			}
			serviceIDs[serviceID] = true
			template := spec.Template
			if composed && component.Template != nil {
				template = *component.Template
			}
			slug := component.Name
			if !composed {
				slug = app.Name
			}
			service := Service{ID: serviceID, ProjectID: id, Slug: slug, DisplayName: slug, Spec: ServiceSpec{
				Template: template, Type: component.Type, Enabled: component.Enabled, Stateful: component.Stateful, ExposeMode: component.ExposeMode,
				Configuration: Configuration{RawValues: component.Values}, InheritProjectVars: component.InheritAppVars, EnvVars: component.EnvVars, Images: component.Images,
				PreviewEnabled: component.PreviewEnabled, ReleaseValidationEnabled: component.ReleaseValidationEnabled, ReleaseValidationDataPolicy: component.ReleaseValidationDataPolicy,
				EnvironmentOverrides: map[string]ServiceEnvironmentOverride{},
			}}
			if !composed {
				service.Spec.Images = nil
				for _, image := range spec.Images {
					service.Spec.Images = append(service.Spec.Images, domain.ComponentImage{Name: image.Name, TagKey: image.TagKey, TagPattern: image.TagPattern, SelectionStrategy: image.SelectionStrategy})
				}
			}
			for env, override := range spec.EnvironmentDefaults {
				componentKey := component.Name
				if len(spec.Components) == 0 {
					componentKey = ""
				}
				serviceOverride := ServiceEnvironmentOverride{Configuration: Configuration{RawValues: override.ComponentValues[componentKey]}, TemplateVersion: override.TemplateVersions[componentKey]}
				if vars, ok := override.ComponentEnvVars[componentKey]; ok {
					serviceOverride.EnvVars = &vars
				}
				if serviceOverride.TemplateVersion != "" || serviceOverride.EnvVars != nil || len(serviceOverride.Configuration.RawValues) > 0 {
					service.Spec.EnvironmentOverrides[env] = serviceOverride
				}
			}
			plan.Services = append(plan.Services, service)
			plan.Aliases = append(plan.Aliases, SourceAlias{Scope: app.ProjectName, App: app.Name, Component: alias, ProjectID: id, ServiceID: serviceID})
		}
		orgEnvs := map[string]rbac.OrgEnvironment{}
		for _, old := range org.Environments {
			if err := ValidateSlug(old.Name); err != nil {
				return ImportPlan{}, err
			}
			if _, exists := orgEnvs[old.Name]; exists {
				return ImportPlan{}, fmt.Errorf("duplicate organization environment %q", old.Name)
			}
			orgEnvs[old.Name] = old
		}
		appEnvs := map[string]domain.AppEnvironment{}
		for _, old := range input.Environments {
			if old.ProjectName != app.ProjectName || old.AppName != app.Name {
				continue
			}
			if err := ValidateSlug(old.EnvName); err != nil {
				return ImportPlan{}, err
			}
			if _, exists := appEnvs[old.EnvName]; exists {
				return ImportPlan{}, fmt.Errorf("duplicate environment %s/%s", app.Name, old.EnvName)
			}
			appEnvs[old.EnvName] = old
		}
		names := map[string]bool{}
		for name := range orgEnvs {
			names[name] = true
		}
		for name := range appEnvs {
			names[name] = true
		}
		for name := range spec.EnvironmentDefaults {
			if name != domain.PreviewOverrideKey {
				names[name] = true
			}
		}
		for name := range names {
			if err := ValidateSlug(name); err != nil {
				return ImportPlan{}, err
			}
			old := orgEnvs[name]
			instance := appEnvs[name]
			override := spec.EnvironmentDefaults[name]
			order := old.Order
			if instance.EnvName != "" {
				order = instance.Order
			}
			plan.Environments = append(plan.Environments, Environment{ID: legacyID("environment", id, name), ProjectID: id, Slug: name, DisplayName: old.DisplayName, Order: order, Type: instance.EnvType, BaseEnvironment: instance.BaseEnv, InheritedConfiguration: Configuration{EnvConfig: old.EnvConfig}, Configuration: Configuration{EnvConfig: override.EnvConfig, Values: override.Values, RawValues: override.RawValues}, PreviewConfiguration: Configuration{EnvConfig: override.PreviewEnvConfig}})
		}
	}
	// Normalize order and clone the inventory, so later source edits cannot
	// mutate a reviewed plan.
	sort.Slice(plan.Projects, func(i, j int) bool { return plan.Projects[i].ID < plan.Projects[j].ID })
	sort.Slice(plan.Services, func(i, j int) bool { return plan.Services[i].ID < plan.Services[j].ID })
	sort.Slice(plan.Environments, func(i, j int) bool { return plan.Environments[i].ID < plan.Environments[j].ID })
	sort.Slice(plan.Teams, func(i, j int) bool { return plan.Teams[i].ID < plan.Teams[j].ID })
	sort.Slice(plan.AccessBindings, func(i, j int) bool { return plan.AccessBindings[i].ID() < plan.AccessBindings[j].ID() })
	sort.Slice(plan.Aliases, func(i, j int) bool {
		a, b := plan.Aliases[i], plan.Aliases[j]
		if a.ProjectID != b.ProjectID {
			return a.ProjectID < b.ProjectID
		}
		return a.ServiceID < b.ServiceID
	})
	raw, err := json.Marshal(plan)
	if err != nil {
		return ImportPlan{}, err
	}
	var cloned ImportPlan
	err = json.Unmarshal(raw, &cloned)
	return cloned, err
}

// ApplyImport stages native records without switching write authority.
func ApplyImport(ctx context.Context, store RecordStore, plan ImportPlan) error {
	records, err := planRecords(plan)
	if err != nil {
		return err
	}
	return createImportRecords(ctx, store, records)
}
