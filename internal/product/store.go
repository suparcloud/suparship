package product

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var ErrNotFound = errors.New("product record not found")
var ErrConflict = errors.New("product record conflict")

type Record struct {
	Kind     string          `json:"kind"`
	ID       string          `json:"id"`
	Revision string          `json:"revision,omitempty"`
	Data     json.RawMessage `json:"data"`
}
type RecordStore interface {
	Get(context.Context, string, string) (Record, error)
	List(context.Context, string) ([]Record, error)
	Create(context.Context, Record) (Record, error)
	Replace(context.Context, Record) (Record, error)
	Delete(context.Context, string, string, string) error
}

// ConfigMapStore stores each resource under its immutable ID and uses the
// Kubernetes resourceVersion as an optimistic concurrency token.
type ConfigMapStore struct {
	client dynamic.ResourceInterface
}

func NewConfigMapStore(client dynamic.Interface, namespace string) *ConfigMapStore {
	return &ConfigMapStore{client: client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(namespace)}
}

const recordLabel = "suparship.io/product-record"

func cmName(kind, id string) string { return legacyID("product", kind, id) }
func cmRecord(cm *unstructured.Unstructured) (Record, error) {
	kind, _, _ := unstructured.NestedString(cm.Object, "data", "kind")
	id, _, _ := unstructured.NestedString(cm.Object, "data", "id")
	raw, _, _ := unstructured.NestedString(cm.Object, "data", "record.json")
	if kind == "" || id == "" || !json.Valid([]byte(raw)) || cm.GetName() != cmName(kind, id) || cm.GetLabels()[recordLabel] != kind {
		return Record{}, fmt.Errorf("invalid native record %s", cm.GetName())
	}
	return Record{Kind: kind, ID: id, Revision: cm.GetResourceVersion(), Data: json.RawMessage(raw)}, nil
}
func recordCM(r Record) (*unstructured.Unstructured, error) {
	if r.Kind == "" || r.ID == "" || !json.Valid(r.Data) || ValidateSlug(r.Kind) != nil {
		return nil, fmt.Errorf("invalid product record")
	}
	cm := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": cmName(r.Kind, r.ID), "labels": map[string]any{recordLabel: r.Kind}}, "data": map[string]any{"kind": r.Kind, "id": r.ID, "record.json": string(r.Data)}}}
	cm.SetResourceVersion(r.Revision)
	return cm, nil
}
func storeError(err error) error {
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	if apierrors.IsAlreadyExists(err) || apierrors.IsConflict(err) {
		return ErrConflict
	}
	return err
}
func (s *ConfigMapStore) Get(ctx context.Context, kind, id string) (Record, error) {
	cm, err := s.client.Get(ctx, cmName(kind, id), metav1.GetOptions{})
	if err != nil {
		return Record{}, storeError(err)
	}
	return cmRecord(cm)
}
func (s *ConfigMapStore) List(ctx context.Context, kind string) ([]Record, error) {
	if ValidateSlug(kind) != nil {
		return nil, fmt.Errorf("invalid record kind")
	}
	result, err := s.client.List(ctx, metav1.ListOptions{LabelSelector: recordLabel + "=" + kind})
	if err != nil {
		return nil, storeError(err)
	}
	records := make([]Record, 0, len(result.Items))
	for _, cm := range result.Items {
		r, err := cmRecord(&cm)
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	return records, nil
}
func (s *ConfigMapStore) Create(ctx context.Context, r Record) (Record, error) {
	if r.Revision != "" {
		return Record{}, ErrConflict
	}
	cm, err := recordCM(r)
	if err != nil {
		return Record{}, err
	}
	cm, err = s.client.Create(ctx, cm, metav1.CreateOptions{})
	if err != nil {
		return Record{}, storeError(err)
	}
	return cmRecord(cm)
}
func (s *ConfigMapStore) Replace(ctx context.Context, r Record) (Record, error) {
	if r.Revision == "" {
		return Record{}, ErrConflict
	}
	cm, err := recordCM(r)
	if err != nil {
		return Record{}, err
	}
	cm, err = s.client.Update(ctx, cm, metav1.UpdateOptions{})
	if err != nil {
		return Record{}, storeError(err)
	}
	return cmRecord(cm)
}
func (s *ConfigMapStore) Delete(ctx context.Context, kind, id, revision string) error {
	if revision == "" {
		return ErrConflict
	}
	return storeError(s.client.Delete(ctx, cmName(kind, id), metav1.DeleteOptions{Preconditions: &metav1.Preconditions{ResourceVersion: &revision}}))
}

func planRecords(plan ImportPlan) ([]Record, error) {
	var records []Record
	add := func(kind, id string, value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		records = append(records, Record{Kind: kind, ID: id, Data: raw})
		return nil
	}
	if err := add("organization", plan.Organization.ID, plan.Organization); err != nil {
		return nil, err
	}
	for _, p := range plan.Projects {
		if err := add("project", p.ID, p); err != nil {
			return nil, err
		}
	}
	for _, s := range plan.Services {
		if err := add("service", s.ID, s); err != nil {
			return nil, err
		}
	}
	for _, e := range plan.Environments {
		if err := add("environment", e.ID, e); err != nil {
			return nil, err
		}
	}
	for _, t := range plan.Teams {
		if err := add("team", t.ID, t); err != nil {
			return nil, err
		}
	}
	for _, b := range plan.AccessBindings {
		if err := add("access-binding", b.ID(), b); err != nil {
			return nil, err
		}
	}
	for _, a := range plan.Aliases {
		if err := add("alias", legacyID("alias", a.Scope, a.App, a.Component, a.ServiceID), a); err != nil {
			return nil, err
		}
	}
	for _, scope := range plan.LegacyScopes {
		if err := add("legacy-scope", scope.ID, scope); err != nil {
			return nil, err
		}
	}
	for _, stack := range plan.LegacyStacks {
		if err := add("legacy-stack", stack.ID, stack); err != nil {
			return nil, err
		}
	}
	for _, token := range plan.TokenScopes {
		if err := add("legacy-token-scope", token.Metadata.ID, token); err != nil {
			return nil, err
		}
	}
	// A reviewed plan receipt makes retries deterministic and prevents another
	// import from silently replacing the inventory after partial completion.
	raw, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	receipt := struct {
		Version        int               `json:"version"`
		Generation     string            `json:"generation"`
		SourceVersions map[string]string `json:"sourceVersions"`
		Authoritative  bool              `json:"authoritative"`
	}{Version: 1, Generation: hex.EncodeToString(digest[:]), SourceVersions: plan.SourceVersions}
	receiptID := plan.Organization.ID
	if len(plan.LegacyScopes) == 1 {
		receiptID = plan.LegacyScopes[0].ID
	}
	if err := add("import", receiptID, receipt); err != nil {
		return nil, err
	}
	return records, nil
}
func createImportRecords(ctx context.Context, store RecordStore, records []Record) error {
	// Check aliases/slugs against native records before staging any writes.
	existing, err := store.List(ctx, "project")
	if err != nil {
		return err
	}
	for _, r := range records {
		if r.Kind != "project" {
			continue
		}
		var p Project
		if err := json.Unmarshal(r.Data, &p); err != nil {
			return err
		}
		for _, old := range existing {
			var previous Project
			if err := json.Unmarshal(old.Data, &previous); err != nil {
				return err
			}
			if previous.OrganizationID == p.OrganizationID && previous.Slug == p.Slug && previous.ID != p.ID {
				return fmt.Errorf("%w: project slug %q already in use", ErrConflict, p.Slug)
			}
		}
	}
	// Ensure no existing record disagrees before creating any records.
	for _, r := range records {
		old, err := store.Get(ctx, r.Kind, r.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !bytes.Equal(old.Data, r.Data) {
			return fmt.Errorf("%w: %s %s", ErrConflict, r.Kind, r.ID)
		}
	}
	// Stage the plan receipt first, then individual resources. No native writer
	// authority is transferred by this operation, including when interrupted.
	receipt := records[len(records)-1]
	ordered := append([]Record{receipt}, records[:len(records)-1]...)
	for _, r := range ordered {
		_, err := store.Create(ctx, r)
		if errors.Is(err, ErrConflict) {
			old, readErr := store.Get(ctx, r.Kind, r.ID)
			if readErr != nil {
				return readErr
			}
			if bytes.Equal(old.Data, r.Data) {
				continue
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}
