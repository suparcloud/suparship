package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/suparcloud/suparship/internal/gitops"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// Replay only the previous health targets. Never rerun the publisher, choose
// new Freight, or update an Application's targetRevision on a config save.
var errStageChanged = errors.New("stage changed during release check")

// Controller status updates can race the Argo reads. Repeat every ownership
// and revision check against a fresh Stage before trying to create a Promotion.
func recheckRelease(ctx context.Context, client dynamic.Interface, repo string, rev gitops.ReleaseConfigRevision) error {
	for attempt := 0; ; attempt++ {
		err := checkReleaseOnce(ctx, client, repo, rev)
		if !errors.Is(err, errStageChanged) || attempt >= 3 {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 150 * time.Millisecond):
		}
	}
}
func checkReleaseOnce(ctx context.Context, client dynamic.Interface, repo string, rev gitops.ReleaseConfigRevision) error {
	ns := gitops.KargoNamespaceForProject(rev.Project)
	group := schema.GroupVersion{Group: "kargo.akuity.io", Version: "v1alpha1"}
	stages := client.Resource(group.WithResource("stages")).Namespace(ns)
	stage, err := stages.Get(ctx, rev.Stage, metav1.GetOptions{})
	if err != nil {
		return err
	}
	handoff := gitops.CurrentHandoff(ctx)
	original := handoff != nil && rev.Commit == "" && rev.Parent == "" && rev.Branch == ""
	last, _, _ := u.NestedMap(stage.Object, "status", "lastPromotion")
	freight, _, _ := u.NestedString(last, "freight", "name")
	phase, _, _ := u.NestedString(last, "status", "phase")
	checks, _, _ := u.NestedSlice(last, "status", "healthChecks")
	if original && len(last) == 0 {
		return nil
	}
	if current, _, _ := u.NestedMap(stage.Object, "status", "currentPromotion"); len(current) > 0 {
		return errors.New("promotion in progress")
	}
	if phase != "Succeeded" || freight == "" || len(checks) != 1 {
		return errors.New("no successful checked promotion")
	}
	check, _ := checks[0].(map[string]any)
	apps, _, _ := u.NestedSlice(check, "config", "apps")
	if check["uses"] != "argocd-update" || len(apps) == 0 {
		return errors.New("missing Argo health targets")
	}
	var targets []any
	seen := map[string]bool{}
	changed := false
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
		names := []string{name}
		if handoff != nil && len(handoff.Targets[name]) > 0 {
			names = handoff.Targets[name]
			if len(names) != 1 || names[0] != name {
				changed = true
			}
		}
		for _, name := range names {
			if seen[name] {
				continue
			}
			seen[name] = true
			app, err := client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace("argocd").Get(ctx, name, metav1.GetOptions{})
			if err != nil {
				return err
			}
			sources, _, _ := u.NestedSlice(app.Object, "spec", "sources")
			if original {
				if app.GetAnnotations()["kargo.akuity.io/authorized-stage"] != ns+":"+rev.Stage || app.GetDeletionTimestamp() != nil {
					return errors.New("release ownership changed")
				}
				if len(sources) == 0 {
					source, _, _ := u.NestedMap(app.Object, "spec", "source")
					if app.GetAnnotations()["suparship.io/validation-idle"] != "true" || source["repoURL"] != repo {
						return errors.New("unexpected idle source")
					}
				}
				for _, raw := range sources {
					src, _ := raw.(map[string]any)
					if src["repoURL"] != repo {
						return errors.New("release source changed")
					}
				}
				targets = append(targets, map[string]any{"name": name, "namespace": "argocd"})
				continue
			}
			if len(sources) == 0 || (handoff == nil && len(sources) != len(revisions)) || app.GetAnnotations()["kargo.akuity.io/authorized-stage"] != ns+":"+rev.Stage {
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
	}
	if original && !changed {
		return nil
	}
	current, err := stages.Get(ctx, rev.Stage, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if current.GetResourceVersion() != stage.GetResourceVersion() {
		return errStageChanged
	}
	step := map[string]any{"uses": "argocd-update", "config": map[string]any{"apps": targets}}
	promotionName := fmt.Sprintf("release-z%020d-%.12s", time.Now().UnixNano(), rev.Commit)
	if original {
		promotionName = fmt.Sprintf("%s.%s.%.7s", rev.Stage, strings.ToLower(ulid.Make().String()), freight)
	}
	promotion := &u.Unstructured{Object: map[string]any{
		"apiVersion": group.String(), "kind": "Promotion",
		"metadata": map[string]any{"name": promotionName, "labels": map[string]any{"kargo.akuity.io/stage": rev.Stage, "suparship.io/project": rev.Project}},
		"spec":     map[string]any{"stage": rev.Stage, "freight": freight, "steps": []any{step}},
	}}
	_, err = client.Resource(group.WithResource("promotions")).Namespace(ns).Create(ctx, promotion, metav1.CreateOptions{})
	return err
}
