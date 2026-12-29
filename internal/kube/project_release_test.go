package kube

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestBoundProjectRelease(t *testing.T) {
	ctx := context.Background()
	b := ProjectReleaseBinding{
		Project: "voiceai", Promotion: "release-attempt", Stage: "release-prod", Freight: "release-freight",
		Warehouse: "project-release", RepoURL: "https://example.com/releases.git",
		ReleaseCommit: strings.Repeat("a", 40), SourceStage: "release-validation",
		BaseCommit: strings.Repeat("b", 40), OperationID: "operation-1",
		Payload: json.RawMessage(`{"id":"operation-1","project":"voiceai"}`),
	}
	fr := freightCR(b.Freight, testKargoNS)
	fr.Object["origin"] = map[string]any{"kind": "Warehouse", "name": b.Warehouse}
	fr.Object["commits"] = []any{map[string]any{"repoURL": b.RepoURL, "id": b.ReleaseCommit}}
	fr.Object["status"] = map[string]any{"verifiedIn": map[string]any{b.SourceStage: map[string]any{}}}
	target := stageCR(b.Stage, testKargoNS, "", []any{map[string]any{"uses": "http", "as": "publish-release"}})
	target.Object["spec"].(map[string]any)["requestedFreight"] = []any{map[string]any{
		"origin": fr.Object["origin"], "sources": map[string]any{"stages": []any{b.SourceStage}},
	}}
	store, dyn := newKargoStore(t, fr, target)
	got, err := store.ResolveProjectReleaseFreight(ctx, b.Project, b.Warehouse, b.RepoURL, b.ReleaseCommit)
	if err != nil || got != b.Freight {
		t.Fatalf("resolve freight = %s %v", got, err)
	}
	if _, err = store.ResolveProjectReleaseFreight(ctx, b.Project, b.Warehouse, b.RepoURL, b.BaseCommit); err == nil {
		t.Fatal("substituted another revision")
	}
	if _, err = store.SubmitBoundPromotion(ctx, b); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SubmitBoundPromotion(ctx, b); err != nil {
		t.Fatal(err)
	}
	conflict := b
	conflict.BaseCommit = strings.Repeat("c", 40)
	if _, err = store.SubmitBoundPromotion(ctx, conflict); err == nil {
		t.Fatal("rebound operation")
	}
	pr, err := dyn.Resource(kargoPromotionGVR).Namespace(testKargoNS).Get(ctx, b.Promotion, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pr.Object["status"] = map[string]any{"phase": "Running"}
	if _, err = dyn.Resource(kargoPromotionGVR).Namespace(testKargoNS).Update(ctx, pr, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	resolved, err := store.ResolveProjectReleaseBinding(ctx, testKargoNS, b.Stage, b.Promotion, b.Freight, b.ReleaseCommit)
	if err != nil || resolved.BaseCommit != b.BaseCommit {
		t.Fatalf("resolve binding = %+v %v", resolved, err)
	}
	if _, err = store.ResolveProjectReleaseBinding(ctx, testKargoNS, b.Stage, b.Promotion, b.Freight, b.BaseCommit); err == nil {
		t.Fatal("accepted wrong callback revision")
	}
	fr.Object["status"] = map[string]any{}
	if _, err = dyn.Resource(kargoFreightGVR).Namespace(testKargoNS).Update(ctx, fr, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ResolveProjectReleaseBinding(ctx, testKargoNS, b.Stage, b.Promotion, b.Freight, b.ReleaseCommit); err == nil {
		t.Fatal("accepted revoked upstream verification")
	}
}

func TestEnsureProjectReleaseHistoricalFreight(t *testing.T) {
	ctx := context.Background()
	sha := strings.Repeat("a", 40)
	repo := "https://example.com/releases.git"
	wh := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Warehouse",
		"metadata": map[string]any{"namespace": testKargoNS, "name": "releases", "generation": int64(1)},
		"spec": map[string]any{"subscriptions": []any{map[string]any{
			"git": map[string]any{"repoURL": repo, "branch": "releases"},
		}}},
		"status": map[string]any{"observedGeneration": int64(1), "discoveredArtifacts": map[string]any{
			"git": []any{map[string]any{"repoURL": repo, "commits": []any{
				map[string]any{"id": strings.Repeat("b", 40), "branch": "releases"},
				map[string]any{"id": sha, "branch": "releases", "subject": "Historical release"},
			}}},
		}},
	}}
	store, _ := newKargoStore(t, wh)
	freight, err := store.EnsureProjectReleaseFreight(ctx, "voiceai", "releases", repo, sha)
	if err != nil || freight == "" {
		t.Fatalf("historical freight = %q, %v", freight, err)
	}
	again, err := store.EnsureProjectReleaseFreight(ctx, "voiceai", "releases", repo, sha)
	if err != nil || again != freight {
		t.Fatalf("retry = %q, %v", again, err)
	}
	if _, err := store.EnsureProjectReleaseFreight(ctx, "voiceai", "releases", repo, strings.Repeat("c", 40)); err == nil {
		t.Fatal("created freight for an undiscovered commit")
	}
}
