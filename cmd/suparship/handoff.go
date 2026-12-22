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
	refresh := kube.NewArgoCDStatusReaderFromDynamic(client, "")
	parents := map[string]bool{}
	for _, parent := range h.Old {
		parents[parent] = true
	}
	if after {
		parents["suparship-apps"] = true
	}
	if !after {
		for name := range h.New {
			if _, err := apps.Get(ctx, name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				return fmt.Errorf("cannot claim existing Application %s", name)
			}
		}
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
		for name, parent := range h.Old {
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
