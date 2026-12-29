package main

import (
	"context"
	"fmt"
	"time"

	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// Argo's tracking ID identifies both the parent and the exact child. A copied
// annotation or conflicting instance label must never authorize a handoff.
func ownsApplication(a *u.Unstructured, parent, name string) bool {
	if parent == "" || name == "" || a.GetName() != name || a.GetNamespace() != "argocd" {
		return false
	}
	label, hasLabel := a.GetLabels()["argocd.argoproj.io/instance"]
	if id, ok := a.GetAnnotations()["argocd.argoproj.io/tracking-id"]; ok {
		return id == parent+":argoproj.io/Application:argocd/"+name && (!hasLabel || label == parent)
	}
	return label == parent
}

func reconcileHandoff(ctx context.Context, client dynamic.Interface, h *gitops.Handoff, after bool) error {
	apps := client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace("argocd")
	projects := client.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "appprojects"}).Namespace("argocd")
	if h.Preflight {
		existing, err := apps.List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, a := range existing.Items {
			project, _, _ := u.NestedString(a.Object, "spec", "project")
			if project == h.Project && (!h.Restoring || h.Old[a.GetName()] == "") {
				return fmt.Errorf("AppProject %s referenced by unrelated Application %s", project, a.GetName())
			}
		}
		project, err := projects.Get(ctx, h.Project, metav1.GetOptions{})
		if err != nil && (!apierrors.IsNotFound(err) || h.Restoring) {
			return err
		}
		if err == nil && (project.GetAnnotations()["suparship.io/source-application"] != h.ProjectOwner || project.GetDeletionTimestamp() != nil) {
			return fmt.Errorf("unexpected AppProject owner for %s", h.Project)
		}
	}
	refresh := kube.NewArgoCDStatusReaderFromDynamic(client, "")
	parents := map[string]bool{}
	for _, parent := range h.Old {
		parents[parent] = true
	}
	if after || h.Project != "" {
		parents["suparship-apps"] = true
	}
	if !after {
		for name := range h.New {
			if h.Project != "" && h.Old[name] != "" && h.Old[name] == h.New[name] {
				continue
			}
			if _, err := apps.Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				return fmt.Errorf("cannot claim existing Application %s", name)
			}
		}
	}
	if h.Preflight {
		return nil
	}
	var names []string
	for parent := range parents {
		names = append(names, parent)
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for attempt := 0; ; attempt++ {
		if attempt%5 == 0 {
			if err := refresh.RefreshAppsByName(ctx, names); err != nil {
				return err
			}
		}
		waiting := ""
		if !after && h.Project != "" {
			project, err := projects.Get(ctx, h.Project, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				waiting = h.Project
			} else if err != nil {
				return err
			} else if project.GetAnnotations()["suparship.io/source-application"] != h.ProjectOwner || project.GetDeletionTimestamp() != nil {
				return fmt.Errorf("unexpected AppProject owner for %s", h.Project)
			}
		}
		for name, parent := range h.Old {
			if after && h.Project != "" && h.New[name] == parent {
				continue
			}
			a, err := apps.Get(ctx, name, metav1.GetOptions{})
			if after && apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return err
			}
			if !ownsApplication(a, parent, name) {
				return fmt.Errorf("unexpected owner for %s", name)
			}
			_, auto, _ := u.NestedMap(a.Object, "spec", "syncPolicy", "automated")
			phase, _, _ := u.NestedString(a.Object, "status", "operationState", "phase")
			if after || len(a.GetFinalizers()) > 0 || auto || a.GetAnnotations()["suparship.io/ownership-handoff"] == "" || a.Object["operation"] != nil || phase == "Running" {
				waiting = name
				break
			}
		}
		if after && waiting == "" {
			for name, parent := range h.New {
				a, err := apps.Get(ctx, name, metav1.GetOptions{})
				if apierrors.IsNotFound(err) {
					waiting = name
					break
				}
				if err != nil {
					return err
				}
				if h.Project != "" && h.Old[name] != "" && a.GetAnnotations()["suparship.io/ownership-handoff"] != "" {
					waiting = name
					break
				}
				if h.Project != "" && !h.Restoring {
					project, _, _ := u.NestedString(a.Object, "spec", "project")
					if project != h.Project || a.GetLabels()[gitops.NativeProjectLabel] != project {
						return fmt.Errorf("wrong project for %s", name)
					}
				}
				if !ownsApplication(a, parent, name) {
					return fmt.Errorf("unexpected new owner for %s", name)
				}
			}
		}
		if waiting == "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for Argo handoff of %s: %w", waiting, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}
