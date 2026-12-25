package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/suparcloud/suparship/internal/product"
	"github.com/suparcloud/suparship/internal/project"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const ownerKey = "suparship.io/config-owner"
const layoutOwnerKey = "suparship.io/gitops-transition"

type layoutTransferKey struct{}
type targetKey struct{}

func WithTargetProject(ctx context.Context, target string) context.Context {
	return context.WithValue(ctx, targetKey{}, target)
}

// LayoutTransfer fences concurrent transfers across replicas. A crashed
// coordinator can be taken over after its bounded Git operation expires.
func LayoutTransfer(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	until, _ := ctx.Deadline()
	return context.WithValue(ctx, layoutTransferKey{}, until.UTC().Format(time.RFC3339Nano)), cancel
}

const nativeKey = "project.json"

type writerKey struct{}

func IsWorkspaceWrite(ctx context.Context) bool { return ctx.Value(writerKey{}) == true }

func WorkspaceWrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, writerKey{}, true)
}

type object map[string]json.RawMessage
type nativeProject struct {
	Standalone bool              `json:"standalone,omitempty"`
	ID         string            `json:"id"`
	Metadata   object            `json:"metadata"`
	Defaults   object            `json:"defaults"`
	Order      []string          `json:"order"`
	Services   map[string]object `json:"services"`
}

// Store project and ordered services in the same CAS unit as the compatibility
// projection. Preserve unrecognized fields and explicit zero/false values.
func splitProject(raw, scope, name string) (nativeProject, error) {
	p := nativeProject{ID: product.LegacyProjectID(scope, name), Services: map[string]object{}}
	if json.Unmarshal([]byte(raw), &p.Metadata) != nil || json.Unmarshal(p.Metadata["spec"], &p.Defaults) != nil || p.Defaults == nil {
		return p, errors.New("invalid project source")
	}
	var a, s string
	if json.Unmarshal(p.Metadata["name"], &a) != nil || json.Unmarshal(p.Metadata["projectName"], &s) != nil || a != name || s != scope {
		return p, errors.New("source identity mismatch")
	}
	delete(p.Metadata, "spec")
	var services []object
	if raw, ok := p.Defaults["components"]; ok && json.Unmarshal(raw, &services) != nil {
		return p, errors.New("invalid service topology")
	}
	if len(services) == 0 {
		if string(p.Defaults["composed"]) == "true" {
			return p, errors.New("empty composed app")
		}
		id := product.LegacyServiceID(scope, name, "")
		p.Standalone = true
		p.Order = []string{id}
		svc := object{}
		for _, key := range []string{"template", "values", "rawValues", "images", "secretRefs", "envConfig"} {
			if value, ok := p.Defaults[key]; ok {
				svc[key] = value
				delete(p.Defaults, key)
			}
		}
		p.Services[id] = svc
		return p, nil
	}
	delete(p.Defaults, "components")
	for _, svc := range services {
		var n string
		if json.Unmarshal(svc["name"], &n) != nil || n == "" {
			return p, errors.New("missing component name")
		}
		if len(services) == 1 && string(p.Defaults["composed"]) != "true" {
			n = ""
		}
		id := product.LegacyServiceID(scope, name, n)
		if p.Services[id] != nil {
			return p, errors.New("duplicate service")
		}
		p.Order = append(p.Order, id)
		p.Services[id] = svc
	}
	return p, nil
}
func (p nativeProject) project() (string, error) {
	var services []object
	for _, id := range p.Order {
		services = append(services, p.Services[id])
	}
	components, err := json.Marshal(services)
	if err != nil {
		return "", err
	}
	if p.Standalone {
		for key, value := range services[0] {
			p.Defaults[key] = value
		}
	} else {
		p.Defaults["components"] = components
	}
	spec, err := json.Marshal(p.Defaults)
	if err != nil {
		return "", err
	}
	p.Metadata["spec"] = spec
	data, err := json.Marshal(p.Metadata)
	return string(data), err
}
func nativeData(cm *core.ConfigMap) (string, error) {
	raw := cm.Data[appConfigMapKey]
	owner := cm.Annotations[ownerKey]
	if _, hasNative := cm.Data[nativeKey]; owner == "" && !hasNative {
		return raw, nil
	}
	if owner != "services" && owner != "staged" {
		return "", errors.New("invalid configuration ownership")
	}
	p, err := splitProject(raw, cm.Labels["suparship.io/project"], cm.Labels["suparship.io/app"])
	if err != nil {
		return "", err
	}
	var persisted nativeProject
	if json.Unmarshal([]byte(cm.Data[nativeKey]), &persisted) != nil || !reflect.DeepEqual(p, persisted) {
		return "", errors.New("service projection drift; reconcile before writing")
	}
	projected, err := persisted.project()
	if err != nil {
		return "", err
	}
	// Verify the exact typed input to the existing renderer before returning it.
	roundTrip, err := splitProject(projected, cm.Labels["suparship.io/project"], cm.Labels["suparship.io/app"])
	if err != nil || !reflect.DeepEqual(roundTrip, p) {
		return "", errors.New("reverse projection changed configuration")
	}
	return projected, nil
}
func guardWrite(ctx context.Context, cm *core.ConfigMap, destructive bool) error {
	if _, err := nativeData(cm); err != nil {
		return err
	}
	if receipt := cm.Annotations[publicationKey]; receipt != "" && ctx.Value(publicationContext{}) != receipt {
		return errors.New("deployment publication in progress")
	}
	if cm.Annotations[ownerKey] != "" && (destructive || cm.Annotations[ownerKey] != "services" || ctx.Value(writerKey{}) != true) {
		return apierrors.NewConflict(core.Resource("configmaps"), cm.Name, errors.New("configuration owned by migration or service workspace"))
	}
	return nil
}
func (s *K8sAppStore) guardParent(ctx context.Context, scope, name string, destructive bool) error {
	cm, err := s.client.CoreV1().ConfigMaps(project.Namespace).Get(ctx, appConfigMapName(scope, name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return guardWrite(ctx, cm, destructive)
}

type TransitionReport struct {
	Publication     string   `json:"publication,omitempty"`
	DependencyDrift bool     `json:"dependencyDrift,omitempty"`
	Owner           string   `json:"owner"`
	Revision        string   `json:"revision"`
	Project         string   `json:"project"`
	Services        []string `json:"services"`
}

func (s *K8sAppStore) Transition(ctx context.Context, scope, name, action, revision, dependencies string) (TransitionReport, error) {
	var report TransitionReport
	cms := s.client.CoreV1().ConfigMaps(project.Namespace)
	cm, err := cms.Get(ctx, appConfigMapName(scope, name), metav1.GetOptions{})
	if err != nil {
		return report, err
	}
	raw, err := nativeData(cm)
	if err != nil {
		return report, err
	}
	p, err := splitProject(raw, scope, name)
	if err != nil {
		return report, err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return report, err
	}
	owner := cm.Annotations[ownerKey]
	if owner == "" {
		owner = "classic"
	}
	report = TransitionReport{Owner: owner, Revision: cm.ResourceVersion, Project: p.ID, Services: p.Order, Publication: cm.Annotations[publicationKey], DependencyDrift: owner == "staged" && cm.Annotations[dependenciesKey] != dependencies}
	if action == "plan" {
		return report, nil
	}
	if report.Publication != "" {
		return report, errors.New("publication in progress; reconcile before transferring ownership")
	}
	if revision == "" || revision != report.Revision {
		return report, errors.New("review the current source revision before changing ownership")
	}
	if cm.Annotations == nil {
		cm.Annotations = map[string]string{}
	}
	lease, _ := ctx.Value(layoutTransferKey{}).(string)
	if current := cm.Annotations[layoutOwnerKey]; current != "" {
		if lease == "" {
			return report, errors.New("use the GitOps migration workflow to reverse this transfer")
		}
		if current != "native" && current != lease {
			until, err := time.Parse(time.RFC3339Nano, current)
			if err != nil || time.Now().Before(until) {
				return report, errors.New("another migration is in progress")
			}
		}
	}
	if lease != "" {
		switch action {
		case "stage", "freeze":
			if target, _ := ctx.Value(targetKey{}).(string); target != "" {
				if err := product.ValidateSlug(target); err != nil {
					return report, err
				}
				cm.Annotations[product.TargetProjectAnnotation] = target
			}
			cm.Annotations[layoutOwnerKey] = lease
		case "activate":
			cm.Annotations[layoutOwnerKey] = "native"
		case "rollback":
			delete(cm.Annotations, layoutOwnerKey)
			delete(cm.Annotations, product.TargetProjectAnnotation)
		}
	}
	switch {
	case action == "freeze" && lease != "" && (owner == "services" || owner == "staged"):
		cm.Annotations[dependenciesKey] = dependencies
		cm.Annotations[ownerKey] = "staged"
	case action == "stage" && owner == "classic":
		if len(cm.Data) != 1 || dependencies == "" {
			return report, errors.New("expected a single legacy app record and reviewed dependencies")
		}
		cm.Annotations[dependenciesKey] = dependencies
		cm.Annotations[ownerKey] = "staged"
		cm.Data[nativeKey] = string(data)
		if _, err = nativeData(cm); err != nil {
			return report, err
		}
	case action == "activate" && owner == "staged":
		if report.DependencyDrift {
			return report, errors.New("source dependencies changed; rollback staging and review again")
		}
		delete(cm.Annotations, dependenciesKey)
		cm.Annotations[ownerKey] = "services"
	case action == "rollback" && (owner == "services" || owner == "staged"):
		// nativeData already verified the current compatibility record.
		delete(cm.Data, nativeKey)
		delete(cm.Annotations, ownerKey)
		delete(cm.Annotations, dependenciesKey)
	default:
		return report, fmt.Errorf("cannot %s from %s", action, owner)
	}
	cm.Annotations["suparship.io/last-transfer"] = action + "@" + revision
	updated, err := cms.Update(ctx, cm, metav1.UpdateOptions{})
	if err != nil {
		return report, err
	}
	report.Owner = updated.Annotations[ownerKey]
	if report.Owner == "" {
		report.Owner = "classic"
	}
	report.Revision = updated.ResourceVersion
	return report, nil
}

// CheckDelete runs the destructive ownership gate before GitOps changes.
func (s *K8sAppStore) CheckDelete(ctx context.Context, scope, name string) error {
	return s.guardParent(ctx, scope, name, true)
}

// CheckWriter runs before handler side effects. Store writes recheck ownership
// against the resourceVersion they replace.
func (s *K8sAppStore) CheckWriter(ctx context.Context, scope, name string) error {
	return s.guardParent(ctx, scope, name, false)
}

const publicationKey = "suparship.io/service-publication"
const dependenciesKey = "suparship.io/staged-dependencies"

type publicationContext struct{}

// TrackPublication ties an asynchronous workspace publish to its source revision.
// A crash leaves a durable fence for explicit reconciliation.
func TrackPublication(ctx context.Context, revision string) context.Context {
	return context.WithValue(ctx, publicationContext{}, revision)
}

func (s *K8sAppStore) FinishPublication(ctx context.Context, scope, name, revision string) error {
	cms := s.client.CoreV1().ConfigMaps(project.Namespace)
	cm, err := cms.Get(ctx, appConfigMapName(scope, name), metav1.GetOptions{})
	if err != nil {
		return err
	}
	if revision == "" || cm.Annotations[publicationKey] != revision {
		return nil
	}
	delete(cm.Annotations, publicationKey)
	cm.Annotations["suparship.io/last-publication"] = revision
	_, err = cms.Update(ctx, cm, metav1.UpdateOptions{})
	return err
}

// ReviewedAppSource removes only a verified redundant service projection from
// the legacy fingerprint. Keep the original app.json bytes, including unknown fields.
func ReviewedAppSource(cm *core.ConfigMap) (*core.ConfigMap, error) {
	if _, err := nativeData(cm); err != nil {
		return nil, err
	}
	if cm.Annotations[ownerKey] == "staged" || cm.Annotations[publicationKey] != "" {
		return nil, errors.New("configuration transfer in progress")
	}
	out := cm.DeepCopy()
	delete(out.Data, nativeKey)
	return out, nil
}
