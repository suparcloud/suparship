package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

// NotifyImageBuild checks the published image subscriptions before requesting
// discovery. These contain the resolved app settings, including default tag
// patterns and component image repositories. Kargo remains responsible for
// selecting Freight and executing the configured promotion/verification policy.
func (s *KargoStore) NotifyImageBuild(ctx context.Context, project, app, repository, tag string) (bool, error) {
	deliveryNS, routeErr := s.deliveryNamespace(ctx, project, app, "")
	if routeErr != nil {
		return false, routeErr
	}
	resource := s.dynamic.Resource(kargoWarehouseGVR).Namespace(deliveryNS)
	warehouse, err := resource.Get(ctx, app, metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("get image Warehouse: %w", err)
	}
	subscriptions, _, err := unstructured.NestedSlice(warehouse.Object, "spec", "subscriptions")
	if err != nil {
		return false, err
	}
	matched := false
	for _, raw := range subscriptions {
		subscription, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		image, ok := subscription["image"].(map[string]any)
		if !ok || image["repoURL"] != repository {
			continue
		}
		pattern, _, err := unstructured.NestedString(image, "allowTags")
		if err != nil {
			return false, err
		}
		if pattern != "" {
			re, err := regexp.Compile(pattern)
			if err != nil {
				return false, fmt.Errorf("invalid Warehouse tag pattern: %w", err)
			}
			if !re.MatchString(tag) {
				continue
			}
		}
		ignored, _, err := unstructured.NestedStringSlice(image, "ignoreTags")
		if err != nil {
			return false, err
		}
		skip := false
		for _, value := range ignored {
			if value == tag {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		matched = true
		break
	}
	if !matched {
		return false, nil
	}
	// resourceVersion guards against refreshing a subscription changed since the
	// matching read. The CI caller can retry conflicts and transient failures.
	patch, err := json.Marshal(map[string]any{"metadata": map[string]any{
		"resourceVersion": warehouse.GetResourceVersion(),
		"annotations":     map[string]string{"kargo.akuity.io/refresh": time.Now().UTC().Format(time.RFC3339Nano)},
	}})
	if err != nil {
		return false, err
	}
	_, err = resource.Patch(ctx, app, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return false, fmt.Errorf("refresh image Warehouse: %w", err)
	}
	return true, nil
}
