package kube

import (
	"context"
	"reflect"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ProjectReleaseObservation separates the acknowledged Git publication from
// current Argo reconciliation and health. Historical operations can be
// superseded by subsequent deployments, even when their Promotion succeeded.
type ProjectReleaseObservation struct {
	PublishedCommit string                      `json:"publishedCommit,omitempty"`
	ObservedCommit  string                      `json:"observedCommit,omitempty"`
	Reconciliation  string                      `json:"reconciliation"`
	Health          string                      `json:"health"`
	Applications    []ProjectReleaseApplication `json:"applications"`
}

type ProjectReleaseApplication struct {
	Name       string `json:"name"`
	Namespace  string `json:"namespace"`
	Revision   string `json:"revision,omitempty"`
	Sync       string `json:"sync"`
	Health     string `json:"health"`
	Reconciled bool   `json:"reconciled"`
}

// ObserveProjectRelease reads only the Applications named by the immutable
// Promotion's argocd-update step. Ambiguous source identities, missing
// observations, and unmatched revisions cannot establish deployment health.
func (s *KargoStore) ObserveProjectRelease(ctx context.Context, b ProjectReleaseBinding) ProjectReleaseObservation {
	out := ProjectReleaseObservation{Reconciliation: "Unknown", Health: "Unknown", Applications: []ProjectReleaseApplication{}}
	if b.validate() != nil {
		return out
	}
	ns := kargoNamespaceForProject(b.Project)
	promotion, err := s.dynamic.Resource(kargoPromotionGVR).Namespace(ns).Get(ctx, b.Promotion, metav1.GetOptions{})
	if err != nil {
		return out
	}
	stage, _, _ := unstructured.NestedString(promotion.Object, "spec", "stage")
	freight, _, _ := unstructured.NestedString(promotion.Object, "spec", "freight")
	if stage != b.Stage || freight != b.Freight {
		return out
	}
	steps, _, _ := unstructured.NestedSlice(promotion.Object, "spec", "steps")
	if len(steps) == 0 || len(steps) > 2 {
		return out
	}
	writer, ok := steps[0].(map[string]any)
	if !ok || writer["uses"] != "http" || writer["as"] != "publish-release" {
		return out
	}
	// The Kargo controller stores step outputs keyed by alias in status.state.
	commit, _, _ := unstructured.NestedString(promotion.Object, "status", "state", "publish-release", "commit")
	if !projectReleaseCommitPattern.MatchString(commit) {
		return out
	}
	out.PublishedCommit = commit
	if len(steps) != 2 {
		return out
	}
	sync, ok := steps[1].(map[string]any)
	if !ok || sync["uses"] != "argocd-update" {
		return out
	}
	apps, _, _ := unstructured.NestedSlice(sync, "config", "apps")
	if len(apps) == 0 {
		return out
	}
	seen := make(map[string]bool)
	// Validate all identities before making any cross-namespace reads.
	for _, raw := range apps {
		app, ok := raw.(map[string]any)
		if !ok {
			return out
		}
		name, _ := app["name"].(string)
		namespace, _ := app["namespace"].(string)
		key := namespace + "/" + name
		if len(validation.IsDNS1123Subdomain(name)) != 0 || len(validation.IsDNS1123Label(namespace)) != 0 || seen[key] {
			return out
		}
		seen[key] = true
	}
	reconciled, known := 0, 0
	allHealthy := true
	anyDegraded := false
	for _, raw := range apps {
		ref := raw.(map[string]any)
		name := ref["name"].(string)
		namespace := ref["namespace"].(string)
		item := ProjectReleaseApplication{Name: name, Namespace: namespace, Sync: "Unknown", Health: "Unknown"}
		app, err := s.dynamic.Resource(argoCDAppGVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			item = observeReleaseApplication(app, b, item, commit)
		}
		if item.Revision != "" {
			known++
		}
		if item.Reconciled {
			reconciled++
		}
		allHealthy = allHealthy && item.Health == "Healthy"
		anyDegraded = anyDegraded || item.Health == "Degraded"
		out.Applications = append(out.Applications, item)
	}
	switch {
	case reconciled == len(apps):
		out.ObservedCommit = commit
		out.Reconciliation = "Reconciled"
		if allHealthy {
			out.Health = "Healthy"
		} else if anyDegraded {
			out.Health = "Degraded"
		}
	case reconciled > 0:
		out.Reconciliation = "Partial"
	case known == len(apps):
		out.Reconciliation = "Pending"
	}
	return out
}

func observeReleaseApplication(app *unstructured.Unstructured, b ProjectReleaseBinding, item ProjectReleaseApplication, commit string) ProjectReleaseApplication {
	project, _, _ := unstructured.NestedString(app.Object, "spec", "project")
	physical := b.SourceProject
	if physical == "" {
		physical = b.Project
	}
	if project != physical || app.GetLabels()["suparship.io/project"] != physical ||
		(b.SourceApp != "" && app.GetLabels()["suparship.io/app"] != b.SourceApp) ||
		app.GetAnnotations()["kargo.akuity.io/authorized-stage"] != kargoNamespaceForProject(b.Project)+":"+b.Stage {
		return item
	}
	source, hasSource, _ := unstructured.NestedMap(app.Object, "spec", "source")
	sources, hasSources, _ := unstructured.NestedSlice(app.Object, "spec", "sources")
	if hasSource == hasSources {
		return item
	}
	var revision string
	if hasSource {
		compared, _, _ := unstructured.NestedMap(app.Object, "status", "sync", "comparedTo", "source")
		if source["repoURL"] != b.RepoURL || !reflect.DeepEqual(source, compared) {
			return item
		}
		revision, _, _ = unstructured.NestedString(app.Object, "status", "sync", "revision")
	} else {
		compared, _, _ := unstructured.NestedSlice(app.Object, "status", "sync", "comparedTo", "sources")
		revisions, _, _ := unstructured.NestedStringSlice(app.Object, "status", "sync", "revisions")
		if !reflect.DeepEqual(sources, compared) || len(revisions) != len(sources) {
			return item
		}
		for i, raw := range sources {
			src, ok := raw.(map[string]any)
			if !ok {
				return item
			}
			if src["repoURL"] == b.RepoURL {
				if revision != "" && b.SourceProject == "" {
					return item
				}
				if !projectReleaseCommitPattern.MatchString(revisions[i]) || (revision != "" && revisions[i] != revision) {
					return item
				}
				revision = revisions[i]
			}
		}
	}
	if !projectReleaseCommitPattern.MatchString(revision) {
		return item
	}
	item.Revision = revision
	item.Sync, _, _ = unstructured.NestedString(app.Object, "status", "sync", "status")
	if item.Sync != "Synced" && item.Sync != "OutOfSync" {
		item.Sync = "Unknown"
	}
	item.Health, _, _ = unstructured.NestedString(app.Object, "status", "health", "status")
	switch item.Health {
	case "Healthy", "Degraded", "Progressing", "Suspended", "Missing":
	default:
		item.Health = "Unknown"
	}
	item.Reconciled = item.Revision == commit && item.Sync == "Synced"
	return item
}
