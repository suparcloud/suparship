package product

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
)

func TestDeliveryEvidence(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	digest := func(s string) string { return "sha256:" + strings.Repeat(s, 64) }
	sha := func(s string) string { return strings.Repeat(s, 40) }
	svc := func(id, v string) ServiceRelease {
		t.Helper()
		r, err := NewServiceRelease("project", id, "registry/"+id+"@"+digest(v), "chart@"+digest("c"), digest("d"))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	snapshot := func(rs ...ServiceRelease) ProjectRelease {
		t.Helper()
		p, err := NewProjectRelease("project", rs)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a1, b1, a2, b2 := svc("api", "1"), svc("web", "1"), svc("api", "2"), svc("web", "2")
	base, candidate := snapshot(a1, b1), snapshot(a2, b2)
	plan, err := PlanRelease(&base, candidate, []string{"api"})
	if err != nil {
		t.Fatal(err)
	}
	target := func(id, env string) DeliveryTarget {
		return DeliveryTarget{ServiceID: id, Environment: env, Cluster: env + "-cluster", Digest: digest("e"), Application: id + "-" + env, ApplicationNamespace: "argocd", SourceCount: 2, Stage: id + "-" + env, Warehouse: "release"}
	}
	dir, remote := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--bare", remote)
	git("init")
	git("remote", "add", "origin", remote)
	commit := func() string {
		git("-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "release")
		return git("rev-parse", "HEAD")
	}
	baseGit := commit()
	root := "refs/heads/suparship/project/prod/"
	git("push", "--atomic", "origin", baseGit+":"+root+"release", baseGit+":"+root+"services/api", baseGit+":"+root+"services/web")
	if err := os.WriteFile(filepath.Join(dir, "approved-values.yaml"), []byte("image: pinned\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "approved-values.yaml")
	prepared := commit()
	tree := git("rev-parse", prepared+"^{tree}")
	req := DeliveryRequest{ProjectID: "project", Generation: "gen", Environment: "prod", UpstreamEnvironment: "staging", OperationID: "op", BaseCommit: baseGit, ResultTree: tree, KargoNamespace: "kargo-project", Repository: remote, Policy: IndependentServiceEvidence, Base: &base, Candidate: candidate, Plan: plan, Selected: []string{"api"}, Targets: []DeliveryTarget{target("api", "prod")}, UpstreamTargets: []DeliveryTarget{target("api", "staging")}}
	client := dynfake.NewSimpleDynamicClient(runtime.NewScheme())
	store := NewConfigMapStore(client, "native")
	create := func(gvr schema.GroupVersionResource, kind, name string, body map[string]any) {
		t.Helper()
		body["apiVersion"] = "kargo.akuity.io/v1alpha1"
		body["kind"] = kind
		body["metadata"] = map[string]any{"namespace": req.KargoNamespace, "name": name}
		if _, err := client.Resource(gvr).Namespace(req.KargoNamespace).Create(ctx, &unstructured.Unstructured{Object: body}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	verifiedAt := now.Add(-time.Minute)
	freight := func(name, commit string, stages ...string) {
		t.Helper()
		v := map[string]any{}
		for _, s := range stages {
			v[s] = map[string]any{"verifiedAt": verifiedAt.Format(time.RFC3339)}
		}
		create(evidenceFreightGVR, "Freight", name, map[string]any{"origin": map[string]any{"kind": "Warehouse", "name": "release"}, "commits": []any{map[string]any{"repoURL": req.Repository, "id": commit}}, "status": map[string]any{"verifiedIn": v}})
	}
	promotion := func(name, f string, tgt DeliveryTarget, applied string, additional ...DeliveryTarget) {
		var apps []any
		for _, app := range append([]DeliveryTarget{tgt}, additional...) {
			apps = append(apps, map[string]any{"name": app.Application, "namespace": app.ApplicationNamespace, "desiredRevisions": []any{applied, applied}})
		}
		t.Helper()
		create(evidencePromotionGVR, "Promotion", name, map[string]any{"spec": map[string]any{"stage": tgt.Stage, "freight": f}, "status": map[string]any{"phase": "Succeeded", "finishedAt": verifiedAt.Add(-time.Second).Format(time.RFC3339), "healthChecks": []any{map[string]any{"uses": "argocd-update", "config": map[string]any{"apps": apps}}}}})
	}
	prodStage := func(tgt DeliveryTarget) {
		create(evidenceStageGVR, "Stage", tgt.Stage, map[string]any{"spec": map[string]any{"requestedFreight": []any{map[string]any{"origin": map[string]any{"kind": "Warehouse", "name": "release"}, "sources": map[string]any{"stages": []any{tgt.ServiceID + "-staging"}}}}}})
	}
	prodStage(req.Targets[0])
	freight("candidate", sha("c"), "api-staging")
	east := req.UpstreamTargets[0]
	east.Cluster = "east"
	east.Application = "api-east"
	promotion("api-promotion", "candidate", req.UpstreamTargets[0], sha("d"), east)
	evidence := VerificationEvidence{ProjectID: req.ProjectID, Generation: req.Generation, ServiceReleaseID: a2.ID, SnapshotID: candidate.ID, Target: req.UpstreamTargets[0], KargoNamespace: req.KargoNamespace, Repository: req.Repository, Freight: "candidate", Promotion: "api-promotion", ManifestCommit: sha("c"), AppliedCommit: sha("d"), VerifiedAt: verifiedAt}
	e, err := StoreVerificationEvidence(ctx, client, store, evidence, a2, candidate, now)
	if err != nil {
		t.Fatal(err)
	}
	approval, err := StoreDeliveryApproval(ctx, store, req, now.Add(10*time.Minute), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = StoreDeliveryApproval(ctx, store, req, now.Add(10*time.Minute), now); err != nil {
		t.Fatal("approval retry", err)
	}
	releases := []ServiceRelease{a2, b1}
	check := func(r DeliveryRequest, rs []ServiceRelease, ids []string, approvalID string, when time.Time) error {
		return ValidateDeliveryEvidence(ctx, client, store, r, rs, ids, approvalID, when)
	}
	if err = check(req, releases, []string{e.ID}, approval.ID, now); err != nil {
		t.Fatal(err)
	}
	t.Run("cluster coverage and rollback", func(t *testing.T) {
		multi := req
		multi.UpstreamTargets = []DeliveryTarget{e.Target, east}
		a, err := StoreDeliveryApproval(ctx, store, multi, now.Add(time.Hour), now)
		if err != nil {
			t.Fatal(err)
		}
		if check(multi, releases, []string{e.ID}, a.ID, now) == nil {
			t.Fatal("missing east accepted")
		}
		retry := evidence
		retry.Target = east
		verified, err := StoreVerificationEvidence(ctx, client, store, retry, a2, candidate, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = check(multi, releases, []string{verified.ID, e.ID}, a.ID, now); err != nil {
			t.Fatal("complete promotion rejected", err)
		}
		promotion("east-retry", "candidate", east, e.AppliedCommit)
		retry.Promotion = "east-retry"
		r, err := StoreVerificationEvidence(ctx, client, store, retry, a2, candidate, now)
		if err != nil {
			t.Fatal(err)
		}
		if check(multi, releases, []string{e.ID, r.ID}, a.ID, now) == nil {
			t.Fatal("partial successes from different rollouts accepted")
		}
		p, err := PlanRollback(multi, plan.Result)
		if err != nil || p.Result.ID != base.ID || len(p.Changed) != 1 || p.Changed[0] != "api" {
			t.Fatal("rollback failed", p, err)
		}
		if _, err = PlanRollback(multi, candidate); err == nil {
			t.Fatal("intervening deployment ignored")
		}
	})
	// Approval binds the exact immutable plan and target inputs, including tree.
	for name, change := range map[string]func(*DeliveryRequest){
		"generation": func(r *DeliveryRequest) { r.Generation = "next" }, "operation": func(r *DeliveryRequest) { r.OperationID = "other" }, "base commit": func(r *DeliveryRequest) { r.BaseCommit = sha("e") }, "tree": func(r *DeliveryRequest) { r.ResultTree = sha("e") }, "target digest": func(r *DeliveryRequest) { r.Targets[0].Digest = digest("f") }, "cluster": func(r *DeliveryRequest) { r.UpstreamTargets[0].Cluster = "foreign" }, "selection": func(r *DeliveryRequest) { r.Selected = []string{"web"} }, "plan": func(r *DeliveryRequest) { r.Plan.Changed = []string{"web"} }, "source stage": func(r *DeliveryRequest) { r.UpstreamTargets[0].Stage = "foreign" },
	} {
		t.Run(name, func(t *testing.T) {
			raw, _ := json.Marshal(req)
			var bad DeliveryRequest
			json.Unmarshal(raw, &bad)
			change(&bad)
			if err := check(bad, releases, []string{e.ID}, approval.ID, now); err == nil {
				t.Fatal("changed request accepted")
			}
		})
	}
	if check(req, releases, []string{e.ID}, approval.ID, approval.ExpiresAt) == nil {
		t.Fatal("expired approval")
	}
	forged, _ := NewDeliveryApproval(req, now.Add(20*time.Minute))
	if check(req, releases, []string{e.ID}, forged.ID, now) == nil {
		t.Fatal("unstored approval")
	}
	badPins := []ServiceRelease{a2, b1}
	badPins[0].Image = "mutable"
	if check(req, badPins, []string{e.ID}, approval.ID, now) == nil {
		t.Fatal("altered image pin")
	}
	if check(req, releases, []string{digest("f")}, approval.ID, now) == nil || check(req, releases, []string{e.ID, e.ID}, approval.ID, now) == nil {
		t.Fatal("forged or duplicate evidence")
	}
	mutate := func(gvr schema.GroupVersionResource, name string, change func(*unstructured.Unstructured)) {
		t.Helper()
		res := client.Resource(gvr).Namespace(req.KargoNamespace)
		obj, err := res.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		original := obj.DeepCopy()
		change(obj)
		if _, err = res.Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		if check(req, releases, []string{e.ID}, approval.ID, now) == nil {
			t.Fatal("changed live evidence accepted", name)
		}
		if _, err = res.Update(ctx, original, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	mutate(evidenceFreightGVR, e.Freight, func(o *unstructured.Unstructured) {
		unstructured.RemoveNestedField(o.Object, "status", "verifiedIn")
		unstructured.SetNestedField(o.Object, map[string]any{"api-prod": map[string]any{}}, "status", "approvedFor")
	})
	mutate(evidenceFreightGVR, e.Freight, func(o *unstructured.Unstructured) { unstructured.SetNestedField(o.Object, "foreign", "origin", "name") })
	mutate(evidencePromotionGVR, e.Promotion, func(o *unstructured.Unstructured) { unstructured.SetNestedField(o.Object, "Failed", "status", "phase") })
	mutate(evidencePromotionGVR, e.Promotion, func(o *unstructured.Unstructured) { unstructured.RemoveNestedField(o.Object, "status", "healthChecks") })
	mutate(evidenceStageGVR, req.Targets[0].Stage, func(o *unstructured.Unstructured) {
		unstructured.SetNestedSlice(o.Object, []any{map[string]any{"origin": map[string]any{"kind": "Warehouse", "name": "release"}, "sources": map[string]any{"direct": true, "stages": []any{"api-staging"}}}}, "spec", "requestedFreight")
	})
	// The real production publication path must re-read evidence and the lease
	// just before its atomic Git push. A valid request cannot move a sibling.
	p := Publication{ProjectID: req.ProjectID, Environment: req.Environment, Base: baseGit, Commit: prepared, Previous: map[string]string{"api": baseGit}}
	unchanged := func() {
		t.Helper()
		for _, ref := range []string{"release", "services/api", "services/web"} {
			if got := git("--git-dir", remote, "rev-parse", root+ref); got != baseGit {
				t.Fatal("unauthorized Git write", ref, got)
			}
		}
	}
	liveFreight := client.Resource(evidenceFreightGVR).Namespace(req.KargoNamespace)
	original, err := liveFreight.Get(ctx, e.Freight, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	revoked := original.DeepCopy()
	unstructured.RemoveNestedField(revoked.Object, "status", "verifiedIn")
	if _, err = liveFreight.Update(ctx, revoked, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	allow := func(context.Context) error { return nil }
	if err = p.PublishProduction(ctx, dir, client, store, req, releases, []string{e.ID}, approval.ID, allow); err == nil {
		t.Fatal("revoked upstream pushed")
	}
	unchanged()
	if _, err = liveFreight.Update(ctx, original, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	leaseRevoked := errors.New("lease revoked")
	if err = p.PublishProduction(ctx, dir, client, store, req, releases, []string{e.ID}, approval.ID, func(context.Context) error {
		calls++
		if calls >= 2 {
			return leaseRevoked
		}
		return nil
	}); !errors.Is(err, leaseRevoked) {
		t.Fatal("last-moment lease check", err)
	}
	unchanged()
	if err = p.PublishProduction(ctx, dir, client, store, req, releases, []string{e.ID}, approval.ID, allow); err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]string{"release": prepared, "services/api": prepared, "services/web": baseGit} {
		if got := git("--git-dir", remote, "rev-parse", root+ref); got != want {
			t.Fatal(ref, got, want)
		}
	}

	// A strict policy needs the exact resulting A2/B1 snapshot, including B1,
	// verified together using the same immutable Freight.
	strict := req
	strict.Policy = StrictSnapshotEvidence
	strict.UpstreamTargets = []DeliveryTarget{target("api", "staging"), target("web", "staging")}
	strictApproval, err := StoreDeliveryApproval(ctx, store, strict, now.Add(10*time.Minute), now)
	if err != nil {
		t.Fatal(err)
	}
	if check(strict, releases, []string{e.ID}, strictApproval.ID, now) == nil {
		t.Fatal("incomplete strict composition")
	}
	freight("result", sha("e"), "api-staging", "web-staging")
	strictIDs := []string{}
	for _, r := range releases {
		tgt := target(r.ServiceID, "staging")
		p := "strict-" + r.ServiceID
		promotion(p, "result", tgt, sha("f"))
		v := VerificationEvidence{ProjectID: req.ProjectID, Generation: req.Generation, ServiceReleaseID: r.ID, SnapshotID: plan.Result.ID, VerificationRunID: "complete-run", Target: tgt, KargoNamespace: req.KargoNamespace, Repository: req.Repository, Freight: "result", Promotion: p, ManifestCommit: sha("e"), AppliedCommit: sha("f"), VerifiedAt: verifiedAt}
		stored, err := StoreVerificationEvidence(ctx, client, store, v, r, plan.Result, now)
		if err != nil {
			t.Fatal(err)
		}
		strictIDs = append(strictIDs, stored.ID)
	}
	if err = check(strict, releases, strictIDs, strictApproval.ID, now); err != nil {
		t.Fatal("strict exact composition", err)
	}
	if check(strict, releases, []string{e.ID, strictIDs[1]}, strictApproval.ID, now) == nil {
		t.Fatal("mixed snapshots accepted")
	}
	// Even the same immutable Freight cannot merge two separate strict runs.
	storedRecord, err := store.Get(ctx, VerificationEvidenceKind, strictIDs[1])
	if err != nil {
		t.Fatal(err)
	}
	var differentRun VerificationEvidence
	if err = json.Unmarshal(storedRecord.Data, &differentRun); err != nil {
		t.Fatal(err)
	}
	differentRun.VerificationRunID = "other-run"
	separate, err := StoreVerificationEvidence(ctx, client, store, differentRun, b1, plan.Result, now)
	if err != nil {
		t.Fatal(err)
	}
	if check(strict, releases, []string{strictIDs[0], separate.ID}, strictApproval.ID, now) == nil {
		t.Fatal("separate strict verification runs combined")
	}
	// Forged evidence bodies cannot borrow a valid record ID.
	record, err := store.Get(ctx, VerificationEvidenceKind, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	var changed VerificationEvidence
	json.Unmarshal(record.Data, &changed)
	changed.Generation = "forged"
	raw, _ := json.Marshal(changed)
	cmgvr := schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
	cm, err := client.Resource(cmgvr).Namespace("native").Get(ctx, cmName(VerificationEvidenceKind, e.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	unstructured.SetNestedField(cm.Object, string(raw), "data", "record.json")
	if _, err = client.Resource(cmgvr).Namespace("native").Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if check(req, releases, []string{e.ID}, approval.ID, now) == nil {
		t.Fatal("tampered evidence accepted")
	}
}
