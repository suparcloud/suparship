package main

import (
	"context"
	"testing"
	"time"

	pr "github.com/suparcloud/suparship/internal/projectrelease"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestSharedReview(t *testing.T) {
	ctx := context.Background()
	cm := &u.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": approvalConfig, "namespace": "test"}}}
	client := fake.NewSimpleDynamicClient(runtime.NewScheme(), cm)
	a, b := &releaseBridge{client: client, namespace: "test"}, &releaseBridge{client: client, namespace: "test"}
	get := func() *u.Unstructured {
		t.Helper()
		obj, err := b.cm().Get(ctx, approvalConfig, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return obj
	}
	s := &runnerStage{owner: pr.Ownership{Project: "demo"}}
	v := runnerReview{ID: "expired", Expires: time.Now().UTC().Add(-time.Minute)}
	save := func() {
		t.Helper()
		if err := a.saveReview(ctx, s, v); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if _, err := b.claimReview(ctx, get(), s, v); err == nil {
		t.Fatal("accepted expired review")
	}
	v.Expires = time.Now().UTC().Add(time.Minute)
	v.ID = "old"
	save()
	old := v
	v.ID = "new"
	save()
	if _, err := b.claimReview(ctx, get(), s, old); err == nil {
		t.Fatal("accepted superseded plan")
	}
	s.warehouse = "changed"
	if _, err := b.claimReview(ctx, get(), s, v); err == nil {
		t.Fatal("accepted changed scope")
	}
	s.warehouse = ""
	claim, err := b.claimReview(ctx, get(), s, v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.claimReview(ctx, get(), s, v); err == nil {
		t.Fatal("duplicate claim")
	}
	if err := a.saveReview(ctx, s, old); err == nil {
		t.Fatal("overwrote active claim")
	}
	claim.ClaimUntil = time.Now().UTC().Add(-time.Second)
	if err := b.writeReview(ctx, get(), "demo", claim); err != nil {
		t.Fatal(err)
	}
	next, err := a.claimReview(ctx, get(), s, v)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.publishApproval(ctx, "demo", claim, "stale"); err == nil {
		t.Fatal("accepted lost claim")
	}
	if err := a.publishApproval(ctx, "demo", next, "approved"); err != nil {
		t.Fatal(err)
	}
	if err := a.publishApproval(ctx, "demo", next, "replay"); err == nil {
		t.Fatal("accepted replay")
	}
	data, _, err := u.NestedStringMap(get().Object, "data")
	if err != nil || len(data) != 1 || data["workspace-demo.json"] != "approved" {
		t.Fatalf("handoff %v %v", data, err)
	}

	// Another writer may publish while this server records the Git manifest.
	v.ID = "followup"
	save()
	followup, err := a.claimReview(ctx, get(), s, v)
	if err != nil {
		t.Fatal(err)
	}
	changed := get()
	if err := u.SetNestedField(changed.Object, "other", "data", "workspace-demo.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.cm().Update(ctx, changed, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := a.publishApproval(ctx, "demo", followup, "overwrite"); err == nil {
		t.Fatal("overwrote a concurrent approval")
	}
}
