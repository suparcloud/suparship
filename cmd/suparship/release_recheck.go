package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/suparcloud/suparship/internal/gitops"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// Replay only the previous health targets. Never rerun the publisher, choose
// new Freight, or update an Application's targetRevision on a config save.
func recheckRelease(ctx context.Context, client dynamic.Interface, repo string, rev gitops.ReleaseConfigRevision) error {
	ns := gitops.KargoNamespaceForProject(rev.Project)
	group := schema.GroupVersion{Group: "kargo.akuity.io", Version: "v1alpha1"}
	stages := client.Resource(group.WithResource("stages")).Namespace(ns)
	stage, err := stages.Get(ctx, rev.Stage, metav1.GetOptions{})
	if err != nil {
		return err
	}
	last, _, _ := u.NestedMap(stage.Object, "status", "lastPromotion")
	freight, _, _ := u.NestedString(last, "freight", "name")
	phase, _, _ := u.NestedString(last, "status", "phase")
	checks, _, _ := u.NestedSlice(last, "status", "healthChecks")
	if phase != "Succeeded" || freight == "" || len(checks) != 1 {
		return errors.New("no successful checked promotion")
	}
	check, _ := checks[0].(map[string]any)
	apps, _, _ := u.NestedSlice(check, "config", "apps")
	if check["uses"] != "argocd-update" || len(apps) == 0 {
		return errors.New("missing Argo health targets")
	}
	var targets []any
	for _, item := range apps {
		a, _ := item.(map[string]any)
		name, _, _ := u.NestedString(a, "name")
		revisions, _, _ := u.NestedStringSlice(a, "desiredRevisions")
		if name == "" || a["namespace"] != "argocd" || len(revisions) == 0 {
			return errors.New("invalid Argo target")
		}
		for _, r := range revisions {
			if r != rev.Parent {
				return errors.New("previous promotion is not the configuration parent")
			}
		}
		app, err := client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace("argocd").Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		sources, _, _ := u.NestedSlice(app.Object, "spec", "sources")
		if len(sources) != len(revisions) || app.GetAnnotations()["kargo.akuity.io/authorized-stage"] != ns+":"+rev.Stage {
			return errors.New("release ownership changed")
		}
		for _, s := range sources {
			source, _ := s.(map[string]any)
			if source["repoURL"] != repo || source["targetRevision"] != rev.Branch {
				return errors.New("release source changed")
			}
		}
		targets = append(targets, map[string]any{"name": name, "namespace": "argocd", "sources": []any{map[string]any{"repoURL": repo, "desiredRevision": rev.Commit, "updateTargetRevision": false}}})
	}
	current, err := stages.Get(ctx, rev.Stage, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if current.GetResourceVersion() != stage.GetResourceVersion() {
		return errors.New("stage changed during release check")
	}
	step := map[string]any{"uses": "argocd-update", "config": map[string]any{"apps": targets}}
	promotion := &u.Unstructured{Object: map[string]any{
		"apiVersion": group.String(), "kind": "Promotion",
		"metadata": map[string]any{"name": fmt.Sprintf("release-z%020d-%.12s", time.Now().UnixNano(), rev.Commit), "labels": map[string]any{"kargo.akuity.io/stage": rev.Stage, "suparship.io/project": rev.Project}},
		"spec":     map[string]any{"stage": rev.Stage, "freight": freight, "steps": []any{step}},
	}}
	_, err = client.Resource(group.WithResource("promotions")).Namespace(ns).Create(ctx, promotion, metav1.CreateOptions{})
	return err
}
