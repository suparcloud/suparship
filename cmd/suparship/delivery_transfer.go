package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
)

func (a *gitOpsPublisherAdapter) EnsureDeliveryProject(ctx context.Context, name string) error {
	return a.inner.EnsureDeliveryProject(ctx, name)
}
func (a *gitOpsPublisherAdapter) TransferDelivery(ctx context.Context, scope, app, target string, reverse bool, head string) error {
	return a.inner.TransferDelivery(ctx, scope, app, target, reverse, head)
}

func checkDelivery(ctx context.Context, c dynamic.Interface, d *gitops.DeliveryTransfer, credentials func(string) error) error {
	g := schema.GroupVersion{Group: "kargo.akuity.io", Version: "v1alpha1"}
	from, to := gitops.KargoNamespaceForProject(d.From), gitops.KargoNamespaceForProject(d.To)
	get := func(resource, ns, name string) (*u.Unstructured, error) {
		return c.Resource(g.WithResource(resource)).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	}
	parents := []string{"suparship-apps"}
	for stage := range d.Stages {
		parents = append(parents, strings.TrimPrefix(stage, d.App+"-")+"-composed")
	}
	refresh := kube.NewArgoCDStatusReaderFromDynamic(c, "")
	_ = refresh.RefreshAppsByName(ctx, parents)
	provisioned := false
	submitted := map[string]bool{}
	return wait.PollUntilContextCancel(ctx, 3*time.Second, true, func(ctx context.Context) (bool, error) {
		source, err := get("projects", "", gitops.KargoNamespaceForProject(d.Scope))
		if err != nil {
			return false, err
		}
		if source.GetAnnotations()["suparship.io/hold-"+d.App] == "" {
			return false, nil
		}
		ns := from
		if d.Moved {
			ns = to
		}
		if ns != gitops.KargoNamespaceForProject(d.Scope) {
			project, err := get("projects", "", ns)
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if project.GetAnnotations()["suparship.io/source-application"] != d.Scope+"/"+d.App {
				return false, errors.New("delivery project owner changed")
			}
		}
		if !d.Moved && to != gitops.KargoNamespaceForProject(d.Scope) {
			project, err := get("projects", "", to)
			if err == nil && project.GetAnnotations()["suparship.io/source-application"] != d.Scope+"/"+d.App {
				return false, errors.New("Kargo project already exists")
			}
			if err != nil && !apierrors.IsNotFound(err) {
				return false, err
			}
		}
		cfg, err := get("projectconfigs", ns, ns)
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		policies, _, _ := u.NestedSlice(cfg.Object, "spec", "promotionPolicies")
		for _, raw := range policies {
			policy, _ := raw.(map[string]any)
			name, _ := policy["stage"].(string)
			if _, ok := d.Stages[name]; ok && policy["autoPromotionEnabled"] == true {
				return false, nil
			}
		}
		if d.Moved && !provisioned {
			if err = credentials(ns); err != nil {
				return false, err
			}
			provisioned = true
		}
		ready := true
		for name, freight := range d.Stages {
			if d.Moved {
				if _, err = get("stages", from, name); !apierrors.IsNotFound(err) {
					return false, err
				}
			}
			stage, err := get("stages", ns, name)
			if apierrors.IsNotFound(err) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if stage.GetLabels()["suparship.io/app"] != d.App || stage.GetLabels()["suparship.io/project"] != d.Scope {
				return false, errors.New("stage ownership changed")
			}
			if pending, _, _ := u.NestedMap(stage.Object, "status", "currentPromotion"); len(pending) > 0 {
				return false, nil
			}
			last, _, _ := u.NestedMap(stage.Object, "status", "lastPromotion")
			current, _, _ := u.NestedString(last, "freight", "name")
			phase, _, _ := u.NestedString(last, "status", "phase")
			if !d.Moved {
				if len(last) > 0 && (phase != "Succeeded" || current == "") {
					return false, fmt.Errorf("unverified source promotion on %s", name)
				}
				if current != "" && !deliveryReady(stage) {
					return false, nil
				}
				list, e := c.Resource(g.WithResource("promotions")).Namespace(from).List(ctx, metav1.ListOptions{LabelSelector: "kargo.akuity.io/stage=" + name})
				if e != nil {
					return false, e
				}
				for _, item := range list.Items {
					status, _, _ := u.NestedString(item.Object, "status", "phase")
					switch status {
					case "", "Pending", "Running":
						return false, nil
					}
				}
				d.Stages[name] = current
				continue
			}
			if len(last) > 0 {
				if current != freight || phase == "Failed" || phase == "Errored" {
					return false, fmt.Errorf("check promotion on %s", name)
				}
				if phase != "Succeeded" || !deliveryReady(stage) {
					ready = false
				}
				continue
			}
			if freight == "" {
				continue
			}
			ready = false
			if submitted[name] {
				continue
			}
			// Respect upstream verification even when staging and production
			// are currently pinned to different releases.
			requests, _, _ := u.NestedSlice(stage.Object, "spec", "requestedFreight")
			blocked := false
			for _, raw := range requests {
				req, _ := raw.(map[string]any)
				upstream, _, _ := u.NestedStringSlice(req, "sources", "stages")
				for _, prev := range upstream {
					if d.Stages[prev] == "" {
						continue
					}
					parent, e := get("stages", to, prev)
					if apierrors.IsNotFound(e) {
						blocked = true
						continue
					}
					if e != nil {
						return false, e
					}
					if !deliveryReady(parent) {
						blocked = true
					}
				}
			}
			if blocked {
				continue
			}
			fr, err := get("freights", to, freight)
			if apierrors.IsNotFound(err) {
				old, e := get("freights", from, freight)
				if e != nil {
					return false, e
				}
				origin, _, _ := u.NestedString(old.Object, "origin", "name")
				if origin != d.App {
					return false, errors.New("unexpected Freight origin")
				}
				delete(old.Object, "status")
				delete(old.Object, "alias")
				old.Object["metadata"] = map[string]any{"name": freight, "namespace": to}
				_, err = c.Resource(g.WithResource("freights")).Namespace(to).Create(ctx, old, metav1.CreateOptions{})
				if apierrors.IsAlreadyExists(err) {
					err = nil
				}
				return false, err
			}
			if err != nil {
				return false, err
			}
			origin, _, _ := u.NestedString(fr.Object, "origin", "name")
			if origin != d.App {
				return false, errors.New("destination Freight mismatch")
			}
			ok, err := seedDelivery(ctx, c, stage, freight)
			if err != nil {
				return false, err
			}
			submitted[name] = ok
		}
		return ready, nil
	})
}

// Seed health from the destination's authorized Applications only. Never
// execute the Stage's git, yaml, or image update steps during a transfer.
func seedDelivery(ctx context.Context, c dynamic.Interface, stage *u.Unstructured, freight string) (bool, error) {
	ns, name := stage.GetNamespace(), stage.GetName()
	steps, _, _ := u.NestedSlice(stage.Object, "spec", "promotionTemplate", "spec", "steps")
	var targets []any
	for _, raw := range steps {
		step, _ := raw.(map[string]any)
		if step["uses"] != "argocd-update" {
			continue
		}
		apps, _, _ := u.NestedSlice(step, "config", "apps")
		for _, item := range apps {
			target, _ := item.(map[string]any)
			appName, _ := target["name"].(string)
			if appName == "" || target["namespace"] != "argocd" {
				return false, errors.New("unexpected Argo target")
			}
			app, err := c.Resource(schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}).Namespace("argocd").Get(ctx, appName, metav1.GetOptions{})
			if err != nil {
				return false, err
			}
			health, _, _ := u.NestedString(app.Object, "status", "health", "status")
			sync, _, _ := u.NestedString(app.Object, "status", "sync", "status")
			if app.GetAnnotations()["kargo.akuity.io/authorized-stage"] != ns+":"+name || health != "Healthy" || sync != "Synced" || app.GetDeletionTimestamp() != nil {
				return false, nil
			}
			targets = append(targets, map[string]any{"name": appName, "namespace": "argocd"})
		}
	}
	if len(targets) == 0 {
		return false, errors.New("missing delivery targets")
	}
	promotions := c.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "promotions"}).Namespace(ns)
	pending, err := promotions.List(ctx, metav1.ListOptions{LabelSelector: "kargo.akuity.io/stage=" + name})
	if err != nil {
		return false, err
	}
	for _, item := range pending.Items {
		if item.GetLabels()["suparship.io/transfer"] == string(stage.GetUID()) {
			return true, nil
		}
	}
	step := map[string]any{"uses": "argocd-update", "config": map[string]any{"apps": targets}}
	id := fmt.Sprintf("%s.%s.%.7s", name, strings.ToLower(ulid.Make().String()), freight)
	obj := &u.Unstructured{Object: map[string]any{"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Promotion", "metadata": map[string]any{"name": id, "namespace": ns, "labels": map[string]any{"kargo.akuity.io/stage": name, "suparship.io/transfer": string(stage.GetUID())}}, "spec": map[string]any{"stage": name, "freight": freight, "steps": []any{step}}}}
	_, err = promotions.Create(ctx, obj, metav1.CreateOptions{})
	return err == nil, err
}

func deliveryReady(stage *u.Unstructured) bool {
	conditions, _, _ := u.NestedSlice(stage.Object, "status", "conditions")
	for _, raw := range conditions {
		cond, _ := raw.(map[string]any)
		if cond["type"] == "Ready" {
			return cond["status"] == "True"
		}
	}
	return false
}
