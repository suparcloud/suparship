package gitops

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRecentCommitsUsesConfiguredBranch(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, output)
		}
	}
	git("init", "-b", "release")
	if err := os.WriteFile(filepath.Join(dir, "values file.yaml"), []byte("replicas: 2"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "-m", "Deploy project")
	git("checkout", "-b", "other")
	git("-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "Other branch")
	p, err := NewPublisher(PublisherConfig{RepoURL: "file://" + dir, Branch: "release"})
	if err != nil {
		t.Fatal(err)
	}
	commits, err := p.RecentCommits(t.Context())
	if err != nil || len(commits) != 1 || commits[0].Subject != "Deploy project" || len(commits[0].Files) != 1 || commits[0].Files[0] != "values file.yaml" {
		t.Fatalf("%v %+v", err, commits)
	}
}
