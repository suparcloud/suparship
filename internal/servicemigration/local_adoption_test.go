package servicemigration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/projectrelease"
)

func adoptionFixture(t *testing.T) (string, GitPreflight, func(...string) string) {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@localhost")
	digest := "sha256:" + strings.Repeat("a", 64)
	file := "values.yaml"
	values := "image:\n  repository: example/api\n  tag: v1\n  digest: " + digest + "\n"
	if err := os.WriteFile(filepath.Join(root, file), []byte(values), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "legacy")
	base := git("rev-parse", "HEAD")
	plan := Plan{Project: "voiceai", Fingerprint: strings.Repeat("b", 64), Services: []ServiceMapping{{ID: "svc", Enabled: true}}}
	input := GitInput{Base: base, Stage: "prod", Environment: "prod", Destination: projectrelease.Destination{
		Repo: root, Branch: "main", ReleaseBranch: "releases", Manifest: "manifest.json", Pointer: "pointer.json",
		Bindings: map[string][]projectrelease.Binding{"svc": {{Path: file, Repository: []string{"image", "repository"}, Tag: []string{"image", "tag"}, Digest: []string{"image", "digest"}}}},
	}, Services: map[string]GitService{"svc": {Chart: "chart@1", Config: "config"}}}
	preflight, err := Preflight(context.Background(), plan, root, input)
	if err != nil {
		t.Fatal(err)
	}
	return root, preflight, git
}

func TestAdoptionAndRelinquish(t *testing.T) {
	root, p, git := adoptionFixture(t)
	ctx := context.Background()
	if _, err := CommitAdoption(ctx, root, p); err == nil {
		t.Fatal("allowed checked-out branch update")
	}
	git("checkout", "--detach")
	commit, err := CommitAdoption(ctx, root, p)
	if err != nil {
		t.Fatal(err)
	}
	if git("rev-parse", "main^") != p.Base || git("rev-parse", "main") != commit {
		t.Fatal("expected exactly one child commit")
	}
	if git("status", "--porcelain") != "" || git("rev-parse", "HEAD") != p.Base {
		t.Fatal("changed checkout or index")
	}
	files := git("diff", "--name-only", p.Base, commit)
	if files != "pointer.json\n"+p.OwnershipPath {
		t.Fatal(files)
	}
	if _, err := CommitAdoption(ctx, root, p); err == nil {
		t.Fatal("accepted stale base")
	}
	if _, err := RelinquishOwnership(ctx, root, "voiceai", "prod", "main", p.Base, commit); err == nil {
		t.Fatal("accepted stale recovery base")
	}
	// Unrelated project changes after adoption are preserved.
	git("checkout", "main")
	if err := os.WriteFile(filepath.Join(root, "README"), []byte("other project"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "README")
	git("commit", "-m", "unrelated update")
	current := git("rev-parse", "HEAD")
	git("checkout", "--detach")
	recovery, err := RelinquishOwnership(ctx, root, "voiceai", "prod", "main", current, commit)
	if err != nil {
		t.Fatal(err)
	}
	if git("rev-parse", "main") != recovery || git("rev-parse", "main^") != current {
		t.Fatal("expected one recovery commit")
	}
	if git("diff", "--name-only", current, recovery) != files || git("show", recovery+":README") != "other project" {
		t.Fatal("unexpected recovery tree")
	}
	if git("diff", "--name-only", p.Base, recovery) != "README" {
		t.Fatal("legacy files changed")
	}
}

func TestRelinquishRejectsDeploymentEvenAfterRevert(t *testing.T) {
	root, p, git := adoptionFixture(t)
	ctx := context.Background()
	git("checkout", "--detach")
	adoption, err := CommitAdoption(ctx, root, p)
	if err != nil {
		t.Fatal(err)
	}
	git("checkout", "main")
	file := filepath.Join(root, "values.yaml")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, append(append([]byte{}, raw...), []byte("replicas: 3\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "values.yaml")
	git("commit", "-m", "deployment")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "values.yaml")
	git("commit", "-m", "reverse deployment")
	base := git("rev-parse", "HEAD")
	git("checkout", "--detach")
	if _, err := RelinquishOwnership(ctx, root, "voiceai", "prod", "main", base, adoption); err == nil {
		t.Fatal("accepted recovery after deployment")
	}
	if git("rev-parse", "main") != base {
		t.Fatal("branch changed after recovery rejection")
	}
}

func TestAdoptionRespectsRetiredOwnership(t *testing.T) {
	root, p, git := adoptionFixture(t)
	owner := projectrelease.Ownership{Project: "oldproject", Stage: "prod", Generation: "old", Environment: "prod",
		Destination: projectrelease.Destination{Pointer: "old-pointer.json"},
		Retired:     true, RetiredBindings: p.Destination.Bindings}
	file := filepath.Join(root, owner.Path())
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "retire previous owner")
	p.Base = git("rev-parse", "HEAD")
	git("checkout", "--detach")
	if _, err := CommitAdoption(context.Background(), root, p); err == nil || !strings.Contains(err.Error(), "values path already owned") {
		t.Fatal(err)
	}
}
