package releaseops

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/kube"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
)

func TestLeaseFencing(t *testing.T) {
	ctx := context.Background()
	client := dynfake.NewSimpleDynamicClient(runtime.NewScheme())
	a := kube.ProjectReleaseBinding{Project: "demo", Stage: "prod", Promotion: "first"}
	b := a
	b.Promotion = "next"
	for i := 0; i < 2; i++ {
		if err := reserve(ctx, client, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := reserve(ctx, client, b); !errors.Is(err, errReserved) {
		t.Fatal(err)
	}
	other := b
	other.Stage = "staging"
	if err := reserve(ctx, client, other); err != nil {
		t.Fatal(err)
	}
	leases := client.Resource(leaseGVR).Namespace("kargo-demo")
	current, err := leases.Get(ctx, leaseName(a), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = unstructured.SetNestedField(current.Object, time.Now().Add(-time.Hour).Format(time.RFC3339), "spec", "acquireTime"); err != nil {
		t.Fatal(err)
	}
	if _, err = leases.Update(ctx, current, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	promos := client.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "promotions"}).Namespace("kargo-demo")
	first, err := promos.Create(ctx, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Promotion", "metadata": map[string]any{"name": "first", "namespace": "kargo-demo"}, "status": map[string]any{"phase": "Running"}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err = reserve(ctx, client, b); !errors.Is(err, errReserved) {
		t.Fatal("stole active promotion", err)
	}
	first.Object["status"] = map[string]any{"phase": "Succeeded"}
	if _, err = promos.Update(ctx, first, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = reserve(ctx, client, b); err != nil {
		t.Fatal(err)
	}
	if err = checkHolder(ctx, client, a); !errors.Is(err, errReserved) {
		t.Fatal("old callback was not fenced", err)
	}
	if err = checkHolder(ctx, client, b); err != nil {
		t.Fatal(err)
	}
}
