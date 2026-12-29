package servicemigration

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"time"

	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/product"
	"github.com/suparcloud/suparship/internal/project"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const recordKey = "migration.json"

type Record struct {
	APIVersion     string    `json:"apiVersion"`
	Kind           string    `json:"kind"`
	Generation     string    `json:"generation"`
	State          string    `json:"state"`
	Actor          string    `json:"actor"`
	ImportedAt     time.Time `json:"importedAt"`
	BackupLocation string    `json:"backupLocation"`
	Plan           Plan      `json:"plan"`
}

func recordName(projectName string) string {
	return "suparship-service-migration-" + projectName
}

// ImportShadow atomically publishes a versioned catalog and source mapping.
// This checkpoint grants no deployment authority. The caller must preserve
// the exact snapshot in an access-controlled backup before importing it.
func ImportShadow(ctx context.Context, client kubernetes.Interface, snapshot *Snapshot, actor, backup string) (*Record, error) {
	if snapshot == nil || actor == "" || backup == "" {
		return nil, fmt.Errorf("snapshot, actor and backup location required")
	}
	if len(snapshot.Plan.Blockers) > 0 {
		return nil, fmt.Errorf("resolve inventory blockers before import")
	}
	current, err := Inventory(ctx, client, snapshot.Plan.Project)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(current.Plan, snapshot.Plan) {
		return nil, fmt.Errorf("legacy inventory changed; replan and back up again")
	}
	cms := client.CoreV1().ConfigMaps(project.Namespace)
	name := recordName(snapshot.Plan.Project)
	record := Record{APIVersion: Version, Kind: "ProjectServiceMigration", Generation: snapshot.Plan.Fingerprint, State: "shadow", Actor: actor, ImportedAt: time.Now().UTC(), BackupLocation: backup, Plan: snapshot.Plan}
	raw, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	immutable := true
	_, err = cms.Create(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: project.Namespace,
		Labels: map[string]string{"suparship.io/type": "project-service-migration", "suparship.io/project": snapshot.Plan.Project}},
		Immutable: &immutable, Data: map[string]string{recordKey: string(raw)}}, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		existing, getErr := cms.Get(ctx, name, metav1.GetOptions{})
		if getErr != nil {
			return nil, getErr
		}
		old, parseErr := parseRecord(existing)
		if parseErr != nil {
			return nil, parseErr
		}
		if old.State != "shadow" || !reflect.DeepEqual(old.Plan, record.Plan) {
			return nil, fmt.Errorf("another migration generation already exists")
		}
		return old, nil
	}
	if err != nil {
		return nil, err
	}
	return &record, nil
}

func parseRecord(cm *corev1.ConfigMap) (*Record, error) {
	var r Record
	if err := json.Unmarshal([]byte(cm.Data[recordKey]), &r); err != nil || r.APIVersion != Version || r.Kind != "ProjectServiceMigration" || r.Generation != r.Plan.Fingerprint || cm.Name != recordName(r.Plan.Project) {
		return nil, fmt.Errorf("invalid migration record %q", cm.Name)
	}
	return &r, nil
}

// RollbackShadow removes only the specified immutable shadow generation.
// Legacy records have never been modified by the importer.
func RollbackShadow(ctx context.Context, client kubernetes.Interface, name, generation string) error {
	cms := client.CoreV1().ConfigMaps(project.Namespace)
	cm, err := cms.Get(ctx, recordName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	r, err := parseRecord(cm)
	if err != nil {
		return err
	}
	if r.State != "shadow" || r.Generation != generation || generation == "" {
		return fmt.Errorf("only the specified shadow generation can be rolled back")
	}
	return cms.Delete(ctx, cm.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &cm.UID, ResourceVersion: &cm.ResourceVersion}})
}

// LoadShadow checks that the selected immutable shadow generation and all
// current legacy sources still match the imported inventory.
func LoadShadow(ctx context.Context, client dynamic.Interface, projectName, generation string) (Plan, error) {
	resource := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(project.Namespace)
	items, err := resource.List(ctx, metav1.ListOptions{})
	if err != nil {
		return Plan{}, err
	}
	var cms []corev1.ConfigMap
	var record *Record
	for _, item := range items.Items {
		var cm corev1.ConfigMap
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(item.Object, &cm); err != nil {
			return Plan{}, err
		}
		if cm.Name == recordName(projectName) {
			record, err = parseRecord(&cm)
			if err != nil {
				return Plan{}, err
			}
			if cm.Immutable == nil || !*cm.Immutable {
				return Plan{}, fmt.Errorf("migration record is not immutable")
			}
			continue
		}
		cms = append(cms, cm)
	}
	if record == nil || generation == "" || record.State != "shadow" || record.Generation != generation {
		return Plan{}, fmt.Errorf("matching shadow migration generation required")
	}
	current, err := inventoryFromConfigMaps(projectName, cms)
	if err != nil {
		return Plan{}, err
	}
	if reflect.DeepEqual(current.Plan, record.Plan) && len(current.Plan.Blockers) == 0 {
		return current.Plan, nil
	}
	// Saving and reverting an override advances resourceVersion even when
	// every byte of reviewed configuration is restored. Recompute the original
	// digest with only the reviewed revisions substituted in a private copy.
	if matchesReviewedContent(projectName, cms, record.Plan) {
		for _, cm := range cms {
			if cm.Name == "suparship-app-"+record.Plan.SourceProject+"-"+record.Plan.SourceApp {
				record.Plan.LayoutTarget = cm.Annotations[product.TargetProjectAnnotation]
			}
		}
		return record.Plan, nil
	}
	if record.Plan.SourceApp == "" {
		return Plan{}, fmt.Errorf("legacy inventory changed or blocked; replan migration")
	}
	original := append([]corev1.ConfigMap(nil), cms...)
	overlaid := false
	var enrolled, pending []string
	for i := range original {
		if original[i].Name != "suparship-app-"+record.Plan.SourceProject+"-"+record.Plan.SourceApp {
			continue
		}
		enrolled, pending, err = kube.MappedServiceEnrollmentState(&original[i], generation)
		if err != nil {
			return Plan{}, err
		}
		baseline, _, err := kube.MappedServiceBaseline(&original[i])
		if err != nil {
			return Plan{}, err
		}
		if baseline != nil {
			original[i] = *baseline
			overlaid = true
		}
	}
	if !overlaid {
		return Plan{}, fmt.Errorf("legacy inventory changed or blocked; replan migration")
	}
	baseline, err := inventoryFromConfigMaps(projectName, original)
	if err != nil {
		return Plan{}, err
	}
	if !reflect.DeepEqual(baseline.Plan, record.Plan) || len(baseline.Plan.Blockers) > 0 {
		return Plan{}, fmt.Errorf("legacy inventory changed or blocked; replan migration")
	}
	return filterAdoptedServices(baseline.Plan, current.Plan, enrolled, pending)
}

// Preserve the reviewed generation, filter deleted members, and extend
// the delivery set only with finalized enrollment receipts. New service
// bindings are checked again against the exact Git ownership marker.
func filterAdoptedServices(baseline, current Plan, enrolled, pending []string) (Plan, error) {
	byID := map[string]ServiceMapping{}
	for _, s := range current.Services {
		byID[s.ID] = s
	}
	kept := map[string]bool{}
	services := make([]ServiceMapping, 0, len(baseline.Services)+len(enrolled))
	for _, s := range baseline.Services {
		now, ok := byID[s.ID]
		if !ok || slices.Contains(pending, s.ID) {
			continue
		}
		s.Enabled = s.Enabled && now.Enabled
		kept[s.ID] = true
		services = append(services, s)
	}
	baseline.Services = services
	destinations := make([]Destination, 0, len(baseline.Destinations))
	for _, d := range baseline.Destinations {
		if kept[d.ServiceID] {
			destinations = append(destinations, d)
		}
	}
	baseline.Destinations = destinations
	keys := map[string]string{}
	for id, key := range baseline.ImageTagKeys {
		if kept[id] {
			keys[id] = key
		}
	}
	baseline.ImageTagKeys = keys
	for _, id := range enrolled {
		if kept[id] {
			continue
		}
		s, ok := byID[id]
		key := current.ImageTagKeys[id]
		if !ok || !s.Enabled || s.Stateful || s.Component == "" || s.Template.Name == "" || s.Template.Version == "" || key == "" || s.Project != baseline.SourceProject || s.App != baseline.SourceApp {
			return Plan{}, fmt.Errorf("ineligible mapped service enrollment %s", id)
		}
		baseline.Services = append(baseline.Services, s)
		baseline.ImageTagKeys[id] = key
		kept[id] = true
		for _, d := range current.Destinations {
			if d.ServiceID == id {
				baseline.Destinations = append(baseline.Destinations, d)
			}
		}
	}
	sort.Slice(baseline.Services, func(i, j int) bool { return baseline.Services[i].ID < baseline.Services[j].ID })
	sort.Slice(baseline.Destinations, func(i, j int) bool {
		a, b := baseline.Destinations[i], baseline.Destinations[j]
		if a.ServiceID == b.ServiceID {
			return a.Environment < b.Environment
		}
		return a.ServiceID < b.ServiceID
	})
	return baseline, nil
}

func matchesReviewedContent(projectName string, cms []corev1.ConfigMap, reviewed Plan) bool {
	if len(reviewed.Blockers) != 0 || len(reviewed.Sources) == 0 {
		return false
	}
	sources := map[string]Source{}
	for _, source := range reviewed.Sources {
		sources[source.Name] = source
	}
	copyCM := slices.Clone(cms)
	for i := range copyCM {
		cm := &copyCM[i]
		if source, ok := sources[cm.Name]; ok {
			if source.UID == "" || source.UID != string(cm.UID) {
				return false
			}
			if cm.Labels["suparship.io/type"] == "app" {
				original, err := kube.ReviewedAppSource(cm)
				if err != nil {
					return false
				}
				copyCM[i] = *original
			}
			cm.ResourceVersion = source.ResourceVersion
		}
	}
	snapshot, err := inventoryFromConfigMaps(projectName, copyCM)
	return err == nil && reflect.DeepEqual(reviewed, snapshot.Plan)
}
