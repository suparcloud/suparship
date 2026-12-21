package releaseops

import (
	"context"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/kube"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
)

func TestReleaseRefreshOnlyOnceAndOnlyCurrent(t *testing.T) {
	ctx := context.Background()
	b := kube.ProjectReleaseBinding{Project: "demo", Stage: "release-test", Warehouse: "images", ReleaseCommit: "revision", Promotion: "current"}
	for _, tt := range []struct {
		kind, name, last string
		age              time.Duration
		patches          int
	}{
		{"Stage", b.Stage, b.Promotion, time.Minute, 1},
		{"Stage", b.Stage, "newer", time.Minute, 0},
		{"Stage", b.Stage, b.Promotion, time.Second, 0},
		{"Warehouse", b.Warehouse, "", 0, 1},
	} {
		obj := &u.Unstructured{Object: map[string]any{"kind": tt.kind, "apiVersion": "kargo.akuity.io/v1alpha1"}}
		obj.SetName(tt.name)
		obj.SetNamespace("kargo-demo")
		obj.SetResourceVersion("22")
		if tt.kind == "Stage" {
			u.SetNestedField(obj.Object, tt.last, "status", "lastPromotion", "name")
			u.SetNestedField(obj.Object, time.Now().Add(-tt.age).Format(time.RFC3339Nano), "status", "lastPromotion", "status", "finishedAt")
		}
		cl := fake.NewSimpleDynamicClient(runtime.NewScheme(), obj)
		for i := 0; i < 2; i++ {
			if err := refreshRelease(ctx, cl, b, tt.kind == "Warehouse"); err != nil {
				t.Fatal(err)
			}
		}
		count := 0
		for _, a := range cl.Actions() {
			if a.GetVerb() == "patch" {
				count++
			}
		}
		if count != tt.patches {
			t.Errorf("%v got %d refreshes", tt, count)
		}
		if tt.kind == "Stage" {
			stage, err := cl.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "stages"}).Namespace("kargo-demo").Get(ctx, b.Stage, metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			last, _, _ := u.NestedString(stage.Object, "status", "lastPromotion", "name")
			if last != tt.last {
				t.Fatal("changed controller status")
			}
		}
	}
}
