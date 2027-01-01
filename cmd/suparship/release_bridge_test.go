package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	pr "github.com/suparcloud/suparship/internal/projectrelease"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestRunnerDisabledLeavesClassicAvailable(t *testing.T) {
	h := newReleaseBridge(nil)
	for _, method := range []string{"GET", "POST"} {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(method, "/runner", nil))
		if method == "GET" && (w.Code != 200 || !strings.Contains(w.Body.String(), `"enrolled":false`)) {
			t.Fatal(w.Body.String())
		}
		if method == "POST" && w.Code != 409 {
			t.Fatal("disabled write")
		}
	}
}

func TestRunnerGateChecksAllTargetsAtDeploymentRevision(t *testing.T) {
	const head = "deployment"
	const repo = "https://example.invalid/gitops.git"
	const branch = "project-releases"
	const tag = "candidate"
	const stageName = "release-staging"
	target := func(name, revision string) any {
		return map[string]any{"Name": "demo-shop-" + name, "health": map[string]any{"status": "Healthy"}, "sync": map[string]any{"status": "Synced", "revisions": []any{revision}}}
	}
	for _, tt := range []struct {
		name    string
		targets []any
		ready   bool
	}{
		{"verified", []any{target("east", head), target("west", head)}, true},
		{"partial", []any{target("east", head)}, false},
		{"mixed commits", []any{target("east", head), target("west", "stale")}, false},
		{"duplicate", []any{target("east", head), target("east", head)}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stage := &u.Unstructured{Object: map[string]any{
				"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Stage",
				"spec": map[string]any{"requestedFreight": []any{map[string]any{"origin": map[string]any{"name": "warehouse"}, "sources": map[string]any{"direct": true}}}},
				"status": map[string]any{"lastPromotion": map[string]any{"freight": map[string]any{"name": tag}},
					"conditions": []any{map[string]any{"type": "Ready", "status": "True", "observedGeneration": int64(2)}},
					"health":     map[string]any{"output": []any{map[string]any{"applicationStatuses": tt.targets}}}},
			}}
			stage.SetName(stageName)
			stage.SetNamespace("kargo-shop")
			stage.SetGeneration(2)
			freight := &u.Unstructured{Object: map[string]any{
				"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Freight",
				"commits": []any{map[string]any{"repoURL": repo, "branch": branch, "id": "verified"}},
				"status":  map[string]any{"verifiedIn": map[string]any{stageName: map[string]any{"verifiedAt": "now"}}},
			}}
			freight.SetName(tag)
			freight.SetNamespace("kargo-shop")
			b := releaseBridge{repo: repo, client: fake.NewSimpleDynamicClient(runtime.NewScheme(), stage, freight)}
			git := func(args ...string) (string, error) {
				switch args[0] {
				case "fetch":
					return "", nil
				case "rev-parse":
					return head, nil
				case "show":
					return `{"project":"shop","services":{}}`, nil
				}
				return "", errors.New("unexpected git command")
			}
			inv := runnerInventory{}
			inv.Plan.SourceProject = "demo"
			inv.Plan.SourceApp = "shop"
			o := pr.Ownership{Project: "shop", Stage: stageName, Environment: "staging", Destination: pr.Destination{ReleaseBranch: branch, Bindings: map[string][]pr.Binding{"svc": {{Path: "envs/staging/_clusters/east/demo/shop/components/api/values.yaml"}, {Path: "envs/staging/_clusters/west/demo/shop/components/api/values.yaml"}}}}}
			got, err := b.stage(context.Background(), git, o, inv)
			if err != nil {
				t.Fatal(err)
			}
			if got.Ready != tt.ready {
				t.Fatalf("ready=%t", got.Ready)
			}
		})
	}
}
