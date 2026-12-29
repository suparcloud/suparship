package main

import (
	"context"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/gitops"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	kt "k8s.io/client-go/testing"
)

func TestRecheckRelease(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleDynamicClient(runtime.NewScheme())
	group := schema.GroupVersion{Group: "kargo.akuity.io", Version: "v1alpha1"}
	rev := gitops.ReleaseConfigRevision{Project: "demo", Stage: "test", Branch: "test-values", Parent: "base", Commit: "new"}
	ns := gitops.KargoNamespaceForProject(rev.Project)
	var checks []any
	for _, name := range []string{"east", "west"} {
		app := &u.Unstructured{Object: map[string]any{
			"kind": "Application", "apiVersion": "argoproj.io/v1alpha1",
			"spec": map[string]any{"sources": []any{map[string]any{"repoURL": "git", "targetRevision": rev.Branch}}},
		}}
		app.SetName(name)
		app.SetNamespace("argocd")
		app.SetAnnotations(map[string]string{"kargo.akuity.io/authorized-stage": ns + ":test"})
		if _, err := client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace("argocd").Create(ctx, app, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		checks = append(checks, map[string]any{"name": name, "namespace": "argocd", "desiredRevisions": []any{"base"}})
	}
	health := map[string]any{"uses": "argocd-update", "config": map[string]any{"apps": checks}}
	last := map[string]any{"freight": map[string]any{"name": "approved"}, "status": map[string]any{"phase": "Succeeded", "healthChecks": []any{health}}}
	stage := &u.Unstructured{Object: map[string]any{"kind": "Stage", "apiVersion": group.String(), "status": map[string]any{"lastPromotion": last}}}
	stage.SetName("test")
	stage.SetNamespace(ns)
	if _, err := client.Resource(group.WithResource("stages")).Namespace(ns).Create(ctx, stage, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := recheckRelease(ctx, client, "wrong", rev); err == nil {
		t.Fatal("accepted changed repository")
	}
	// Simulate one controller update between the two reads.
	reads := 0
	client.PrependReactor("get", "stages", func(kt.Action) (bool, runtime.Object, error) {
		reads++
		snapshot := stage.DeepCopy()
		if reads > 1 {
			snapshot.SetResourceVersion("2")
		}
		return true, snapshot, nil
	})
	if err := recheckRelease(ctx, client, "git", rev); err != nil {
		t.Fatal(err)
	}
	if reads != 4 {
		t.Fatalf("expected two complete verification attempts, got %d reads", reads)
	}
	actions := client.Actions()
	if actions[len(actions)-1].GetResource().Resource != "promotions" {
		t.Fatal("missing promotion")
	}
	obj := actions[len(actions)-1].(interface{ GetObject() runtime.Object }).GetObject().(*u.Unstructured)
	steps, _, _ := u.NestedSlice(obj.Object, "spec", "steps")
	freight, _, _ := u.NestedString(obj.Object, "spec", "freight")
	if len(steps) != 1 || freight != "approved" {
		t.Fatal(obj)
	}
	targets, _, _ := u.NestedSlice(steps[0].(map[string]any), "config", "apps")
	if len(targets) != 2 {
		t.Fatal(obj)
	}
	for _, target := range targets {
		sources, _, _ := u.NestedSlice(target.(map[string]any), "sources")
		source := sources[0].(map[string]any)
		if source["desiredRevision"] != "new" || source["updateTargetRevision"] != false {
			t.Fatal(source)
		}
	}

	// A classic Stage stores empty desired revisions and no release branch.
	health["config"] = map[string]any{"apps": []any{map[string]any{"name": "shared", "namespace": "argocd", "desiredRevisions": []any{"", ""}}}}
	ctx = gitops.WithHandoff(ctx, &gitops.Handoff{Targets: map[string][]string{"shared": {"east", "west"}}})
	legacy := gitops.ReleaseConfigRevision{Project: "demo", Stage: "test"}
	if err := recheckRelease(ctx, client, "wrong", legacy); err == nil {
		t.Fatal("accepted foreign repo")
	}
	if err := recheckRelease(ctx, client, "git", legacy); err != nil {
		t.Fatal(err)
	}
	actions = client.Actions()
	obj = actions[len(actions)-1].(kt.CreateAction).GetObject().(*u.Unstructured)
	steps, _, _ = u.NestedSlice(obj.Object, "spec", "steps")
	freight, _, _ = u.NestedString(obj.Object, "spec", "freight")
	if len(steps) != 1 || freight != "approved" || !strings.HasPrefix(obj.GetName(), "test.") {
		t.Fatal(obj)
	}
	targets, _, _ = u.NestedSlice(steps[0].(map[string]any), "config", "apps")
	if len(targets) != 2 {
		t.Fatal(targets)
	}
	for _, target := range targets {
		if len(target.(map[string]any)) != 2 {
			t.Fatal(target)
		}
	}
}
