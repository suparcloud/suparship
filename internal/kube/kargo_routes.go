package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Both Projects must agree on the binding before a source application can
// submit Promotions to a different namespace.
func (s *KargoStore) DeliveryRoutes(ctx context.Context, scope string) (map[string]string, error) {
	return s.routesFor(ctx, scope, "", "")
}

func (s *KargoStore) routesFor(ctx context.Context, scope, application, stage string) (map[string]string, error) {
	if s == nil || s.dynamic == nil {
		return nil, nil
	}
	gvr := kargoStageGVR.GroupVersion().WithResource("projects")
	projects := s.dynamic.Resource(gvr)
	src, err := projects.Get(ctx, kargoNamespaceForProject(scope), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for key := range src.GetAnnotations() {
		if owner, ok := strings.CutPrefix(key, "suparship.io/hold-"); ok && (owner == application || strings.HasPrefix(stage, owner+"-")) {
			return nil, fmt.Errorf("delivery paused for %s", owner)
		}
	}
	raw := src.GetAnnotations()["suparship.io/delivery-routes"]
	if raw == "" {
		return nil, nil
	}
	var routes map[string]string
	if err := json.Unmarshal([]byte(raw), &routes); err != nil {
		return nil, err
	}
	for app, target := range routes {
		if (application != "" && application != app) || (stage != "" && !strings.HasPrefix(stage, app+"-")) {
			delete(routes, app)
			continue
		}
		if len(validation.IsDNS1123Label(app)) != 0 || len(validation.IsDNS1123Label(kargoNamespaceForProject(target))) != 0 || target == scope {
			return nil, fmt.Errorf("invalid delivery route for %s", app)
		}
		dst, err := projects.Get(ctx, kargoNamespaceForProject(target), metav1.GetOptions{})
		if err != nil {
			return nil, err
		}
		// Credentials may be provisioned during the hold. Block release operations until seeded.
		if (application != "" || stage != "") && dst.GetAnnotations()["suparship.io/delivery-hold"] != "" {
			return nil, fmt.Errorf("delivery transfer pending for %s", app)
		}
		if dst.GetDeletionTimestamp() != nil || dst.GetAnnotations()["suparship.io/source-application"] != scope+"/"+app {
			return nil, fmt.Errorf("unexpected delivery owner for %s", target)
		}
	}
	return routes, nil
}

func (s *KargoStore) deliveryNamespace(ctx context.Context, scope, app, stage string) (string, error) {
	routes, err := s.routesFor(ctx, scope, app, stage)
	if err != nil {
		return "", err
	}
	if app != "" {
		if target := routes[app]; target != "" {
			return kargoNamespaceForProject(target), nil
		}
	} else {
		// Stage-only lookups must match a resource owned by this exact application.
		for candidate, target := range routes {
			if !strings.HasPrefix(stage, candidate+"-") {
				continue
			}
			ns := kargoNamespaceForProject(target)
			obj, err := s.dynamic.Resource(kargoStageGVR).Namespace(ns).Get(ctx, stage, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			if obj.GetLabels()["suparship.io/app"] == candidate && obj.GetLabels()["suparship.io/project"] == scope {
				return ns, nil
			}
		}
	}
	return kargoNamespaceForProject(scope), nil
}
