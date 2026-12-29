package main

import (
	"context"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/gitops"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestReconcileHandoff(t *testing.T) {
	const parent = "staging-composed"
	h := &gitops.Handoff{Old: map[string]string{"shared": parent}, New: map[string]string{"shared-api": parent}}
	app := func(name string) *u.Unstructured {
		a := &u.Unstructured{Object: map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Application"}}
		a.SetNamespace("argocd")
		a.SetName(name)
		a.SetLabels(map[string]string{"argocd.argoproj.io/instance": parent})
		return a
	}
	old, next := app("shared"), app("shared-api")
	old.SetAnnotations(map[string]string{"suparship.io/ownership-handoff": "{}"})
	check := func(after, want bool, objects ...runtime.Object) {
		t.Helper()
		client := fake.NewSimpleDynamicClient(runtime.NewScheme(), objects...)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if err := reconcileHandoff(ctx, client, h, after); (err == nil) != want {
			t.Fatalf("after=%t want success=%t error=%v", after, want, err)
		}
	}
	check(false, true, old)
	check(false, false, old, next)
	check(true, true, next)
	for _, child := range []*u.Unstructured{old, next} {
		annotations := child.GetAnnotations()
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations["argocd.argoproj.io/tracking-id"] = parent + ":argoproj.io/Application:argocd/" + child.GetName()
		child.SetAnnotations(annotations)
	}
	check(false, true, old)
	check(true, true, next)
	old.SetLabels(nil)
	next.SetLabels(nil)
	check(false, true, old)
	check(true, true, next)
	for _, id := range []string{
		"",
		"staging-composed",
		"other:argoproj.io/Application:argocd/shared-api",
		"staging-composed:argoproj.io/Application:argocd/shared",
		"staging-composed:argoproj.io/Application:other/shared-api",
		"staging-composed:apps/Deployment:argocd/shared-api",
	} {
		invalid := next.DeepCopy()
		invalid.SetAnnotations(map[string]string{"argocd.argoproj.io/tracking-id": id})
		check(true, false, invalid)
		invalid.SetLabels(map[string]string{"argocd.argoproj.io/instance": parent})
		check(true, false, invalid)
	}
	missing := next.DeepCopy()
	missing.SetAnnotations(nil)
	check(true, false, missing)
	check(true, false, old, next)
	next.SetLabels(map[string]string{"argocd.argoproj.io/instance": "other"})
	check(true, false, next)
	old.SetFinalizers([]string{gitops.ArgoCDResourcesFinalizer})
	check(false, false, old)
	old.SetFinalizers(nil)
	old.Object["spec"] = map[string]any{"syncPolicy": map[string]any{"automated": map[string]any{}}}
	check(false, false, old)
}

func TestDedicatedProjectPreflight(t *testing.T) {
	h := &gitops.Handoff{Project: "notes", ProjectOwner: "demo/notes", Preflight: true, Restoring: true, Old: map[string]string{"notes-east-db": "staging-composed"}}
	project := &u.Unstructured{Object: map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "AppProject"}}
	project.SetName(h.Project)
	project.SetNamespace("argocd")
	project.SetAnnotations(map[string]string{"suparship.io/source-application": h.ProjectOwner})
	app := &u.Unstructured{Object: map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "spec": map[string]any{"project": h.Project}}}
	app.SetNamespace("argocd")
	app.SetLabels(map[string]string{"argocd.argoproj.io/instance": "staging-composed"})
	for _, name := range []string{"notes-east-db", "unrelated"} {
		app.SetName(name)
		client := fake.NewSimpleDynamicClient(runtime.NewScheme(), project, app)
		err := reconcileHandoff(context.Background(), client, h, false)
		if (err == nil) != (name == "notes-east-db") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestInPlaceProjectHandoff(t *testing.T) {
	const name, parent = "notes-east-db", "staging-composed"
	h := &gitops.Handoff{Project: "notes", ProjectOwner: "demo/notes", Old: map[string]string{name: parent}, New: map[string]string{name: parent}}
	project := &u.Unstructured{Object: map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "AppProject"}}
	project.SetName(h.Project)
	project.SetNamespace("argocd")
	project.SetAnnotations(map[string]string{"suparship.io/source-application": h.ProjectOwner})
	app := &u.Unstructured{Object: map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "spec": map[string]any{"project": "demo"}}}
	app.SetNamespace("argocd")
	app.SetName(name)
	app.SetLabels(map[string]string{"argocd.argoproj.io/instance": parent})
	app.SetAnnotations(map[string]string{"suparship.io/ownership-handoff": "{}"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	check := func(after bool) {
		t.Helper()
		client := fake.NewSimpleDynamicClient(runtime.NewScheme(), app, project)
		if err := reconcileHandoff(ctx, client, h, after); err != nil {
			t.Fatal(err)
		}
	}
	check(false)
	app.SetAnnotations(nil)
	app.SetLabels(map[string]string{"argocd.argoproj.io/instance": parent, gitops.NativeProjectLabel: h.Project})
	app.Object["spec"] = map[string]any{"project": h.Project}
	check(true)
}
