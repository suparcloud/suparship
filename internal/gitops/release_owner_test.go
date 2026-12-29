package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
)

func TestReleaseOwnedPublication(t *testing.T) {
	repo := t.TempDir()
	remote := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return string(out)
	}
	write := func(path, data string) {
		file := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.com")
	git("init", "--bare", remote)
	git("remote", "add", "origin", remote)
	const path = "envs/staging/_clusters/east/demo/shop/components/api/values.yaml"
	write("suparship-releases/shop/stage.json", `{"project":"shop","stage":"stage","environment":"staging","destination":{"branch":"shop-staging","bindings":{"svc":[{"path":"`+path+`","tag":["image","tag"]}]}}}`)
	write(path, "replicas: 1\nimage:\n  tag: initial\n")
	git("add", ".")
	git("commit", "-m", "base")
	git("checkout", "-b", "shop-staging")
	write(path, "replicas: 1\ncluster: east\nimage:\n  tag: promoted\n")
	git("commit", "-am", "release")
	git("push", "origin", "main", "shop-staging")
	git("checkout", "main")
	p := &Publisher{cfg: PublisherConfig{Branch: "main"}}
	owners, err := p.appReleaseOwners(repo, &domain.App{Name: "shop", ProjectName: "demo"})
	if err != nil || owners["staging"].Destination.Branch != "shop-staging" {
		t.Fatalf("owners: %v %v", owners, err)
	}
	write(path, "replicas: 3\nimage:\n  tag: stale\n")
	if err := p.commitAndPush(context.Background(), repo, "configure"); err != nil {
		t.Fatal(err)
	}
	got := git("--git-dir="+remote, "show", "shop-staging:"+path)
	if !strings.Contains(got, "replicas: 3") || !strings.Contains(got, "tag: promoted") || !strings.Contains(got, "cluster: east") {
		t.Fatal(got)
	}
	if err := os.Remove(filepath.Join(repo, path)); err != nil {
		t.Fatal(err)
	}
	if err := p.commitAndPush(context.Background(), repo, "remove"); err == nil {
		t.Fatal("deleted owned file")
	}
	if !strings.Contains(git("--git-dir="+remote, "show", "main:"+path), "replicas: 3") {
		t.Fatal("failed transaction modified main")
	}
}
