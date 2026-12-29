package changerequest

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"sigs.k8s.io/yaml"
)

func TestValueChangesPresenceArraysAndLiteralKeys(t *testing.T) {
	before := map[string]any{"remove": nil, "nested": map[string]any{"gone": "x", "keep": true}, "args": []any{"old"}, "shape": map[string]any{"x": 1}}
	after := map[string]any{"newNull": nil, "nested": map[string]any{"keep": true}, "args": []any{map[string]any{"enabled": true}, "new"}, "shape": false, "literal.key": map[string]any{}}
	actual := Clone(before)
	ApplyValueChanges(actual, ValueChanges(before, after))
	if Digest(actual) != Digest(after) {
		t.Fatalf("wrong values: %#v", actual)
	}
	ApplyValueChanges(actual, ValueChanges(after, map[string]any{}))
	if len(actual) != 0 {
		t.Fatal("deleting all overrides failed")
	}
	if len(ValueChanges(map[string]any{}, map[string]any{"x": nil})) != 1 {
		t.Fatal("missing conflated with null")
	}
}

func TestFullValuesRequestPublishesAndReconcilesDeletions(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	scope := s.Config.Scopes[0]
	app, _ := s.Apps.GetApp(ctx, "demo", "api")
	before := map[string]any{"replicaCount": float64(1), "obsolete": "drop", "args": []any{"old"}, "nested": map[string]any{"keep": "x", "remove": "gone"}, "inherited": "override"}
	SetValues(app, scope, before)
	if err := s.Apps.SaveApp(ctx, "demo", app); err != nil {
		t.Fatal(err)
	}
	// The rendering contract includes lower-priority overlays. Removing the
	// override restores its inherited value, rather than deleting that Git key.
	s.RenderValues = func(_ context.Context, a *domain.App, _ Scope, _ []byte) (map[string]any, error) {
		result := map[string]any{"inherited": "default"}
		Merge(result, ValuesObject(Values(a, scope)))
		return result, nil
	}
	base := Clone(before)
	base["unrelated"] = map[string]any{"tag": "promoted"}
	f.deployed[scope.ValuesPath], _ = yaml.Marshal(base)
	after := Patch{"args": []any{"new", map[string]any{"enabled": true}}, "nested": map[string]any{"keep": "x", "nullable": nil}, "literal.key": map[string]any{}}
	r, err := s.CreateValues(ctx, scope, "alice", "Any values", after, before)
	if err != nil {
		t.Fatal(err)
	}
	f.files["requestID"] = []byte(r.ID)
	if err = s.Refresh(ctx, r); err != nil {
		t.Fatal(err)
	}
	if r.State != "open" {
		t.Fatal(r.State)
	}
	var proposed map[string]any
	if err = yaml.Unmarshal(f.files[scope.ValuesPath], &proposed); err != nil {
		t.Fatal(err)
	}
	if _, ok := proposed["obsolete"]; ok {
		t.Fatal("deleted key survived in PR")
	}
	if proposed["inherited"] != "default" {
		t.Fatal("inheritance was lost")
	}
	if proposed["unrelated"].(map[string]any)["tag"] != "promoted" {
		t.Fatal("unrelated Git values overwritten")
	}
	if v, ok := proposed["nested"].(map[string]any)["nullable"]; !ok || v != nil {
		t.Fatal("explicit null lost")
	}
	active, _ := s.Apps.GetApp(ctx, "demo", "api")
	if Digest(Values(active, scope)) != Digest(before) {
		t.Fatal("pending proposal applied")
	}
	// Simulate a GitHub merge and let the existing worker recover it.
	f.merged = true
	f.deployed[scope.Marker()] = f.files[scope.Marker()]
	f.deployed[scope.ValuesPath] = f.files[scope.ValuesPath]
	if err = s.Refresh(ctx, r); err != nil {
		t.Fatal(err)
	}
	active, _ = s.Apps.GetApp(ctx, "demo", "api")
	if Digest(Values(active, scope)) != Digest(after) {
		t.Fatalf("merge did not replace overrides: %#v", Values(active, scope))
	}
	if active.Spec.EnvironmentDefaults["staging"].RawValues["replicaCount"] != float64(7) {
		t.Fatal("another environment changed")
	}
	if err = s.reconcile(ctx, r.Marker()); err != nil {
		t.Fatal(err)
	}
	// The real publisher guard must detect resurrection of deleted values.
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	write := func(path string, data []byte) {
		t.Helper()
		dest := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dest, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	write(scope.Marker(), f.files[scope.Marker()])
	write(scope.ValuesPath, f.files[scope.ValuesPath])
	git("add", ".")
	git("commit", "-m", "Reviewed values")
	if err = s.Guard(ctx, dir, true); err != nil {
		t.Fatal(err)
	}
	proposed["obsolete"] = "stale-renderer"
	stale, _ := yaml.Marshal(proposed)
	write(scope.ValuesPath, stale)
	if err = s.Guard(ctx, dir, true); err == nil {
		t.Fatal("publisher resurrected deleted override")
	}
	// Clearing the entire override document is a valid second review.
	empty, err := s.CreateValues(ctx, scope, "alice", "Use inherited defaults", Patch{}, Values(active, scope))
	if err != nil {
		t.Fatal(err)
	}
	if !empty.ValuesMode || len(empty.Patch) != 0 {
		t.Fatal("empty document lost")
	}
}

func TestFullValuesLiveAndDesiredDiffsRedactStructuredSecrets(t *testing.T) {
	c := testConfig()
	manifests := func(tag string) []byte {
		return []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  template:\n    spec:\n      containers:\n        - name: api\n          image: example:" + tag + "\n          args: [run, verbose]\n          env:\n            - name: PASSWORD\n              value: do-not-publish\n---\napiVersion: v1\nkind: Secret\nmetadata:\n  name: credentials\nstringData:\n  password: do-not-publish\n")
	}
	liveReads := 0
	a := &Argo{Config: c, Run: func(_ context.Context, args []string) ([]byte, int, error) {
		switch args[1] {
		case "get":
			return []byte(`{"spec":{"project":"demo","source":{"repoURL":"https://github.com/org/gitops.git","targetRevision":"main","path":"gitops-output/envs/prod/demo/api","helm":{"valueFiles":["values.yaml"]}}}}`), 0, nil
		case "manifests":
			tag := "v2"
			if args[len(args)-1] == "base" {
				tag = "v1"
			}
			if args[len(args)-1] == "live" {
				tag = "v0"
				liveReads++
			}
			return manifests(tag), 0, nil
		case "diff":
			return []byte("+ password: raw-cli-must-not-escape"), 1, nil
		}
		t.Fatalf("unexpected command %v", args)
		return nil, 0, nil
	}}
	desired, live, err := a.Diff(context.Background(), &Request{Scope: c.Scopes[0], Base: "base", Head: "head", ValuesMode: true})
	if err != nil {
		t.Fatal(err)
	}
	if liveReads != 1 || !strings.Contains(desired, "example:v2") || !strings.Contains(live, "example:v0") {
		t.Fatalf("missing arbitrary diff: %s %s", desired, live)
	}
	if strings.Contains(desired+live, "do-not-publish") || strings.Contains(desired+live, "raw-cli-must-not-escape") {
		t.Fatal("secret exposed")
	}
	// Secret-only changes must still be visible as a change even after redaction.
	var b, p map[string]any
	_ = json.Unmarshal([]byte(`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"s"},"data":{"key":"old"}}`), &b)
	_ = json.Unmarshal([]byte(`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"s"},"data":{"key":"new"}}`), &p)
	out, err := desiredDiff([]map[string]any{b}, []map[string]any{p})
	if err != nil || !strings.Contains(out, "Modified") || strings.Contains(out, `"old"`) || strings.Contains(out, `"new"`) {
		t.Fatal(out, err)
	}
}

func TestFullValuesEditInvalidatesApprovalAndPreservesWholeDocument(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	r := createRequest(t, s, f)
	if err := s.Refresh(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := s.Review(ctx, r, "bob", r.Head, "approved"); err != nil {
		t.Fatal(err)
	}
	next := Patch{"nested": map[string]any{"nullable": nil}, "args": []any{"new"}}
	if err := s.EditValues(ctx, r, "alice", r.Head, "Edit all values", next); err != nil {
		t.Fatal(err)
	}
	if !r.ValuesMode || r.Ready || r.State != "preparing" || Digest(r.Patch) != Digest(next) || len(r.Reviews) == 0 {
		t.Fatal("edit lost values/history or retained approval")
	}
	app, _ := s.Apps.GetApp(ctx, "demo", "api")
	if Values(app, r.Scope)["replicaCount"] != float64(1) {
		t.Fatal("edit changed active values")
	}
}
