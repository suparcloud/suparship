package product

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/token"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const canonicalKey = "services.v1.json"
const overlayKey = "mapped-service-source.v1.json"
const mirrorHashKey = "suparship.io/service-mirror-sha256"

func hashRaw(raw string) string { sum := sha256.Sum256([]byte(raw)); return hex.EncodeToString(sum[:]) }

type legacyUnit struct {
	APIVersion    string                     `json:"apiVersion"`
	Kind          string                     `json:"kind"`
	SourceProject string                     `json:"sourceProject"`
	SourceApp     string                     `json:"sourceApp"`
	Shared        map[string]json.RawMessage `json:"shared"`
	Services      []struct {
		ID         string                     `json:"id"`
		Name       string                     `json:"name"`
		Spec       json.RawMessage            `json:"spec,omitempty"`
		Standalone map[string]json.RawMessage `json:"standalone,omitempty"`
	} `json:"services"`
	AppliedReviews json.RawMessage `json:"appliedReviews,omitempty"`
	ReviewReceipts json.RawMessage `json:"reviewReceipts,omitempty"`
}

func decodeStrict(raw string, value any) error {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}
func equivalentJSON(a, b []byte) bool {
	var left, right any
	da, db := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	da.UseNumber()
	db.UseNumber()
	return da.Decode(&left) == nil && db.Decode(&right) == nil && reflect.DeepEqual(left, right)
}

// canonicalApp validates canonical IDs and complete mirror equality, including
// fields that the current legacy App type cannot represent (e.g. composed).
func canonicalApp(cm *corev1.ConfigMap, scope string) (*domain.App, bool, error) {
	fail := func(reason string) (*domain.App, bool, error) {
		return nil, false, fmt.Errorf("%s: %s", cm.Name, reason)
	}
	var app domain.App
	raw := cm.Data["app.json"]
	if json.Unmarshal([]byte(raw), &app) != nil || app.ProjectName != scope || app.Name == "" || cm.Name != "suparship-app-"+scope+"-"+app.Name || cm.Labels["suparship.io/project"] != scope || cm.Labels["suparship.io/type"] != "app" || (cm.Labels["suparship.io/app"] != "" && cm.Labels["suparship.io/app"] != app.Name) {
		return fail("invalid source App identity")
	}
	app.StoreVersion = cm.ResourceVersion
	var mirror struct {
		Spec struct {
			Composed bool `json:"composed"`
		} `json:"spec"`
	}
	if json.Unmarshal([]byte(raw), &mirror) != nil {
		return fail("invalid App mirror")
	}
	composed := mirror.Spec.Composed || app.Spec.IsComposed()
	if canonical, exists := cm.Data[canonicalKey]; exists {
		if cm.Annotations[mirrorHashKey] != hashRaw(raw) {
			return fail("canonical mirror fingerprint mismatch; reconcile downgraded data before import")
		}
		var unit legacyUnit
		if decodeStrict(canonical, &unit) != nil || unit.APIVersion != "suparship.io/v1alpha1" || unit.Kind != "ServiceUnit" || unit.SourceProject != scope || unit.SourceApp != app.Name || unit.Shared == nil {
			return fail("invalid canonical service unit")
		}
		if _, exists := unit.Shared["components"]; exists {
			return fail("shared App contains embedded service records")
		}
		shared := unit.Shared
		var components []json.RawMessage
		if !composed {
			if len(unit.Services) != 1 {
				return fail("invalid standalone service count")
			}
			service := unit.Services[0]
			if service.ID != LegacyServiceID(scope, app.Name, "") || service.Name != app.Name || service.Standalone == nil {
				return fail("invalid standalone service identity")
			}
			for _, key := range []string{"template", "values", "rawValues", "secretRefs", "images", "envConfig"} {
				delete(shared, key)
			}
			for key, value := range service.Standalone {
				switch key {
				case "template", "values", "rawValues", "secretRefs", "images", "envConfig":
					shared[key] = value
				default:
					return fail("unknown standalone service field")
				}
			}
			if service.Spec != nil {
				components = append(components, service.Spec)
			}
		} else {
			seen := map[string]bool{}
			for _, service := range unit.Services {
				var spec domain.ComponentSpec
				if service.Spec == nil || json.Unmarshal(service.Spec, &spec) != nil || spec.Name == "" || spec.Name != service.Name || service.Standalone != nil || seen[service.Name] || service.ID != LegacyServiceID(scope, app.Name, service.Name) {
					return fail("invalid composed service identity")
				}
				seen[service.Name] = true
				components = append(components, service.Spec)
			}
		}
		if len(components) > 0 {
			encoded, err := json.Marshal(components)
			if err != nil {
				return fail("invalid component data")
			}
			shared["components"] = encoded
		}
		reconstructed := map[string]any{"name": app.Name, "projectName": scope, "spec": shared}
		if unit.AppliedReviews != nil {
			reconstructed["appliedReviews"] = unit.AppliedReviews
		}
		if unit.ReviewReceipts != nil {
			reconstructed["reviewReceipts"] = unit.ReviewReceipts
		}
		encoded, err := json.Marshal(reconstructed)
		if err != nil || !equivalentJSON(encoded, []byte(raw)) {
			return fail("canonical service unit and App mirror disagree")
		}
	}
	if overlay, exists := cm.Data[overlayKey]; exists {
		if _, has := cm.Data[canonicalKey]; !has {
			return fail("overlay has no canonical record")
		}
		var source struct {
			Version              string   `json:"version"`
			ResourceVersion      string   `json:"resourceVersion"`
			Mirror               string   `json:"mirror"`
			Hash                 string   `json:"hash"`
			MappingMirror        string   `json:"mappingMirror"`
			MappingHash          string   `json:"mappingHash"`
			PendingEnrollment    []string `json:"pendingEnrollment"`
			Invalidated          bool     `json:"invalidated"`
			Enrolled             []string `json:"enrolled"`
			EnrollmentGeneration string   `json:"enrollmentGeneration"`
			PreviousPending      []string `json:"previousPending"`
		}
		if json.Unmarshal([]byte(overlay), &source) != nil || source.Version != "suparship.io/v1alpha1" || source.ResourceVersion == "" || hashRaw(source.Mirror) != source.Hash || hashRaw(source.MappingMirror) != source.MappingHash || len(source.PendingEnrollment) > 0 {
			return fail("invalid or pending mapped service overlay")
		}
		for _, original := range []string{source.Mirror, source.MappingMirror} {
			var previous domain.App
			if json.Unmarshal([]byte(original), &previous) != nil || previous.ProjectName != scope || previous.Name != app.Name {
				return fail("invalid overlay source identity")
			}
		}
		if !source.Invalidated {
			var baseline domain.App
			if json.Unmarshal([]byte(source.Mirror), &baseline) != nil || !composed || !validMappedOverlay(&baseline, &app) {
				return fail("mapped service overlay contradicts original deployment")
			}
			eligible := map[string]bool{}
			for _, component := range app.Spec.Components {
				if component.Enabled && !component.Stateful && len(component.Images) == 1 {
					eligible[LegacyServiceID(scope, app.Name, component.Name)] = true
				}
			}
			if len(source.Enrolled) > 0 && source.EnrollmentGeneration == "" {
				return fail("mapped enrollment has no generation")
			}
			for _, id := range source.Enrolled {
				if !eligible[id] {
					return fail("stale mapped enrollment")
				}
				delete(eligible, id)
			}
		}
	}
	app.Spec.BackfillComponentTemplates()
	return &app, composed, nil
}

// TargetProjectAnnotation records the migrated slug independently of the source application.
const TargetProjectAnnotation = "suparship.io/target-project"

// LoadLegacyScope inventories raw records and security metadata before a
// staged import. It does not write Kubernetes resources or transfer authority.
func LoadLegacyScope(ctx context.Context, client kubernetes.Interface, scope string) (LegacyImportInput, error) {
	return loadLegacyScope(ctx, client, scope, true)
}

// LoadLegacyScopeCatalog validates the source inventory without reading token credentials.
func LoadLegacyScopeCatalog(ctx context.Context, client kubernetes.Interface, scope string) (LegacyImportInput, error) {
	return loadLegacyScope(ctx, client, scope, false)
}
func loadLegacyScope(ctx context.Context, client kubernetes.Interface, scope string, includeTokens bool) (LegacyImportInput, error) {
	var input LegacyImportInput
	if err := ValidateSlug(scope); err != nil {
		return input, err
	}
	cms := client.CoreV1().ConfigMaps(project.Namespace)
	orgCM, err := cms.Get(ctx, rbac.ConfigMapName, metav1.GetOptions{})
	if err != nil {
		return input, err
	}
	input.Organization, err = rbac.ParseOrg([]byte(orgCM.Data[rbac.ConfigMapKey]))
	if err != nil {
		return input, fmt.Errorf("invalid organization configuration")
	}
	scopeCM, err := cms.Get(ctx, project.ConfigMapPrefix+scope, metav1.GetOptions{})
	if err != nil {
		return input, err
	}
	source, err := project.Parse([]byte(scopeCM.Data[project.ConfigMapKey]))
	if err != nil || source.Metadata.Name != scope {
		return input, fmt.Errorf("invalid source project %q", scope)
	}
	input.Scopes = []*project.Project{source}
	input.InputVersions = map[string]string{orgCM.Name: orgCM.ResourceVersion, scopeCM.Name: scopeCM.ResourceVersion}
	input.Composed = map[string]bool{}
	input.LegacyEnvironmentSecrets = map[string]map[string][]domain.AppSecretRef{}
	opts := metav1.ListOptions{}
	if !includeTokens {
		opts.LabelSelector = "suparship.io/project=" + scope
	}
	all, err := cms.List(ctx, opts)
	if err != nil {
		return input, err
	}
	apps := map[string]*domain.App{}
	for _, cm := range all.Items {
		if cm.Labels["suparship.io/project"] != scope {
			for _, key := range []string{"app.json", "env.json", "stack.json"} {
				raw, exists := cm.Data[key]
				if !exists {
					continue
				}
				var identity struct {
					ProjectName string `json:"projectName"`
				}
				if json.Unmarshal([]byte(raw), &identity) == nil && identity.ProjectName == scope {
					return input, fmt.Errorf("source record %s has inconsistent scope label", cm.Name)
				}
			}
			continue
		}
		switch cm.Labels["suparship.io/type"] {
		case "app":
			a, composed, err := canonicalApp(&cm, scope)
			if err != nil {
				return input, err
			}
			if apps[a.Name] != nil {
				return input, fmt.Errorf("duplicate source App %q", a.Name)
			}
			if target := cm.Annotations[TargetProjectAnnotation]; target != "" {
				if input.ProjectSlugs == nil {
					input.ProjectSlugs = map[string]string{}
				}
				input.ProjectSlugs[LegacyProjectID(scope, a.Name)] = target
			}
			apps[a.Name] = a
			input.Composed[LegacyProjectID(scope, a.Name)] = composed
			input.InputVersions[cm.Name] = cm.ResourceVersion
		case "app-environment", "appenv":
			var e domain.AppEnvironment
			if json.Unmarshal([]byte(cm.Data["env.json"]), &e) != nil || e.ProjectName != scope || e.AppName == "" || e.EnvName == "" || cm.Name != "suparship-appenv-"+scope+"-"+e.AppName+"-"+e.EnvName {
				return input, fmt.Errorf("invalid App environment in %s", cm.Name)
			}
			input.Environments = append(input.Environments, e)
			input.InputVersions[cm.Name] = cm.ResourceVersion
		case "stack":
			var stack domain.Stack
			if json.Unmarshal([]byte(cm.Data["stack.json"]), &stack) != nil || stack.ProjectName != scope || stack.Name == "" || cm.Name != "suparship-stack-"+scope+"-"+stack.Name {
				return input, fmt.Errorf("invalid Stack in %s", cm.Name)
			}
			input.Stacks = append(input.Stacks, &stack)
			input.InputVersions[cm.Name] = cm.ResourceVersion
		}
	}
	// Native App records take precedence over legacy-only project.yaml entries.
	// Overlapping legacy declarations must agree on the fields they describe.
	for _, legacy := range source.Spec.Services {
		a := &domain.App{Name: legacy.Name, ProjectName: scope, StoreVersion: scopeCM.ResourceVersion, Spec: domain.AppSpec{Template: domain.AppTemplateRef{Name: legacy.Template.Name, Version: legacy.Template.Version}, Values: legacy.Values, PreviewsEnabled: true, EnvironmentDefaults: map[string]domain.EnvironmentOverride{}}}
		for _, ref := range legacy.SecretRefs {
			a.Spec.SecretRefs = append(a.Spec.SecretRefs, domain.AppSecretRef{Name: ref.Name, SecretRef: ref.SecretRef})
		}
		for env, override := range legacy.EnvironmentOverrides {
			if len(override.SecretRefs) > 0 {
				if apps[legacy.Name] != nil {
					return input, fmt.Errorf("overlapping legacy service %s has environment-specific secret references requiring explicit reconciliation", legacy.Name)
				}
				id := LegacyProjectID(scope, legacy.Name)
				if input.LegacyEnvironmentSecrets[id] == nil {
					input.LegacyEnvironmentSecrets[id] = map[string][]domain.AppSecretRef{}
				}
				for _, ref := range override.SecretRefs {
					input.LegacyEnvironmentSecrets[id][env] = append(input.LegacyEnvironmentSecrets[id][env], domain.AppSecretRef{Name: ref.Name, SecretRef: ref.SecretRef})
				}
			}
			a.Spec.EnvironmentDefaults[env] = domain.EnvironmentOverride{Values: override.Values}
		}
		if current := apps[legacy.Name]; current != nil {
			if current.Spec.Template != a.Spec.Template || !reflect.DeepEqual(current.Spec.Values, a.Spec.Values) || !reflect.DeepEqual(current.Spec.SecretRefs, a.Spec.SecretRefs) {
				return input, fmt.Errorf("legacy service %q contradicts current App", legacy.Name)
			}
			for env, override := range a.Spec.EnvironmentDefaults {
				if !reflect.DeepEqual(current.Spec.EnvironmentDefaults[env].Values, override.Values) {
					return input, fmt.Errorf("legacy service %q contradicts current environment %q", legacy.Name, env)
				}
			}
			continue
		}
		apps[a.Name] = a
	}
	for _, e := range input.Environments {
		if apps[e.AppName] == nil {
			return input, fmt.Errorf("orphan App environment %s/%s", e.AppName, e.EnvName)
		}
	}
	for _, a := range apps {
		input.Apps = append(input.Apps, a)
	}
	sort.Slice(input.Apps, func(i, j int) bool { return input.Apps[i].Name < input.Apps[j].Name })
	// Token hashes remain only in the existing Secret. Receipts describe the
	// allowed descendants of existing scope grants; the importer never grants
	// access to future Projects or creates replacement bearer credentials.
	if !includeTokens {
		return input, nil
	}
	secret, err := client.CoreV1().Secrets(token.SecretNamespace).Get(ctx, token.SecretName, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return input, err
	}
	if err == nil {
		input.InputVersions["secret/"+secret.Name] = secret.ResourceVersion
		for key, raw := range secret.Data {
			var meta token.Metadata
			if json.Unmarshal(raw, &meta) != nil || meta.ID != key || meta.Project == "" || !rbac.IsValidRole(rbac.Role(meta.Role)) {
				return input, fmt.Errorf("invalid legacy token metadata")
			}
			if meta.Project == scope {
				input.Tokens = append(input.Tokens, meta)
			}
		}
	}
	return input, nil
}

// A mapped-service CRUD overlay may change independent configuration and
// membership, but shared settings and surviving bound chart/image identity
// must match the original deployment generation.
func validMappedOverlay(before, after *domain.App) bool {
	before.Spec.BackfillComponentTemplates()
	after.Spec.BackfillComponentTemplates()
	validation := append([]domain.ComponentSpec(nil), after.Spec.Components...)
	for i := range validation {
		if validation[i].Type == "" {
			validation[i].Type = domain.ComponentWeb
		}
	}
	if domain.ValidateComponents(validation) != nil || domain.ValidateEnvComponentEnvVars(validation, after.Spec.EnvironmentDefaults) != nil {
		return false
	}
	if !reflect.DeepEqual(sharedApp(before), sharedApp(after)) {
		return false
	}
	original := map[string]domain.ComponentSpec{}
	for _, c := range before.Spec.Components {
		original[c.Name] = c
	}
	for _, c := range after.Spec.Components {
		if c.Template == nil || c.Template.Name == "" {
			return false
		}
		old, exists := original[c.Name]
		if !exists {
			continue
		}
		if !reflect.DeepEqual(old.Template, c.Template) || !slices.Equal(old.Images, c.Images) || old.Stateful != c.Stateful || !sameBoundImages(old.Values, c.Values, old.Images) {
			return false
		}
		for env, prior := range before.Spec.EnvironmentDefaults {
			next := after.Spec.EnvironmentDefaults[env]
			if prior.TemplateVersions[c.Name] != next.TemplateVersions[c.Name] || !sameBoundImages(prior.ComponentValues[c.Name], next.ComponentValues[c.Name], old.Images) {
				return false
			}
		}
		for env, next := range after.Spec.EnvironmentDefaults {
			if _, exists := before.Spec.EnvironmentDefaults[env]; !exists {
				if next.TemplateVersions[c.Name] != "" || !sameBoundImages(nil, next.ComponentValues[c.Name], old.Images) {
					return false
				}
			}
		}
		delete(original, c.Name)
	}
	for _, next := range after.Spec.EnvironmentDefaults {
		for name := range original {
			if _, exists := next.ComponentValues[name]; exists {
				return false
			}
			if _, exists := next.ComponentEnvVars[name]; exists {
				return false
			}
			if _, exists := next.TemplateVersions[name]; exists {
				return false
			}
		}
	}
	return true
}
func sharedApp(a *domain.App) domain.AppSpec {
	out := a.Spec
	out.Components = nil
	out.Template = domain.AppTemplateRef{}
	out.EnvironmentDefaults = nil
	for env, o := range a.Spec.EnvironmentDefaults {
		o.ComponentValues = nil
		o.ComponentEnvVars = nil
		if pin := o.TemplateVersions[""]; pin != "" {
			o.TemplateVersions = map[string]string{"": pin}
		} else {
			o.TemplateVersions = nil
		}
		raw, _ := json.Marshal(o)
		zero, _ := json.Marshal(domain.EnvironmentOverride{})
		if bytes.Equal(raw, zero) {
			continue
		}
		if out.EnvironmentDefaults == nil {
			out.EnvironmentDefaults = map[string]domain.EnvironmentOverride{}
		}
		out.EnvironmentDefaults[env] = o
	}
	return out
}
func sameBoundImages(before, after map[string]any, bindings []domain.ComponentImage) bool {
	for _, b := range bindings {
		parts := strings.Split(b.TagKey, ".")
		for _, key := range []string{parts[len(parts)-1], "repository", "digest"} {
			path := append(append([]string(nil), parts[:len(parts)-1]...), key)
			if !reflect.DeepEqual(imageValue(before, path), imageValue(after, path)) {
				return false
			}
		}
	}
	return true
}
func imageValue(value any, path []string) any {
	for _, key := range path {
		switch node := value.(type) {
		case map[string]any:
			value = node[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(node) {
				return nil
			}
			value = node[i]
		default:
			return nil
		}
	}
	return value
}
