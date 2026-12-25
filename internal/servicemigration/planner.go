package servicemigration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/preview"
	"github.com/suparcloud/suparship/internal/project"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const Version = "suparship.io/v1alpha1"

type Source struct {
	Name            string `json:"name"`
	UID             string `json:"uid"`
	ResourceVersion string `json:"resourceVersion"`
}

type Destination struct {
	ServiceID             string                `json:"serviceId"`
	Environment           string                `json:"environment"`
	Namespace             string                `json:"namespace,omitempty"`
	TargetClusters        []string              `json:"targetClusters,omitempty"`
	ConfiguredClusterRefs []string              `json:"configuredClusterRefs,omitempty"`
	ClusterOverrides      []string              `json:"clusterOverrides,omitempty"`
	Template              domain.AppTemplateRef `json:"template"`
	PinnedImage           bool                  `json:"pinnedImage"`
	AutoPromote           bool                  `json:"autoPromote"`
	ValidationEnvironment string                `json:"validationEnvironment,omitempty"`
	ImportedUnverified    bool                  `json:"importedUnverified"`
}

// Plan is safe to display: values, environment variables, credentials and
// runtime diagnostics are deliberately absent.
type Plan struct {
	LayoutTarget      string            `json:"-"`
	APIVersion        string            `json:"apiVersion"`
	Project           string            `json:"project"`
	SourceProject     string            `json:"sourceProject,omitempty"`
	SourceApp         string            `json:"sourceApp,omitempty"`
	MappingGeneration string            `json:"mappingGeneration,omitempty"`
	SourceFingerprint string            `json:"sourceFingerprint,omitempty"`
	ImageTagKeys      map[string]string `json:"imageTagKeys,omitempty"`
	Fingerprint       string            `json:"fingerprint"`
	Sources           []Source          `json:"sources"`
	Services          []ServiceMapping  `json:"services"`
	Destinations      []Destination     `json:"destinations"`
	Blockers          []string          `json:"blockers"`
	RequiredChecks    []string          `json:"requiredChecks"`
}

// Snapshot contains sensitive source data and must be treated as a backup.
type Snapshot struct {
	Plan       Plan               `json:"plan"`
	ConfigMaps []corev1.ConfigMap `json:"configMaps"`
}

func Inventory(ctx context.Context, client kubernetes.Interface, name string) (*Snapshot, error) {
	cms, err := client.CoreV1().ConfigMaps(project.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	return inventoryFromConfigMaps(name, cms.Items)
}

func projectSources(name string, cms []corev1.ConfigMap) []corev1.ConfigMap {
	var selected []corev1.ConfigMap
	for _, cm := range cms {
		if cm.Name == project.ConfigMapPrefix+name {
			selected = append(selected, cm)
			continue
		}
		if cm.Labels["suparship.io/type"] == "change-review" {
			// Review records carry a scope label, not a project label.
			var r changerequest.Request
			if json.Unmarshal([]byte(cm.Data["request.json"]), &r) != nil || r.Scope.Project == name {
				selected = append(selected, cm)
			}
			continue
		}
		if cm.Labels["suparship.io/project"] != name {
			continue
		}
		switch cm.Labels["suparship.io/type"] {
		case "app", "app-environment", "stack", "preview":
			selected = append(selected, cm)
		}
	}
	return selected
}

func Convert(name string, cms []corev1.ConfigMap) (*Snapshot, error) {
	return convertProject(name, cms, func(string) bool { return true })
}

func convertProject(name string, cms []corev1.ConfigMap, includeApp func(string) bool) (*Snapshot, error) {
	original := append([]corev1.ConfigMap(nil), cms...)
	sort.Slice(original, func(i, j int) bool { return original[i].Name < original[j].Name })
	cms = append([]corev1.ConfigMap(nil), original...)
	for i := range cms {
		if cms[i].Labels["suparship.io/type"] == "app" {
			normalized, err := kube.CanonicalFingerprintSource(&cms[i])
			if err != nil {
				return nil, err
			}
			cms[i] = *normalized
		}
	}
	plan := Plan{APIVersion: Version, Project: name, Sources: []Source{}, Services: []ServiceMapping{}, Destinations: []Destination{}, Blockers: []string{},
		RequiredChecks: []string{
			"Resolve chart revisions and effective image bindings from Git; import baseline as unverified.",
			"Compare rendered manifests, permissions, secret references and existing Argo ownership.",
			"Confirm controller versions, release discovery, pins, reviews, reservations and pending Promotions.",
			"Freeze and drain legacy writers, verify backup restoration and exclusive new writer authority before cutover.",
		}}
	var p *project.Project
	var apps []*domain.App
	var envs []domain.AppEnvironment
	stacks := map[string]bool{}
	native := map[string]*domain.App{}
	for _, cm := range cms {
		plan.Sources = append(plan.Sources, Source{cm.Name, string(cm.UID), cm.ResourceVersion})
		if cm.Name == project.ConfigMapPrefix+name {
			var err error
			p, err = project.Parse([]byte(cm.Data[project.ConfigMapKey]))
			if err != nil || p.Metadata.Name != name {
				return nil, fmt.Errorf("invalid project source %q", cm.Name)
			}
			continue
		}
		switch cm.Labels["suparship.io/type"] {
		case "app":
			var a domain.App
			if json.Unmarshal([]byte(cm.Data["app.json"]), &a) != nil || a.ProjectName != name || a.Name == "" || native[a.Name] != nil || cm.Name != "suparship-app-"+name+"-"+a.Name {
				return nil, fmt.Errorf("invalid or conflicting app source %q", cm.Name)
			}
			a.Spec.BackfillComponentTemplates()
			apps = append(apps, &a)
			native[a.Name] = &a
		case "app-environment":
			var e domain.AppEnvironment
			if json.Unmarshal([]byte(cm.Data["env.json"]), &e) != nil || e.ProjectName != name || e.AppName == "" || e.EnvName == "" || cm.Name != "suparship-appenv-"+name+"-"+e.AppName+"-"+e.EnvName {
				return nil, fmt.Errorf("invalid environment source %q", cm.Name)
			}
			envs = append(envs, e)
		case "change-review":
			var r changerequest.Request
			if json.Unmarshal([]byte(cm.Data["request.json"]), &r) != nil || r.Scope.Project != name {
				return nil, fmt.Errorf("invalid change review source %q", cm.Name)
			}
			if r.State != "closed" && !(r.State == "merged" && r.Deployment == "healthy") {
				plan.Blockers = append(plan.Blockers, "Active change review "+r.ID)
			}
		case "preview":
			p, err := preview.Parse([]byte(cm.Data[preview.ConfigMapKey]))
			if err != nil || p.Spec.Project != name {
				return nil, fmt.Errorf("invalid legacy preview source %q", cm.Name)
			}
			plan.Blockers = append(plan.Blockers, "Active legacy preview "+p.Metadata.Name)
		case "stack":
			var s domain.Stack
			if json.Unmarshal([]byte(cm.Data["stack.json"]), &s) != nil || s.ProjectName != name || s.Name == "" || stacks[s.Name] {
				return nil, fmt.Errorf("invalid stack source %q", cm.Name)
			}
			stacks[s.Name] = true
		}
	}
	if p == nil {
		return nil, fmt.Errorf("project %q not found", name)
	}
	for _, svc := range p.Spec.Services {
		if !includeApp(svc.Name) {
			continue
		}
		a := legacyApp(name, svc)
		if existing := native[svc.Name]; existing != nil {
			if !legacyMatches(existing, a) || legacyEnvSecrets(svc) {
				plan.Blockers = append(plan.Blockers, "Conflicting legacy and native definition for "+svc.Name)
			}
			continue
		}
		apps = append(apps, a)
		native[a.Name] = a
	}
	mappings, err := Catalog(name, apps)
	if err != nil {
		return nil, err
	}
	plan.Services = mappings
	for _, app := range apps {
		if app.Spec.Stack != "" && !stacks[app.Spec.Stack] {
			plan.Blockers = append(plan.Blockers, "Missing stack for "+app.Name)
		}
	}
	for _, m := range mappings {
		if m.Template.Name == "" {
			plan.Blockers = append(plan.Blockers, "Unresolved template identity for "+m.ID)
		} else if m.Template.Version == "" {
			plan.RequiredChecks = append(plan.RequiredChecks, "Resolve deployed chart revision from Git for "+m.ID)
		}
	}
	for _, env := range envs {
		app := native[env.AppName]
		if app == nil {
			plan.Blockers = append(plan.Blockers, "Orphan environment "+env.AppName+"/"+env.EnvName)
			continue
		}
		if env.EnvType == domain.AppEnvPreview {
			plan.Blockers = append(plan.Blockers, "Active preview "+env.AppName+"/"+env.EnvName)
		}
	}
	// Record configured destinations even where no environment instance exists.
	for _, app := range apps {
		targets := map[string]domain.AppEnvironment{}
		for _, env := range p.Spec.Environments {
			targets[env.Name] = domain.AppEnvironment{EnvName: env.Name}
		}
		for env := range app.Spec.EnvironmentDefaults {
			if env != domain.PreviewOverrideKey {
				targets[env] = domain.AppEnvironment{EnvName: env}
			}
		}
		for _, env := range envs {
			if env.AppName == app.Name && env.EnvType != domain.AppEnvPreview {
				targets[env.EnvName] = env
			}
		}
		for name, env := range targets {
			o := app.Spec.EnvironmentDefaults[name]
			scoped := domain.AppForEnvTemplateVersions(app, name)
			scopedMappings, err := Catalog(plan.Project, []*domain.App{scoped})
			if err != nil {
				return nil, err
			}
			for _, m := range scopedMappings {
				d := Destination{ServiceID: m.ID, Environment: name, Namespace: env.Namespace,
					TargetClusters: append([]string(nil), o.TargetClusters...), Template: m.Template,
					PinnedImage: o.PinnedImageTag != "" || o.PinnedFrom != "", AutoPromote: app.Spec.CD.AutoPromote,
					ValidationEnvironment: app.Spec.CD.ReleaseValidationEnvironment, ImportedUnverified: true}
				if len(d.TargetClusters) == 0 {
					for _, pe := range p.Spec.Environments {
						if pe.Name == name {
							d.ConfiguredClusterRefs = append([]string(nil), pe.ClusterRefs...)
						}
					}
				}
				for c := range o.ClusterOverrides {
					d.ClusterOverrides = append(d.ClusterOverrides, c)
				}
				sort.Strings(d.ClusterOverrides)
				plan.Destinations = append(plan.Destinations, d)
			}
		}
	}
	sort.Strings(plan.Blockers)
	sort.Slice(plan.Destinations, func(i, j int) bool {
		a, b := plan.Destinations[i], plan.Destinations[j]
		if a.ServiceID == b.ServiceID {
			return a.Environment < b.Environment
		}
		return a.ServiceID < b.ServiceID
	})
	// Hash only source identity and data, excluding volatile metadata such as
	// managedFields. Never serialize the source data into the redacted report.
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for _, cm := range cms {
		if err := encoder.Encode([]any{cm.Name, cm.UID, cm.ResourceVersion, cm.Data, cm.BinaryData}); err != nil {
			return nil, err
		}
	}
	plan.Fingerprint = hex.EncodeToString(hash.Sum(nil))
	return &Snapshot{Plan: plan, ConfigMaps: original}, nil
}

func legacyApp(name string, svc project.Service) *domain.App {
	a := &domain.App{Name: svc.Name, ProjectName: name, Spec: domain.AppSpec{
		Template: domain.AppTemplateRef{Name: svc.Template.Name, Version: svc.Template.Version}, Values: svc.Values,
	}}
	for _, s := range svc.SecretRefs {
		a.Spec.SecretRefs = append(a.Spec.SecretRefs, domain.AppSecretRef{Name: s.Name, SecretRef: s.SecretRef})
	}
	if len(svc.EnvironmentOverrides) > 0 {
		a.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{}
	}
	for env, o := range svc.EnvironmentOverrides {
		override := domain.EnvironmentOverride{Values: o.Values}
		// Legacy per-env secret references remain in the project source.
		a.Spec.EnvironmentDefaults[env] = override
	}
	return a
}

func legacyMatches(a, b *domain.App) bool {
	return !a.Spec.IsComposed() && a.Spec.Template == b.Spec.Template && reflect.DeepEqual(a.Spec.Values, b.Spec.Values) &&
		reflect.DeepEqual(a.Spec.SecretRefs, b.Spec.SecretRefs) && reflect.DeepEqual(a.Spec.EnvironmentDefaults, b.Spec.EnvironmentDefaults)
}

func legacyEnvSecrets(s project.Service) bool {
	for _, o := range s.EnvironmentOverrides {
		if len(o.SecretRefs) > 0 {
			return true
		}
	}
	return false
}

// IncludeLegacyServices projects pre-App records into the same catalog as native
// workloads. Native records win on reads. Import still checks conflicting data.
func IncludeLegacyServices(name string, apps []*domain.App, entries []project.Service) []*domain.App {
	out := append([]*domain.App(nil), apps...)
	native := make(map[string]bool, len(apps))
	for _, app := range apps {
		if app != nil {
			native[app.Name] = true
		}
	}
	for _, entry := range entries {
		if !native[entry.Name] {
			out = append(out, legacyApp(name, entry))
		}
	}
	return out
}
