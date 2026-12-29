package gitops

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOwnershipAgainstRemote(t *testing.T) {
	ctx := t.Context()
	remote := filepath.Join(t.TempDir(), "origin.git")
	p, err := NewPublisher(PublisherConfig{RepoURL: remote, SubPath: "deploy"})
	if err != nil {
		t.Fatal(err)
	}
	p.repoCacheDir = filepath.Join(t.TempDir(), "cache")
	run := func(dir string, args ...string) {
		t.Helper()
		if err := p.git(ctx, dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(t.TempDir(), "init", "--bare", "-b", "main", remote)
	seed := t.TempDir()
	run(seed, "init", "-b", "main")
	run(seed, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "init")
	run(seed, "push", remote, "main")
	if err := p.PublishEnvInfra(ctx, "demo", nil); err != nil {
		t.Fatal(err)
	}
	managed := "envs/dev/demo/web/app.yaml"
	edited := "envs/dev/demo/web/values.yaml"
	foreign := "envs/dev/demo/web/extra.yaml"
	other := "envs/dev/demo-two/web/app.yaml"
	if err := p.withClonedRepo(ctx, func(repo string) error {
		for _, rel := range []string{managed, edited, other} {
			if err := p.writeFile(p.outputDir(repo, rel), []byte("version: 1\n")); err != nil {
				return err
			}
		}
		return p.commitAndPush(ctx, repo, "publish")
	}); err != nil {
		t.Fatal(err)
	}
	preview := func() DeletionPlan {
		plan, err := p.ProjectCleanup(ctx, "demo", "preview", "")
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	first := preview()
	if len(first.Remove) != 2 || first.AppProject == "" || len(first.Keep) != 0 {
		t.Fatalf("unexpected plan %+v", first)
	}
	for _, rel := range []string{edited, foreign} {
		if err := os.WriteFile(p.outputDir(p.repoCacheDir, rel), []byte("custom: true\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run(p.repoCacheDir, "add", ".")
	run(p.repoCacheDir, "commit", "-m", "operator changes")
	run(p.repoCacheDir, "push", "origin", "main")
	if _, err := p.ProjectCleanup(ctx, "demo", "apps", first.Revision); err == nil {
		t.Fatal("stale preview accepted")
	}
	next := preview()
	if !slices.Equal(next.Remove, []string{managed}) || !slices.Contains(next.Keep, foreign) || !slices.Contains(next.Keep, edited) {
		t.Fatalf("unexpected plan %+v", next)
	}
	result, err := p.ProjectCleanup(ctx, "demo", "apps", next.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.ProjectCleanup(ctx, "demo", "infra", result.Revision); err != nil {
		t.Fatal(err)
	}
	after := preview()
	if len(after.Remove) != 0 || after.AppProject == "" || len(after.Keep) != 2 {
		t.Fatalf("after cleanup %+v", after)
	}
	for _, rel := range []string{foreign, edited, other, after.AppProject} {
		if _, err := os.Stat(p.outputDir(p.repoCacheDir, rel)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(p.outputDir(p.repoCacheDir, managed)); !os.IsNotExist(err) {
		t.Fatal("managed source still present")
	}
	p.cfg.ConnectedProject = func(context.Context, string) (bool, error) { return true, nil }
	if err := p.PublishEnvInfra(ctx, "connected", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.outputDir(p.repoCacheDir, "_infra", "connected-appproject.yaml")); !os.IsNotExist(err) {
		t.Fatal("created AppProject for connected project")
	}
}
