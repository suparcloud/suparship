package kube

import (
	"context"
	"errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
	"testing"
)

func TestNotifyImageBuild(t *testing.T) {
	for _, tc := range []struct {
		name, repository, tag, pattern string
		ignored                        []any
		match, fail                    bool
	}{
		{name: "matching SHA", repository: "ghcr.io/acme/app", tag: "abc1234", pattern: "^[0-9a-f]{7}$", match: true},
		{name: "wrong tag", repository: "ghcr.io/acme/app", tag: "latest", pattern: "^[0-9a-f]{7}$"},
		{name: "wrong repo", repository: "ghcr.io/acme/other", tag: "abc1234", pattern: "^[0-9a-f]{7}$"},
		{name: "custom pattern", repository: "ghcr.io/acme/app", tag: "release-123", pattern: "^release-", match: true},
		{name: "no filter", repository: "ghcr.io/acme/app", tag: "latest", match: true},
		{name: "ignored tag", repository: "ghcr.io/acme/app", tag: "latest", ignored: []any{"latest"}},
		{name: "invalid regex", repository: "ghcr.io/acme/app", tag: "latest", pattern: "[", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			image := map[string]any{"repoURL": "ghcr.io/acme/app", "allowTags": tc.pattern}
			if tc.ignored != nil {
				image["ignoreTags"] = tc.ignored
			}
			warehouse := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Warehouse", "metadata": map[string]any{"name": "app", "namespace": testKargoNS, "annotations": map[string]any{"keep": "value"}}, "spec": map[string]any{"subscriptions": []any{map[string]any{"image": image}}}}}
			store, dyn := newKargoStore(t, warehouse)
			matched, err := store.NotifyImageBuild(context.Background(), "voiceai", "app", tc.repository, tc.tag)
			if matched != tc.match || (err != nil) != tc.fail {
				t.Fatalf("matched=%v err=%v", matched, err)
			}
			got, err := dyn.Resource(kargoWarehouseGVR).Namespace(testKargoNS).Get(context.Background(), "app", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if (got.GetAnnotations()["kargo.akuity.io/refresh"] != "") != tc.match {
				t.Fatal("unexpected refresh annotation")
			}
			if got.GetAnnotations()["keep"] != "value" {
				t.Fatal("existing annotation lost")
			}
			for _, action := range dyn.Actions() {
				if action.GetVerb() == "patch" && !tc.match {
					t.Fatal("nonmatching image caused mutation")
				}
			}
		})
	}
}

func TestNotifyImageBuildMissingWarehouse(t *testing.T) {
	store, _ := newKargoStore(t)
	if matched, err := store.NotifyImageBuild(context.Background(), "voiceai", "missing", "repo", "tag"); matched || err == nil {
		t.Fatalf("matched=%v err=%v", matched, err)
	}
}

func TestNotifyImageBuildPatchFailure(t *testing.T) {
	warehouse := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Warehouse", "metadata": map[string]any{"name": "app", "namespace": testKargoNS}, "spec": map[string]any{"subscriptions": []any{map[string]any{"image": map[string]any{"repoURL": "repo"}}}}}}
	store, dyn := newKargoStore(t, warehouse)
	dyn.PrependReactor("patch", "warehouses", func(k8stesting.Action) (bool, k8sruntime.Object, error) { return true, nil, errors.New("unavailable") })
	if matched, err := store.NotifyImageBuild(context.Background(), "voiceai", "app", "repo", "latest"); matched || err == nil {
		t.Fatalf("matched=%v err=%v", matched, err)
	}
}
