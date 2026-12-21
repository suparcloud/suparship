package servicemigration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const ProjectMappingsConfigMap = "suparship-project-mappings"
const projectMappingsKey = "project-mappings.json"

// ProjectMapping is a logical project identity. SourceApp is empty for the
// original project containing its plain services. A mapped composed app keeps
// all existing storage, deployment and authorization coordinates.
type ProjectMapping struct {
	Name          string `json:"name"`
	Team          string `json:"team"`
	SourceProject string `json:"sourceProject"`
	SourceApp     string `json:"sourceApp"`
	DisplayName   string `json:"displayName"`
}

type ProjectMappingInput struct {
	Teams    map[string]string `json:"teams"`
	Projects map[string]string `json:"projects,omitempty"`
}

type ProjectMappedService struct {
	ID            string `json:"id"`
	Project       string `json:"project"`
	SourceProject string `json:"sourceProject"`
	SourceApp     string `json:"sourceApp"`
	Component     string `json:"component,omitempty"`
	Enabled       bool   `json:"enabled"`
}

type ProjectMappingPlan struct {
	APIVersion       string                 `json:"apiVersion"`
	Kind             string                 `json:"kind"`
	Generation       string                 `json:"generation"`
	ExistingProjects []string               `json:"existingProjects"`
	Mappings         []ProjectMapping       `json:"mappings"`
	Services         []ProjectMappedService `json:"services"`
}

func validLogicalProjectName(name string) bool {
	p := project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: name}}
	return p.Validate() == nil
}

func mappingGeneration(p ProjectMappingPlan) string {
	p.Generation = ""
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// PlanProjectMappings resolves explicit existing teams and composed-app
// aliases. Plain apps and pre-App services remain with their source project.
func PlanProjectMappings(ctx context.Context, projects project.Store, apps domain.AppStore, orgProvider rbac.OrgProvider, input ProjectMappingInput) (ProjectMappingPlan, error) {
	out := ProjectMappingPlan{APIVersion: Version, Kind: "TeamProjectMappings", ExistingProjects: []string{}, Mappings: []ProjectMapping{}, Services: []ProjectMappedService{}}
	if len(input.Teams) == 0 {
		return out, fmt.Errorf("an explicit team assignment is required for each selected source project")
	}
	org, err := orgProvider.GetOrg(ctx)
	if err != nil {
		return out, err
	}
	if org == nil {
		return out, fmt.Errorf("organization configuration is unavailable")
	}
	teams := map[string]bool{}
	for _, team := range org.Teams {
		teams[team.Name] = true
	}
	records, err := projects.List(ctx)
	if err != nil {
		return out, err
	}
	physical := map[string]*project.Project{}
	for _, p := range records {
		if p == nil || !validLogicalProjectName(p.Metadata.Name) || physical[p.Metadata.Name] != nil {
			return out, fmt.Errorf("invalid or duplicate existing project identity")
		}
		physical[p.Metadata.Name] = p
		out.ExistingProjects = append(out.ExistingProjects, p.Metadata.Name)
	}
	sort.Strings(out.ExistingProjects)
	sources := make([]string, 0, len(input.Teams))
	for source, team := range input.Teams {
		if physical[source] == nil {
			return out, fmt.Errorf("source project %q not found", source)
		}
		if team == "" || !teams[team] {
			return out, fmt.Errorf("team %q for project %q does not exist", team, source)
		}
		sources = append(sources, source)
	}
	sort.Strings(sources)
	used := map[string]bool{}
	for _, source := range sources {
		p := physical[source]
		team := input.Teams[source]
		display := p.Spec.DisplayName
		if display == "" {
			display = source
		}
		out.Mappings = append(out.Mappings, ProjectMapping{Name: source, Team: team, SourceProject: source, DisplayName: display})
		native, err := apps.ListApps(ctx, source)
		if err != nil {
			return out, err
		}
		all := IncludeLegacyServices(source, native, p.Spec.Services)
		catalog, err := Catalog(source, all)
		if err != nil {
			return out, err
		}
		targets := map[string]string{}
		for _, app := range all {
			target := source
			if app.Spec.IsComposed() {
				key := source + "/" + app.Name
				target = app.Name
				if override, ok := input.Projects[key]; ok {
					target = override
					used[key] = true
				}
				if !validLogicalProjectName(target) {
					return out, fmt.Errorf("invalid logical project name %q for %s", target, key)
				}
				if physical[target] != nil {
					return out, fmt.Errorf("logical project %q for %s collides with an existing project; supply an explicit override", target, key)
				}
				display := app.Spec.DisplayName
				if display == "" {
					display = app.Name
				}
				out.Mappings = append(out.Mappings, ProjectMapping{Name: target, Team: team, SourceProject: source, SourceApp: app.Name, DisplayName: display})
			}
			targets[app.Name] = target
		}
		for _, service := range catalog {
			out.Services = append(out.Services, ProjectMappedService{ID: service.ID, Project: targets[service.App], SourceProject: source, SourceApp: service.App, Component: service.Component, Enabled: service.Enabled})
		}
	}
	for key := range input.Projects {
		if !used[key] {
			return out, fmt.Errorf("override %q does not identify a composed app in a selected project", key)
		}
	}
	sort.Slice(out.Mappings, func(i, j int) bool { return out.Mappings[i].Name < out.Mappings[j].Name })
	sort.Slice(out.Services, func(i, j int) bool { return out.Services[i].ID < out.Services[j].ID })
	if err := validateProjectMappingPlan(out); err != nil {
		return out, err
	}
	out.Generation = mappingGeneration(out)
	return out, nil
}

func validateProjectMappingPlan(p ProjectMappingPlan) error {
	if p.APIVersion != Version || p.Kind != "TeamProjectMappings" || len(p.Mappings) == 0 {
		return fmt.Errorf("invalid project mappings schema")
	}
	physical := map[string]bool{}
	for _, name := range p.ExistingProjects {
		if !validLogicalProjectName(name) || physical[name] {
			return fmt.Errorf("invalid or duplicate existing project identity")
		}
		physical[name] = true
	}
	names := map[string]bool{}
	tuples := map[[2]string]ProjectMapping{}
	for _, m := range p.Mappings {
		if !validLogicalProjectName(m.Name) || !physical[m.SourceProject] || m.Team == "" || m.DisplayName == "" || names[m.Name] {
			return fmt.Errorf("invalid or duplicate logical project %q", m.Name)
		}
		key := [2]string{m.SourceProject, m.SourceApp}
		if _, ok := tuples[key]; ok {
			return fmt.Errorf("duplicate mapping for %s/%s", m.SourceProject, m.SourceApp)
		}
		if m.SourceApp == "" {
			if m.Name != m.SourceProject {
				return fmt.Errorf("source project identity must be preserved")
			}
		} else if physical[m.Name] {
			return fmt.Errorf("logical project %q collides with existing project", m.Name)
		}
		names[m.Name] = true
		tuples[key] = m
	}
	for _, m := range p.Mappings {
		if parent, ok := tuples[[2]string{m.SourceProject, ""}]; !ok || parent.Team != m.Team {
			return fmt.Errorf("logical project %q lacks matching source project team", m.Name)
		}
	}
	ids := map[string]bool{}
	for _, s := range p.Services {
		parent, ok := tuples[[2]string{s.SourceProject, ""}]
		child, mapped := tuples[[2]string{s.SourceProject, s.SourceApp}]
		if mapped {
			parent = child
		}
		if !ok || s.SourceApp == "" || s.ID != stableID(s.SourceProject, s.SourceApp, s.Component) || ids[s.ID] || s.Project != parent.Name || mapped != (s.Component != "") {
			return fmt.Errorf("invalid or conflicting service mapping %q", s.ID)
		}
		ids[s.ID] = true
	}
	return nil
}

func parseProjectMappings(cm *corev1.ConfigMap) (ProjectMappingPlan, error) {
	var plan ProjectMappingPlan
	if cm.Name != ProjectMappingsConfigMap || cm.Immutable == nil || !*cm.Immutable {
		return plan, fmt.Errorf("invalid project mapping ConfigMap")
	}
	d := json.NewDecoder(bytes.NewBufferString(cm.Data[projectMappingsKey]))
	d.DisallowUnknownFields()
	if err := d.Decode(&plan); err != nil || d.Decode(new(any)) != io.EOF {
		return plan, fmt.Errorf("invalid project mapping record")
	}
	if err := validateProjectMappingPlan(plan); err != nil {
		return plan, err
	}
	if plan.Generation == "" || mappingGeneration(plan) != plan.Generation {
		return plan, fmt.Errorf("invalid project mapping generation")
	}
	return plan, nil
}

// ApplyProjectMappings recomputes the reviewed plan before a create-only,
// atomic write. No legacy records, RBAC grants or deployment paths are changed.
func ApplyProjectMappings(ctx context.Context, client kubernetes.Interface, input ProjectMappingInput, generation string) (ProjectMappingPlan, error) {
	plan, err := PlanProjectMappings(ctx, project.NewK8sStore(client), kube.NewK8sAppStore(client), rbac.NewK8sOrgProvider(client, nil), input)
	if err != nil {
		return plan, err
	}
	if generation == "" || plan.Generation != generation {
		return plan, fmt.Errorf("inventory changed; review a new project mapping plan")
	}
	cms := client.CoreV1().ConfigMaps(project.Namespace)
	raw, err := json.Marshal(plan)
	if err != nil {
		return plan, err
	}
	immutable := true
	_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: ProjectMappingsConfigMap, Namespace: project.Namespace, Labels: map[string]string{"suparship.io/type": "project-mappings"}}, Immutable: &immutable, Data: map[string]string{projectMappingsKey: string(raw)}}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		current, getErr := cms.Get(ctx, ProjectMappingsConfigMap, metav1.GetOptions{})
		if getErr != nil {
			return plan, getErr
		}
		existing, parseErr := parseProjectMappings(current)
		if parseErr != nil {
			return plan, parseErr
		}
		if existing.Generation != generation {
			return plan, fmt.Errorf("another project mapping generation exists; roll it back explicitly")
		}
		return existing, nil
	}
	return plan, err
}

// ReadProjectMappings returns the immutable logical identity records. Runtime
// callers continue to authorize and resolve the physical source coordinates.
func ReadProjectMappings(ctx context.Context, client dynamic.Interface) ([]ProjectMapping, error) {
	if client == nil {
		return nil, nil
	}
	cm, err := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(project.Namespace).Get(ctx, ProjectMappingsConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var typed corev1.ConfigMap
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(cm.Object, &typed); err != nil {
		return nil, err
	}
	plan, err := parseProjectMappings(&typed)
	if err != nil {
		return nil, err
	}
	return plan.Mappings, nil
}

func ProjectMappingStatus(ctx context.Context, client kubernetes.Interface) (*ProjectMappingPlan, error) {
	cm, err := client.CoreV1().ConfigMaps(project.Namespace).Get(ctx, ProjectMappingsConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	plan, err := parseProjectMappings(cm)
	return &plan, err
}

func RollbackProjectMappings(ctx context.Context, client kubernetes.Interface, generation string) error {
	if strings.TrimSpace(generation) == "" {
		return fmt.Errorf("explicit project mapping generation is required")
	}
	cms := client.CoreV1().ConfigMaps(project.Namespace)
	cm, err := cms.Get(ctx, ProjectMappingsConfigMap, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	plan, err := parseProjectMappings(cm)
	if err != nil {
		return err
	}
	if plan.Generation != generation {
		return fmt.Errorf("project mapping generation differs")
	}
	return cms.Delete(ctx, ProjectMappingsConfigMap, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &cm.UID, ResourceVersion: &cm.ResourceVersion}})
}
