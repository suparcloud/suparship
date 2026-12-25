package projectrelease

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOwnershipFence(t *testing.T) {
	d, q, r := fixture(t)
	o := Ownership{Project: q.Project, Stage: "prod", Generation: "generation", Environment: "prod", Destination: d}
	git := func(args ...string) string {
		t.Helper()
		s, e := r.git(nil, args...)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	// Adopt on main and keep a different branch checked out for push tests.
	git("checkout", "main")
	b, _ := json.Marshal(o)
	file := filepath.Join(r.dir, o.Path())
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "adopt")
	q.Base = git("rev-parse", "HEAD")
	if err := GuardLegacy(r.Context, r.dir); err != nil {
		t.Fatal(err)
	}
	git("rm", d.Bindings["worker"][0].Path)
	if err := GuardLegacy(r.Context, r.dir); err == nil {
		t.Fatal("legacy deletion allowed")
	}
	git("restore", "--staged", "--worktree", ".")
	git("checkout", "releases")
	if _, err := PublishChecked(r.Context, o, q, func() error { return ErrStale }); err == nil {
		t.Fatal("expired approval accepted")
	}
	if git("rev-parse", "main") != q.Base {
		t.Fatal("push after revocation")
	}
	if _, err := PublishChecked(r.Context, o, q, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestRecordServiceRelease(t *testing.T) {
	d, q, r := fixture(t)
	o := Ownership{Project: q.Project, Stage: "prod", Generation: "generation", Environment: "prod", Destination: d}
	git := func(args ...string) string {
		t.Helper()
		s, e := r.git(nil, args...)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	git("checkout", "main")
	b, _ := json.Marshal(o)
	file := filepath.Join(r.dir, o.Path())
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "adopt")
	base := git("rev-parse", "HEAD")
	git("checkout", "--detach")
	prepare := func(record bool) Request {
		request, change, err := Prepare(r.Context, o, base, "op1", example("2"), []string{"api"}, record)
		if err != nil || len(change.Changed) != 1 || change.Changed[0] != "api" {
			t.Fatal(change, err)
		}
		return request
	}
	if prepare(false).Revision != "" || git("rev-parse", "releases") != q.Revision {
		t.Fatal("preview wrote to releases")
	}
	req := prepare(true)
	if req.Revision == q.Revision || !reflect.DeepEqual(prepare(true), req) || git("rev-parse", "main") != base {
		t.Fatal("recording not isolated or idempotent")
	}
	if _, err := PublishChecked(r.Context, o, req, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if git("show", "main:first-worker.yaml") != git("show", base+":first-worker.yaml") {
		t.Fatal("worker changed")
	}
}

func TestOverlappingLogicalOwnershipRejected(t *testing.T) {
	d, q, r := fixture(t)
	owner := Ownership{Project: q.Project, Stage: "prod", Generation: "gen", Environment: "prod", Destination: d}
	other := owner
	other.Project = "other-project"
	other.Destination.Pointer = "other-current.json"
	git := func(args ...string) string {
		t.Helper()
		result, err := r.git(nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	git("checkout", "main")
	for _, o := range []Ownership{owner, other} {
		raw, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(r.dir, o.Path())
		if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-m", "conflicting adoption")
	q.Base = git("rev-parse", "HEAD")
	git("checkout", "--detach")
	if _, err := PublishChecked(r.Context, owner, q, func() error { return nil }); err == nil {
		t.Fatal("published overlapping ownership")
	}
	if _, _, err := Prepare(r.Context, owner, q.Base, "op", example("2"), nil, true); err == nil {
		t.Fatal("composed overlapping ownership")
	}
	if git("rev-parse", "main") != q.Base {
		t.Fatal("destination changed")
	}
}

func TestGuardLegacyRetiredMappedWriters(t *testing.T) {
	d, _, r := fixture(t)
	git := func(args ...string) string {
		t.Helper()
		result, err := r.git(nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	write := func(file, content string) {
		t.Helper()
		abs := filepath.Join(r.dir, file)
		if err := os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("checkout", "main")
	d.Bindings["api"][0].Path = "gitops-output/envs/prod/_clusters/east/demo/shipnotes/components/api/values.yaml"
	// The migration retained a logical project name different from the
	// physical project hosting the old Stage and Applications.
	owner := Ownership{Project: "shipnotes", Stage: "project-prod", Generation: "generation", Environment: "prod", Destination: d}
	raw, err := json.Marshal(owner)
	if err != nil {
		t.Fatal(err)
	}
	write(owner.Path(), string(raw))
	write(d.Bindings["api"][0].Path, "image: api")
	git("add", ".")
	git("commit", "-m", "adopt")
	if err := GuardLegacy(r.Context, r.dir); err != nil {
		t.Fatal(err)
	}
	policyFile := "gitops-output/_infra/kargo/kargo-demo-projectconfig.yaml"
	stageFile := "gitops-output/_infra/kargo/kargo-demo-shipnotes-prod-stage.yaml"
	otherStage := "gitops-output/_infra/kargo/kargo-demo-shipnotes-staging-stage.yaml"
	siblingStage := "gitops-output/_infra/kargo/kargo-demo-other-prod-stage.yaml"
	for _, tc := range []struct {
		name, file, contents string
		allowed              bool
	}{
		{"regenerated Stage", stageFile, "kind: Stage\n", false},
		{"other environment Stage", otherStage, "kind: Stage\n", true},
		{"sibling Stage", siblingStage, "kind: Stage\n", true},
		{"auto-promotion policy", policyFile, "spec:\n  promotionPolicies:\n  - stage: shipnotes-prod\n    autoPromotionEnabled: true\n", false},
		{"disabled retirement policy", policyFile, "spec:\n  promotionPolicies:\n  - stage: shipnotes-prod\n    autoPromotionEnabled: false\n  - stage: other-prod\n    autoPromotionEnabled: true\n", true},
		{"sibling policy", policyFile, "spec:\n  promotionPolicies:\n  - stage: other-prod\n    autoPromotionEnabled: true\n", true},
		{"Argo authorization metadata", "gitops-output/_composed-apps/prod/demo/shipnotes/_targets/east/application.yaml", "kind: Application\n", false},
		{"new target", "gitops-output/envs/prod/_clusters/west/demo/shipnotes/components/api/values.yaml", "image: api", false},
		{"changed chart mode", "gitops-output/envs-external/prod/demo/shipnotes/app.yaml", "name: shipnotes", false},
		{"similar sibling name", "gitops-output/envs/prod/demo/shipnotes-other/values.yaml", "image: sibling", true},
		{"other environment values", "gitops-output/envs/staging/demo/shipnotes/components/api/values.yaml", "image: api", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(tc.file, tc.contents)
			git("add", ".")
			err := GuardLegacy(r.Context, r.dir)
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v, got %v", tc.allowed, err)
			}
			git("reset", "--hard", "HEAD")
		})
	}
	// A Stage recreated outside the guarded publisher can still be removed
	// through cleanup. Refusing its deletion would prolong the writer conflict.
	write(stageFile, "kind: Stage\n")
	git("add", ".")
	git("commit", "-m", "external writer recreated stage")
	git("rm", stageFile)
	if err := GuardLegacy(r.Context, r.dir); err != nil {
		t.Fatalf("retired Stage cleanup blocked: %v", err)
	}
}

func TestInitialPromotionSamePin(t *testing.T) {
	d, q, r := fixture(t)
	git := func(args ...string) string {
		t.Helper()
		s, e := r.git(nil, args...)
		if e != nil {
			t.Fatal(args, e)
		}
		return s
	}
	write := func(file, content string) {
		t.Helper()
		file = filepath.Join(r.dir, file)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	git("checkout", "main")
	for _, id := range []string{"api", "worker"} {
		b := &d.Bindings[id][0]
		old := b.Path
		b.Path = id + "/values.yaml"
		b.ActivationChart = "charts/web"
		write(b.Path, git("show", "HEAD:"+old))
		write(b.ChartPath()+"/Chart.yaml", PendingChart)
	}
	write("charts/web/Chart.yaml", "name: web")
	write("charts/web/templates/pod.yaml", "kind: Pod")
	o := Ownership{Project: q.Project, Stage: "prod", Generation: "generation", Environment: "prod", Destination: d}
	data, _ := json.Marshal(o)
	write(o.Path(), string(data))
	git("add", ".")
	git("commit", "-m", "pending")
	base := git("rev-parse", "HEAD")
	git("checkout", "--detach")
	req, change, err := Prepare(r.Context, o, base, "activate", example("1"), []string{"api"}, true)
	if err != nil || len(change.Changed) != 1 || change.Changed[0] != "api" || req.Revision == "" {
		t.Fatal(change, req, err)
	}
	if _, err := Publish(r.Context, d, req); err == nil {
		t.Fatal("unchecked activation")
	}
	run := func() Result {
		res, err := PublishChecked(r.Context, o, req, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	result := run()
	if result.Commit == base || git("rev-parse", "main^") != base || git("show", "main:api/release-chart/templates/pod.yaml") != "kind: Pod" || git("ls-tree", "--name-only", "main:worker/release-chart") != "Chart.yaml" {
		t.Fatal(result)
	}
	if !run().Recovered {
		t.Fatal("activation retry was not recovered")
	}
}
