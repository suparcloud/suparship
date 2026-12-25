package kube

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestObserveProjectRelease(t *testing.T) {
	commit := strings.Repeat("c", 40)
	old := strings.Repeat("a", 40)
	repo := "https://git.example/repo"
	binding := ProjectReleaseBinding{Project: "api", Promotion: "release-1", Stage: "prod", Freight: "fr-1", Warehouse: "releases", RepoURL: repo, BaseCommit: old, ReleaseCommit: strings.Repeat("b", 40), OperationID: "op1", Payload: json.RawMessage("{}")}
	promo := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Promotion",
		"metadata": map[string]any{"name": binding.Promotion, "namespace": "kargo-api"},
		"spec": map[string]any{"stage": binding.Stage, "freight": binding.Freight, "steps": []any{
			map[string]any{"uses": "http", "as": "publish-release"},
			map[string]any{"uses": "argocd-update", "config": map[string]any{"apps": []any{
				map[string]any{"name": "api", "namespace": "argocd"},
				map[string]any{"name": "worker", "namespace": "argocd"},
			}}},
		}},
		"status": map[string]any{"phase": "Succeeded", "state": map[string]any{"publish-release": map[string]any{"commit": commit}}},
	}}
	application := func(name, revision, health string) *unstructured.Unstructured {
		source := map[string]any{"repoURL": repo, "path": "apps/" + name, "targetRevision": "main"}
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": map[string]any{"name": name, "namespace": "argocd", "labels": map[string]any{"suparship.io/project": "api"},
				"annotations": map[string]any{"kargo.akuity.io/authorized-stage": "kargo-api:prod"}},
			"spec":   map[string]any{"project": "api", "source": source},
			"status": map[string]any{"sync": map[string]any{"status": "Synced", "revision": revision, "comparedTo": map[string]any{"source": source}}, "health": map[string]any{"status": health}},
		}}
	}
	observe := func(objects ...runtime.Object) ProjectReleaseObservation {
		t.Helper()
		client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme(), append([]runtime.Object{promo}, objects...)...)
		return NewKargoStore(client).ObserveProjectRelease(context.Background(), binding)
	}
	healthy := observe(application("api", commit, "Healthy"), application("worker", commit, "Healthy"))
	if healthy.PublishedCommit != commit || healthy.ObservedCommit != commit || healthy.Reconciliation != "Reconciled" || healthy.Health != "Healthy" {
		t.Fatalf("unexpected reconciliation: %+v", healthy)
	}
	partial := observe(application("api", commit, "Healthy"), application("worker", old, "Healthy"))
	if partial.Reconciliation != "Partial" || partial.ObservedCommit != "" || partial.Health != "Unknown" || len(partial.Applications) != 2 || !partial.Applications[0].Reconciled || partial.Applications[1].Reconciled {
		t.Fatalf("incorrect partial reconciliation: %+v", partial)
	}
	degraded := observe(application("api", commit, "Healthy"), application("worker", commit, "Degraded"))
	if degraded.ObservedCommit != commit || degraded.Health != "Degraded" {
		t.Fatalf("degraded rollout not surfaced: %+v", degraded)
	}
	ambiguous := application("api", commit, "Healthy")
	source := map[string]any{"repoURL": repo, "path": "chart", "targetRevision": "main"}
	sources := []any{source, source}
	unstructured.RemoveNestedField(ambiguous.Object, "spec", "source")
	_ = unstructured.SetNestedSlice(ambiguous.Object, sources, "spec", "sources")
	unstructured.RemoveNestedField(ambiguous.Object, "status", "sync", "comparedTo", "source")
	_ = unstructured.SetNestedSlice(ambiguous.Object, sources, "status", "sync", "comparedTo", "sources")
	_ = unstructured.SetNestedStringSlice(ambiguous.Object, []string{commit, commit}, "status", "sync", "revisions")
	unknown := observe(ambiguous)
	if unknown.Reconciliation != "Unknown" || unknown.ObservedCommit != "" || unknown.Health != "Unknown" || unknown.Applications[0].Revision != "" {
		t.Fatalf("ambiguous repository produced a healthy deployment: %+v", unknown)
	}
	distinct := application("api", commit, "Healthy")
	sources = []any{source, map[string]any{"repoURL": "https://charts.example", "chart": "web", "targetRevision": "1.2.3"}}
	unstructured.RemoveNestedField(distinct.Object, "spec", "source")
	_ = unstructured.SetNestedSlice(distinct.Object, sources, "spec", "sources")
	unstructured.RemoveNestedField(distinct.Object, "status", "sync", "comparedTo", "source")
	_ = unstructured.SetNestedSlice(distinct.Object, sources, "status", "sync", "comparedTo", "sources")
	_ = unstructured.SetNestedStringSlice(distinct.Object, []string{commit, "1.2.3"}, "status", "sync", "revisions")
	mixed := observe(distinct, application("worker", commit, "Healthy"))
	if mixed.ObservedCommit != commit || mixed.Health != "Healthy" {
		t.Fatalf("unambiguous multi-source deployment was not recognized: %+v", mixed)
	}
	unauthorized := application("api", commit, "Healthy")
	unauthorized.SetAnnotations(map[string]string{"kargo.akuity.io/authorized-stage": "kargo-other:prod"})
	hidden := observe(unauthorized)
	if hidden.Applications[0].Revision != "" || hidden.Applications[0].Health != "Unknown" {
		t.Fatalf("unauthorized application status leaked: %+v", hidden)
	}

}
