package releaseops

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
)

func TestPromotionIdentityOrderingAndRecovery(t *testing.T) {
	ctx := context.Background()
	ns := "kargo-demo"
	// The latest observed Promotion may have been removed by garbage
	// collection and may be ahead of this process's wall clock.
	prior := sortablePromotionName(uint64(time.Now().Add(time.Hour).UnixNano()), "prior")
	stage := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Stage", "metadata": map[string]any{"namespace": ns, "name": "prod"}, "status": map[string]any{"lastPromotion": map[string]any{"name": prior}}}}
	client := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{promotionsGVR: "PromotionList"}, stage)
	a := Approval{}
	a.Request.Project = "demo"
	a.Request.Operation = "new"
	a.Stage = "prod"
	b, err := allocatePromotion(ctx, client, a.binding(""))
	if err != nil || b.Promotion <= prior || !a.ownsPromotionName(b.Promotion) {
		t.Fatal(b.Promotion, prior, err)
	}
	again, err := allocatePromotion(ctx, client, a.binding(""))
	if err != nil || again.Promotion != b.Promotion {
		t.Fatal("crash recovery changed name", again.Promotion, err)
	}
	other := a
	other.Request.Operation = "other"
	if _, err = allocatePromotion(ctx, client, other.binding("")); !errors.Is(err, errReserved) {
		t.Fatal("competing reservation accepted", err)
	}
	// Terminal previous operation permits the next identity; allocation may
	// not reuse a lower lexical value even when clock times are equal.
	promotions := client.Resource(promotionsGVR).Namespace(ns)
	_, err = promotions.Create(ctx, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Promotion", "metadata": map[string]any{"name": b.Promotion, "namespace": ns}, "spec": map[string]any{"stage": "prod"}, "status": map[string]any{"phase": "Succeeded"}}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	next, err := allocatePromotion(ctx, client, other.binding(""))
	if err != nil || next.Promotion <= b.Promotion {
		t.Fatal("nonmonotonic allocation", next.Promotion, b.Promotion, err)
	}
	if !strings.HasPrefix(next.Promotion, "release-z") {
		t.Fatal(next.Promotion)
	}
	legacy := a.binding("").Promotion
	if !a.ownsPromotionName(legacy) {
		t.Fatal("legacy identity rejected")
	}
}

func TestSequenceAfterConfigRechecks(t *testing.T) {
	for _, prior := range []string{"release-z01797857372453437690-e1bb24a3e1f2", "release-z01797857198000000000-prod"} {
		next, err := nextPromotionName(time.Unix(100, 0), "new", []string{prior})
		if err != nil || next <= prior {
			t.Fatalf("failed ordering after %s: %v", prior, err)
		}
	}
}
