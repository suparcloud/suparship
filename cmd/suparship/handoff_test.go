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
