package servicemigration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/preview"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/projectrelease"
	corev1 "k8s.io/api/core/v1"
)

// inventoryFromConfigMaps resolves the immutable logical mapping from the same
// resource snapshot as the source inventory. A broad pre-mapping generation
// cannot authorize an operation after partitioning.
func inventoryFromConfigMaps(name string, cms []corev1.ConfigMap) (*Snapshot, error) {
	var mappingCM *corev1.ConfigMap
	var mappingPlan ProjectMappingPlan
	for i := range cms {
		if cms[i].Name == ProjectMappingsConfigMap {
			var err error
			mappingCM = &cms[i]
			mappingPlan, err = parseProjectMappings(mappingCM)
			if err != nil {
				return nil, err
			}
			break
		}
	}
	var mapping *ProjectMapping
	for i := range mappingPlan.Mappings {
		if mappingPlan.Mappings[i].Name == name {
			mapping = &mappingPlan.Mappings[i]
			break
		}
	}
	if mapping == nil {
		return Convert(name, projectSources(name, cms))
	}
	if mapping.SourceApp != "" {
		for _, cm := range cms {
			if cm.Name == project.ConfigMapPrefix+name {
				return nil, fmt.Errorf("logical project %q collides with a physical project", name)
			}
		}
	}
	children := map[string]bool{}
	for _, child := range mappingPlan.Mappings {
		if child.SourceProject == mapping.SourceProject && child.SourceApp != "" {
			children[child.SourceApp] = true
		}
	}
	include := func(app string) bool {
		if mapping.SourceApp != "" {
			return app == mapping.SourceApp
		}
		return !children[app]
	}
	selected := []corev1.ConfigMap{}
	apps := map[string]domain.App{}
	var originalTopology *domain.App
	for _, cm := range projectSources(mapping.SourceProject, cms) {
		var appName string
		switch cm.Labels["suparship.io/type"] {
		case "app":
			var app domain.App
			if json.Unmarshal([]byte(cm.Data["app.json"]), &app) != nil {
				return nil, fmt.Errorf("invalid source app %q", cm.Name)
			}
			appName = app.Name
			if include(appName) {
				apps[appName] = app
				if mapping.SourceApp == appName {
					topology, topologyErr := kube.MappedServiceTopology(&cm)
					if topologyErr != nil {
						return nil, topologyErr
					}
					originalTopology = topology
				}
			}
		case "app-environment":
			var env domain.AppEnvironment
			if json.Unmarshal([]byte(cm.Data["env.json"]), &env) != nil {
				return nil, fmt.Errorf("invalid source environment %q", cm.Name)
			}
			appName = env.AppName
		case "change-review":
			var review changerequest.Request
			if json.Unmarshal([]byte(cm.Data["request.json"]), &review) != nil {
				return nil, fmt.Errorf("invalid review source %q", cm.Name)
			}
			appName = review.Scope.App
		case "preview":
			p, err := preview.Parse([]byte(cm.Data[preview.ConfigMapKey]))
			if err != nil {
				return nil, fmt.Errorf("invalid preview source %q", cm.Name)
			}
			appName = p.Spec.Service
		}
		if appName == "" || include(appName) {
			selected = append(selected, cm)
		}
	}
	if mapping.SourceApp != "" {
		app, exists := apps[mapping.SourceApp]
		if !exists || !app.Spec.IsComposed() {
			return nil, fmt.Errorf("mapped source application %q is missing or no longer composed", mapping.SourceApp)
		}
	}
	snapshot, err := convertProject(mapping.SourceProject, selected, include)
	if err != nil {
		return nil, err
	}
	plan := &snapshot.Plan
	expected := map[string]ProjectMappedService{}
	for _, s := range mappingPlan.Services {
		if s.Project == name {
			expected[s.ID] = s
		}
	}
	identityCatalog := plan.Services
	if originalTopology != nil {
		identityCatalog, err = Catalog(mapping.SourceProject, []*domain.App{originalTopology})
		if err != nil {
			return nil, err
		}
	}
	if len(expected) != len(identityCatalog) {
		return nil, fmt.Errorf("mapped service topology changed; review project mapping")
	}
	for _, s := range identityCatalog {
		e, ok := expected[s.ID]
		if !ok || e.SourceProject != s.Project || e.SourceApp != s.App || e.Component != s.Component || e.Enabled != s.Enabled {
			return nil, fmt.Errorf("mapped service topology changed; review project mapping")
		}
	}
	for i := range plan.Services {
		s := &plan.Services[i]
		if mapping.SourceApp != "" && s.Enabled && !s.Stateful {
			app := apps[s.App]
			for _, c := range app.Spec.Components {
				if c.Name == s.Component {
					if c.Template == nil || c.Template.Name == "" || len(c.Images) != 1 || c.Images[0].TagKey == "" {
						plan.Blockers = append(plan.Blockers, "Independent service requires a chart and one explicit image binding: "+s.ID)
					} else {
						if plan.ImageTagKeys == nil {
							plan.ImageTagKeys = map[string]string{}
						}
						plan.ImageTagKeys[s.ID] = c.Images[0].TagKey
					}
					break
				}
			}
			// Each independently bound stateless component has its own values
			// file. Preflight and the runner enforce this exact layout.
			s.CoupledGroup = ""
		}
	}
	plan.Project = name
	plan.SourceProject = mapping.SourceProject
	plan.SourceApp = mapping.SourceApp
	plan.MappingGeneration = mappingPlan.Generation
	plan.SourceFingerprint = plan.Fingerprint
	plan.RequiredChecks = append(plan.RequiredChecks, "Verify independent stateless bindings against existing values files and retain stateful and disabled workloads outside the release.")
	plan.Sources = append(plan.Sources, Source{mappingCM.Name, string(mappingCM.UID), mappingCM.ResourceVersion})
	sort.Slice(plan.Sources, func(i, j int) bool { return plan.Sources[i].Name < plan.Sources[j].Name })
	sort.Strings(plan.Blockers)
	snapshot.ConfigMaps = append(snapshot.ConfigMaps, *mappingCM)
	sort.Slice(snapshot.ConfigMaps, func(i, j int) bool { return snapshot.ConfigMaps[i].Name < snapshot.ConfigMaps[j].Name })
	payload, _ := json.Marshal([]string{name, mapping.SourceProject, mapping.SourceApp, mappingPlan.Generation, plan.SourceFingerprint, string(mappingCM.UID), mappingCM.ResourceVersion})
	sum := sha256.Sum256(payload)
	plan.Fingerprint = hex.EncodeToString(sum[:])
	return snapshot, nil
}

// DeliveryCatalog retains the existing enabled-service baseline semantics for
// unmapped installations. Logical projects manage only enabled stateless
// services; all other identities remain visible in the inventory.
func DeliveryCatalog(plan Plan) []ServiceMapping {
	out := make([]ServiceMapping, 0, len(plan.Services))
	for _, s := range plan.Services {
		if s.Enabled && (plan.MappingGeneration == "" || !s.Stateful) {
			out = append(out, s)
		}
	}
	return out
}

// ValidateDeliveryBindings validates logical release scope and physical values
// paths against the mapped service identities. The caller must also verify
// the actual blobs and immutable ownership marker at the reviewed Git base.
func ValidateDeliveryBindings(plan Plan, environment string, d projectrelease.Destination) error {
	if plan.MappingGeneration == "" {
		return nil
	}
	services := DeliveryCatalog(plan)
	if len(services) == 0 || len(d.Bindings) != len(services) {
		return fmt.Errorf("bindings must cover the mapped stateless service catalog")
	}
	seen := map[string]bool{}
	for _, s := range services {
		destinationFound := false
		for _, target := range plan.Destinations {
			if target.ServiceID == s.ID && target.Environment == environment {
				destinationFound = true
				break
			}
		}
		if !destinationFound {
			return fmt.Errorf("missing environment %s for service %s", environment, s.ID)
		}
		bindings := d.Bindings[s.ID]
		if len(bindings) == 0 {
			return fmt.Errorf("missing binding for service %s", s.ID)
		}
		for _, b := range bindings {
			if !validAdoptionPath(b.Path) || seen[b.Path] || !mappedValuesPath(plan.LayoutTarget, b.Path, environment, s) {
				return fmt.Errorf("values path is outside mapped physical service %s: %s", s.ID, b.Path)
			}
			key := plan.ImageTagKeys[s.ID]
			if (plan.SourceApp != "" && key == "") || (key != "" && !slices.Equal(b.Tag, strings.Split(key, "."))) {
				return fmt.Errorf("image binding does not match selected chart image tag key for service %s", s.ID)
			}
			seen[b.Path] = true
		}
	}
	if len(d.Groups) > 0 {
		return fmt.Errorf("independent project cannot use broad legacy release groups")
	}
	return nil
}

func mappedValuesPath(target, p, env string, s ServiceMapping) bool {
	if target == "" {
		target = s.App
	}
	parts := strings.Split(p, "/")
	for i := 0; i < len(parts); i++ {
		if (parts[i] != "envs" && parts[i] != "envs-external") || i+1 >= len(parts) || parts[i+1] != env {
			continue
		}
		rest := parts[i+2:]
		if len(rest) >= 2 && rest[0] == "_clusters" && rest[1] != "" {
			rest = rest[2:]
		}
		if s.Component != "" && strings.Join(rest, "/") == target+"/services/"+s.Component+"/values.yaml" {
			return true
		}
		expected := []string{s.Project, s.App}
		if s.Component != "" {
			expected = append(expected, "components", s.Component)
		}
		expected = append(expected, "values.yaml")
		if strings.Join(rest, "/") == strings.Join(expected, "/") {
			return true
		}
	}
	return false
}
