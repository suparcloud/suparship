package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const mappedServiceSourceKey = "mapped-service-source.v1.json"

type mappedServiceRollbackKey struct{}

// WithMappedServiceRollback marks restoration of a failed scoped publication.
// It restores the immediately preceding enrollment state instead of treating
// the restored service as a new enrollment request.
func WithMappedServiceRollback(ctx context.Context) context.Context {
	return context.WithValue(ctx, mappedServiceRollbackKey{}, true)
}

type mappedServiceSource struct {
	Version              string   `json:"version"`
	ResourceVersion      string   `json:"resourceVersion"`
	Mirror               string   `json:"mirror"`
	Hash                 string   `json:"hash"`
	MappingMirror        string   `json:"mappingMirror"`
	MappingHash          string   `json:"mappingHash"`
	Invalidated          bool     `json:"invalidated,omitempty"`
	EnrollmentGeneration string   `json:"enrollmentGeneration,omitempty"`
	Enrolled             []string `json:"enrolled,omitempty"`
	PendingEnrollment    []string `json:"pendingEnrollment,omitempty"`
	PreviousMirrorHash   string   `json:"previousMirrorHash,omitempty"`
	PreviousEnrolled     []string `json:"previousEnrolled,omitempty"`
	PreviousPending      []string `json:"previousPending,omitempty"`
}

// SaveMappedServiceChange updates one composed deployment atomically while
// retaining its pre-CRUD inventory source for adopted release validation.
// Ordinary app writes deliberately discard this source.
func (s *K8sAppStore) SaveMappedServiceChange(ctx context.Context, before, after *domain.App) error {
	if before == nil || after == nil {
		return fmt.Errorf("before and after service definitions are required")
	}
	after.Spec.Composed = true
	after.Spec.SyncPrimaryTemplate()
	if err := validateMappedServiceOverlay(before, after); err != nil {
		return err
	}
	name := appConfigMapName(before.ProjectName, before.Name)
	cms := s.client.CoreV1().ConfigMaps(project.Namespace)
	cm, err := cms.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	persisted, err := parseAppConfigMap(cm)
	if err != nil {
		return err
	}
	if before.StoreVersion != cm.ResourceVersion || !semanticAppEqual(persisted, before) {
		return apierrors.NewConflict(corev1.Resource("configmaps"), name, fmt.Errorf("service definition changed; reload and retry"))
	}
	baseline, generation, err := s.mappedDeliverySource(ctx, cm, before)
	if err != nil {
		return err
	}
	var original domain.App
	if err := json.Unmarshal([]byte(baseline.Data[appConfigMapKey]), &original); err != nil {
		return err
	}
	original.Spec.BackfillComponentTemplates()
	if err := validateMappedServiceOverlay(&original, after); err != nil {
		return err
	}
	mirror, err := json.Marshal(after)
	if err != nil {
		return err
	}
	canonical, err := encodeServiceUnit(after)
	if err != nil {
		return err
	}
	overlay := mappedServiceSource{Version: domain.ServiceStorageVersion, ResourceVersion: baseline.ResourceVersion, Mirror: baseline.Data[appConfigMapKey], Hash: appMirrorHash(baseline.Data[appConfigMapKey]), MappingMirror: baseline.Data[appConfigMapKey], MappingHash: appMirrorHash(baseline.Data[appConfigMapKey])}
	previous, err := readMappedServiceSource(cm)
	if err != nil {
		return err
	}
	if previous != nil {
		overlay.MappingMirror, overlay.MappingHash = previous.MappingMirror, previous.MappingHash
	}
	if err := overlay.setEnrollment(previous, generation, before, after, ctx.Value(mappedServiceRollbackKey{}) != nil); err != nil {
		return err
	}
	raw, err := json.Marshal(overlay)
	if err != nil {
		return err
	}
	cm.Data[appConfigMapKey] = string(mirror)
	cm.Data[CanonicalServicesKey] = canonical
	cm.Data[mappedServiceSourceKey] = string(raw)
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	cm.Annotations[canonicalMirrorHash] = appMirrorHash(string(mirror))
	delete(cm.Annotations, canonicalSourceVersion)
	updated, err := cms.Update(ctx, cm, metav1.UpdateOptions{})
	if err != nil {
		return err
	}
	after.StoreVersion = updated.ResourceVersion
	return nil
}

// MappedServiceBaseline returns the original physical inventory record and
// current deployment view only when the persisted overlay is valid. The
// original mirror is used to authenticate an imported release generation.
func MappedServiceBaseline(cm *corev1.ConfigMap) (*corev1.ConfigMap, *domain.App, error) {
	source, err := readMappedServiceSource(cm)
	if err != nil {
		return nil, nil, err
	}
	if source == nil || source.Invalidated {
		return nil, nil, nil
	}
	if _, current, err := ReadServiceUnit(cm); err != nil || !current {
		return nil, nil, fmt.Errorf("mapped service overlay has no current canonical record")
	}
	var original domain.App
	if json.Unmarshal([]byte(source.Mirror), &original) != nil {
		return nil, nil, fmt.Errorf("invalid original service snapshot")
	}
	baselineUnit, err := encodeServiceUnit(&original)
	if err != nil {
		return nil, nil, err
	}
	original.Spec.BackfillComponentTemplates()
	current, err := parseAppConfigMap(cm)
	if err != nil {
		return nil, nil, err
	}
	if err := validateMappedServiceOverlay(&original, current); err != nil {
		return nil, nil, err
	}
	baseline := cm.DeepCopy()
	// Preserve the older mapping anchor when the release was imported after
	// pre-adoption CRUD. Fingerprint normalization removes both sidecars.
	anchor := *source
	anchor.Invalidated = true
	anchorRaw, err := json.Marshal(anchor)
	if err != nil {
		return nil, nil, err
	}
	baseline.Data[CanonicalServicesKey] = baselineUnit
	baseline.Data[mappedServiceSourceKey] = string(anchorRaw)
	baseline.Data[appConfigMapKey] = source.Mirror
	baseline.ResourceVersion = source.ResourceVersion
	baseline.Annotations[canonicalMirrorHash] = source.Hash
	delete(baseline.Annotations, canonicalSourceVersion)
	return baseline, current, nil
}

func validateMappedServiceOverlay(before, after *domain.App) error {
	if before == nil || after == nil || !before.Spec.IsComposed() || !after.Spec.IsComposed() || before.Name != after.Name || before.ProjectName != after.ProjectName {
		return fmt.Errorf("mapped service change must preserve composed deployment identity")
	}
	validationComponents := append([]domain.ComponentSpec(nil), after.Spec.Components...)
	for i := range validationComponents {
		if validationComponents[i].Type == "" {
			validationComponents[i].Type = domain.ComponentWeb
		}
	}
	if err := domain.ValidateComponents(validationComponents); err != nil {
		return err
	}
	if err := domain.ValidateEnvComponentEnvVars(validationComponents, after.Spec.EnvironmentDefaults); err != nil {
		return err
	}
	if !semanticAppEqual(sharedServiceConfig(before), sharedServiceConfig(after)) {
		return fmt.Errorf("mapped service change cannot modify shared deployment configuration")
	}
	beforeComponents := map[string]domain.ComponentSpec{}
	afterComponents := map[string]bool{}
	for _, c := range after.Spec.Components {
		afterComponents[c.Name] = true
	}
	for _, c := range before.Spec.Components {
		beforeComponents[c.Name] = c
	}
	for env, ov := range after.Spec.EnvironmentDefaults {
		for name := range ov.ComponentValues {
			if _, removed := beforeComponents[name]; removed && !afterComponents[name] {
				return fmt.Errorf("remove deleted service value overrides in %q", env)
			}
		}
		for name := range ov.TemplateVersions {
			if _, removed := beforeComponents[name]; removed && !afterComponents[name] {
				return fmt.Errorf("remove deleted service chart pins in %q", env)
			}
		}
	}
	for _, c := range after.Spec.Components {
		if c.Template == nil || c.Template.Name == "" {
			return fmt.Errorf("mapped service %q requires its own template", c.Name)
		}
		old, exists := beforeComponents[c.Name]
		if !exists {
			continue
		}
		if !reflect.DeepEqual(old.Template, c.Template) || !slices.Equal(old.Images, c.Images) || old.Stateful != c.Stateful || !sameServiceImages(old.Values, c.Values, old.Images) {
			return fmt.Errorf("mapped service change cannot alter chart or image identity for %q", c.Name)
		}
		for env, prior := range before.Spec.EnvironmentDefaults {
			next := after.Spec.EnvironmentDefaults[env]
			if prior.TemplateVersions[c.Name] != next.TemplateVersions[c.Name] || !sameServiceImages(prior.ComponentValues[c.Name], next.ComponentValues[c.Name], old.Images) {
				return fmt.Errorf("mapped service change cannot alter environment image or chart identity for %q", c.Name)
			}
		}
		for env, next := range after.Spec.EnvironmentDefaults {
			if _, exists := before.Spec.EnvironmentDefaults[env]; exists {
				continue
			}
			if next.TemplateVersions[c.Name] != "" || !sameServiceImages(nil, next.ComponentValues[c.Name], old.Images) {
				return fmt.Errorf("mapped service change cannot add environment image or chart identity for %q", c.Name)
			}
		}
	}
	return nil
}

func sharedServiceConfig(a *domain.App) *domain.App {
	out := *a
	out.Spec.Components = nil
	out.Spec.Template = domain.AppTemplateRef{}
	out.Spec.Composed = false
	out.Spec.EnvironmentDefaults = nil
	zero, _ := json.Marshal(domain.EnvironmentOverride{})
	for env, o := range a.Spec.EnvironmentDefaults {
		o.ComponentValues = nil
		o.ComponentEnvVars = nil
		if version := o.TemplateVersions[""]; version != "" {
			o.TemplateVersions = map[string]string{"": version}
		} else {
			o.TemplateVersions = nil
		}
		raw, _ := json.Marshal(o)
		if string(raw) == string(zero) {
			continue
		}
		if out.Spec.EnvironmentDefaults == nil {
			out.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{}
		}
		out.Spec.EnvironmentDefaults[env] = o
	}
	return &out
}

func sameServiceImages(before, after map[string]any, bindings []domain.ComponentImage) bool {
	// The independent writer can edit unbound images. Only configured
	// delivery image keys and their repository/digest are protected.
	for _, b := range bindings {
		parts := strings.Split(b.TagKey, ".")
		for _, key := range []string{parts[len(parts)-1], "repository", "digest"} {
			keys := append(append([]string{}, parts[:len(parts)-1]...), key)
			if !reflect.DeepEqual(valueAtPath(before, keys), valueAtPath(after, keys)) {
				return false
			}
		}
	}
	return true
}

func valueAtPath(raw any, keys []string) any {
	for _, key := range keys {
		switch v := raw.(type) {
		case map[string]any:
			raw = v[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) {
				return nil
			}
			raw = v[i]
		default:
			return nil
		}
	}
	return raw
}

func readMappedServiceSource(cm *corev1.ConfigMap) (*mappedServiceSource, error) {
	raw, ok := cm.Data[mappedServiceSourceKey]
	if !ok {
		return nil, nil
	}
	var source mappedServiceSource
	if json.Unmarshal([]byte(raw), &source) != nil || source.Version != domain.ServiceStorageVersion || appMirrorHash(source.Mirror) != source.Hash || appMirrorHash(source.MappingMirror) != source.MappingHash {
		return nil, fmt.Errorf("invalid mapped service source snapshot")
	}
	var topology domain.App
	if json.Unmarshal([]byte(source.MappingMirror), &topology) != nil || appConfigMapName(topology.ProjectName, topology.Name) != cm.Name || !topology.Spec.IsComposed() {
		return nil, fmt.Errorf("invalid mapped service topology snapshot")
	}
	return &source, nil
}

// MappedServiceTopology returns the original mapped membership anchor. This
// survives ordinary configuration writes so the next delivery plan can review
// a changed topology even after its old delivery generation is invalidated.
func MappedServiceTopology(cm *corev1.ConfigMap) (*domain.App, error) {
	source, err := readMappedServiceSource(cm)
	if err != nil || source == nil {
		return nil, err
	}
	if _, current, err := ReadServiceUnit(cm); err != nil || !current {
		return nil, fmt.Errorf("mapped service topology has no current canonical record")
	}
	var topology domain.App
	if err := json.Unmarshal([]byte(source.MappingMirror), &topology); err != nil {
		return nil, err
	}
	return &topology, nil
}

func invalidateMappedServiceSource(cm *corev1.ConfigMap) (string, error) {
	source, err := readMappedServiceSource(cm)
	if err != nil || source == nil {
		return "", err
	}
	source.Invalidated = true
	source.EnrollmentGeneration = ""
	source.Enrolled = nil
	source.PendingEnrollment = nil
	source.PreviousEnrolled = nil
	source.PreviousPending = nil
	source.PreviousMirrorHash = ""
	raw, err := json.Marshal(source)
	return string(raw), err
}

// Select the original snapshot for the active shadow generation. Before a
// shadow exists, each independent change takes a fresh delivery baseline,
// while the original identity topology remains anchored separately.
func (s *K8sAppStore) mappedDeliverySource(ctx context.Context, cm *corev1.ConfigMap, app *domain.App) (*corev1.ConfigMap, string, error) {
	current, err := CanonicalFingerprintSource(cm)
	if err != nil {
		return nil, "", err
	}
	baseline, _, err := MappedServiceBaseline(cm)
	if err != nil {
		return nil, "", err
	}
	records, err := s.client.CoreV1().ConfigMaps(project.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "suparship.io/type=project-service-migration"})
	if err != nil {
		return nil, "", err
	}
	var expected *string
	var generation string
	for _, record := range records.Items {
		var r struct {
			State      string `json:"state"`
			Generation string `json:"generation"`
			Plan       struct {
				Fingerprint   string                                        `json:"fingerprint"`
				SourceProject string                                        `json:"sourceProject"`
				SourceApp     string                                        `json:"sourceApp"`
				Sources       []struct{ Name, UID, ResourceVersion string } `json:"sources"`
			} `json:"plan"`
		}
		if json.Unmarshal([]byte(record.Data["migration.json"]), &r) != nil {
			return nil, "", fmt.Errorf("invalid migration checkpoint")
		}
		if r.State != "shadow" || r.Plan.SourceProject != app.ProjectName || r.Plan.SourceApp != app.Name {
			continue
		}
		for _, source := range r.Plan.Sources {
			if source.Name != cm.Name || source.UID != string(cm.UID) {
				continue
			}
			if expected != nil {
				return nil, "", fmt.Errorf("multiple delivery checkpoints reference the source")
			}
			if r.Generation == "" || r.Generation != r.Plan.Fingerprint || record.Immutable == nil || !*record.Immutable {
				return nil, "", fmt.Errorf("invalid service migration generation")
			}
			version := source.ResourceVersion
			expected = &version
			generation = r.Generation
		}
	}
	if expected == nil {
		return current, "", nil
	}
	if baseline != nil && baseline.ResourceVersion == *expected {
		return baseline, generation, nil
	}
	if current.ResourceVersion == *expected {
		return current, generation, nil
	}
	// A genuine non-CRUD write already invalidated the prior generation. Keep
	// the new source as baseline; the previous checkpoint cannot be revived.
	return current, "", nil
}

// EligibleMappedEnrollment is the storage-side eligibility predicate for a
// newly created independent service. The publisher separately verifies its
// chart render, immutable artifact and exact destination ownership.
var immutableEnrollmentTag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}@sha256:[a-f0-9]{64}$`)

func EligibleMappedEnrollment(c domain.ComponentSpec) bool {
	if !c.Enabled || c.Stateful || (c.Type != domain.ComponentWeb && c.Type != domain.ComponentWorker) || c.Template == nil || c.Template.Name == "" || c.Template.Version == "" || len(c.Images) != 1 || c.Images[0].TagKey == "" {
		return false
	}
	keys := strings.Split(c.Images[0].TagKey, ".")
	tag, _ := valueAtPath(c.Values, keys).(string)
	repo, _ := valueAtPath(c.Values, append(append([]string{}, keys[:len(keys)-1]...), "repository")).(string)
	return repo != "" && immutableEnrollmentTag.MatchString(tag) && (c.Images[0].Repository == "" || c.Images[0].Repository == repo)
}

func mappedAppStateHash(a *domain.App) string {
	copy := *a
	copy.Spec.Composed = true
	copy.Spec.SyncPrimaryTemplate()
	raw, _ := json.Marshal(&copy)
	return appMirrorHash(string(raw))
}

func eligibleMappedIDs(a *domain.App) map[string]bool {
	ids := map[string]bool{}
	for _, c := range a.Spec.Components {
		if EligibleMappedEnrollment(c) {
			ids[domain.StableServiceID(a.ProjectName, a.Name, c.Name)] = true
		}
	}
	return ids
}

func keepEligible(ids []string, eligible map[string]bool) []string {
	var out []string
	for _, id := range ids {
		if eligible[id] && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func (source *mappedServiceSource) setEnrollment(previous *mappedServiceSource, generation string, before, after *domain.App, rollback bool) error {
	if generation == "" {
		return nil
	}
	source.EnrollmentGeneration = generation
	source.PreviousMirrorHash = mappedAppStateHash(before)
	eligible := eligibleMappedIDs(after)
	if previous != nil && previous.EnrollmentGeneration == generation && !previous.Invalidated {
		source.PreviousEnrolled = slices.Clone(previous.Enrolled)
		source.PreviousPending = slices.Clone(previous.PendingEnrollment)
		// An exact rollback (including failed deletion) restores the preceding
		// membership. It must not infer a new enrollment from a restored row.
		if rollback {
			if previous.PreviousMirrorHash == "" || previous.PreviousMirrorHash != mappedAppStateHash(after) {
				return fmt.Errorf("service enrollment rollback does not match predecessor")
			}
			source.Enrolled = keepEligible(previous.PreviousEnrolled, eligible)
			source.PendingEnrollment = keepEligible(previous.PreviousPending, eligible)
			return nil
		}
		source.Enrolled = keepEligible(previous.Enrolled, eligible)
		source.PendingEnrollment = keepEligible(previous.PendingEnrollment, eligible)
	}
	if rollback {
		return fmt.Errorf("service enrollment rollback has no matching predecessor")
	}
	existing := map[string]bool{}
	for _, c := range before.Spec.Components {
		existing[domain.StableServiceID(before.ProjectName, before.Name, c.Name)] = true
	}
	for _, c := range after.Spec.Components {
		id := domain.StableServiceID(after.ProjectName, after.Name, c.Name)
		if !existing[id] && eligible[id] && !slices.Contains(source.Enrolled, id) && !slices.Contains(source.PendingEnrollment, id) {
			source.PendingEnrollment = append(source.PendingEnrollment, id)
		}
	}
	slices.Sort(source.Enrolled)
	slices.Sort(source.PendingEnrollment)
	return nil
}

// FinalizeMappedServiceEnrollment grants storage-level delivery membership
// only after publication succeeded. Its CAS binds finalization to the exact
// saved service configuration. Unpublished pending rows never enter LoadShadow.
func (s *K8sAppStore) FinalizeMappedServiceEnrollment(ctx context.Context, after *domain.App, name string) error {
	if after == nil || name == "" {
		return fmt.Errorf("service enrollment identity required")
	}
	cms := s.client.CoreV1().ConfigMaps(project.Namespace)
	cm, err := cms.Get(ctx, appConfigMapName(after.ProjectName, after.Name), metav1.GetOptions{})
	if err != nil {
		return err
	}
	persisted, err := parseAppConfigMap(cm)
	if err != nil {
		return err
	}
	if after.StoreVersion != cm.ResourceVersion || !semanticAppEqual(after, persisted) {
		return apierrors.NewConflict(corev1.Resource("configmaps"), cm.Name, fmt.Errorf("service changed before enrollment finalization"))
	}
	source, err := readMappedServiceSource(cm)
	if err != nil {
		return err
	}
	if source == nil || source.Invalidated {
		return fmt.Errorf("service enrollment source unavailable")
	}
	id := domain.StableServiceID(after.ProjectName, after.Name, name)
	_, generation, err := s.mappedDeliverySource(ctx, cm, after)
	if err != nil {
		return err
	}
	if generation == "" || generation != source.EnrollmentGeneration || !eligibleMappedIDs(after)[id] {
		return fmt.Errorf("service enrollment generation or eligibility changed")
	}
	if slices.Contains(source.Enrolled, id) {
		return nil
	}
	if !slices.Contains(source.PendingEnrollment, id) {
		return fmt.Errorf("service has no pending delivery enrollment")
	}
	source.PendingEnrollment = slices.DeleteFunc(source.PendingEnrollment, func(pending string) bool { return pending == id })
	source.Enrolled = append(source.Enrolled, id)
	slices.Sort(source.Enrolled)
	raw, err := json.Marshal(source)
	if err != nil {
		return err
	}
	cm.Data[mappedServiceSourceKey] = string(raw)
	updated, err := cms.Update(ctx, cm, metav1.UpdateOptions{})
	if err != nil {
		return err
	}
	after.StoreVersion = updated.ResourceVersion
	return nil
}

// MappedServiceEnrollmentState returns finalized and pending identities
// bound to the requested generation and eligible in current storage.
func MappedServiceEnrollmentState(cm *corev1.ConfigMap, generation string) ([]string, []string, error) {
	source, err := readMappedServiceSource(cm)
	if err != nil || source == nil {
		return nil, nil, err
	}
	if source.Invalidated || source.EnrollmentGeneration != generation {
		return nil, nil, nil
	}
	_, app, err := MappedServiceBaseline(cm)
	if err != nil {
		return nil, nil, err
	}
	if app == nil {
		return nil, nil, fmt.Errorf("mapped enrollment source unavailable")
	}
	eligible := eligibleMappedIDs(app)
	ids := keepEligible(source.Enrolled, eligible)
	if len(ids) != len(source.Enrolled) {
		return nil, nil, fmt.Errorf("mapped enrollment membership is stale")
	}
	pending := keepEligible(source.PendingEnrollment, eligible)
	if len(pending) != len(source.PendingEnrollment) {
		return nil, nil, fmt.Errorf("mapped pending enrollment is stale")
	}
	for _, id := range pending {
		if slices.Contains(ids, id) {
			return nil, nil, fmt.Errorf("service is both enrolled and pending")
		}
	}
	return ids, pending, nil
}
