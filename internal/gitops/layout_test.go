package gitops

import (
	"context"
	"github.com/suparcloud/suparship/internal/domain"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayoutRoundTrip(t *testing.T) {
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
	write("_composed-apps/shop.yaml", "- $appvalues/"+path+"\n- "+path+".bak\n")
	git("add", ".")
	git("commit", "-m", "base")
	git("checkout", "-b", "shop-staging")
	write(path, "replicas: 1\ncluster: east\nimage:\n  tag: promoted\n")
	git("commit", "-am", "release")
	git("push", "origin", "main", "shop-staging")
	git("checkout", "main")

	ctx := context.Background()
	var checked []ReleaseConfigRevision
	p := &Publisher{repoCacheDir: filepath.Join(t.TempDir(), "repo"), cfg: PublisherConfig{Branch: "main", RepoURL: remote, RecheckRelease: func(_ context.Context, r ReleaseConfigRevision) error { checked = append(checked, r); return nil }}}
	move := func(review string) LayoutPlan {
		plan, err := p.ProjectLayout(ctx, "demo", "shop", "notes", review)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	original := git("rev-parse", "main^{tree}")
	plan := move("")
	if plan.Target != "notes" || plan.Native || plan.Values != 1 || len(plan.Branches) != 2 {
		t.Fatal(plan)
	}
	if _, err := p.ProjectLayout(ctx, "demo", "shop", "different", plan.Revision); err == nil {
		t.Fatal("used approval for a different target")
	}
	if _, err := p.ProjectLayout(ctx, "demo", "shop", "../invalid", ""); err == nil {
		t.Fatal("invalid target accepted")
	}
	if _, err := p.ProjectLayout(ctx, "demo", "shop", "notes", "stale"); err == nil {
		t.Fatal("accepted stale review")
	}
	if got := git("--git-dir="+remote, "rev-parse", "main^{tree}"); got != original {
		t.Fatal("plan modified remote")
	}
	move(plan.Revision)
	const target = "envs/staging/_clusters/east/notes/services/api/values.yaml"
	if got := git("--git-dir="+remote, "show", "shop-staging:"+target); !strings.Contains(got, "promoted") {
		t.Fatal(got)
	}
	if got := git("--git-dir="+remote, "show", "main:_composed-apps/shop.yaml"); got != "- $appvalues/"+target+"\n- "+path+".bak\n" {
		t.Fatal(got)
	}
	plan = move("")
	if !plan.Native {
		t.Fatal(plan)
	}
	move(plan.Revision)
	if got := git("--git-dir="+remote, "rev-parse", "main^{tree}"); got != original || len(checked) != 2 || checked[1].Parent != checked[0].Commit {
		t.Fatal(got, checked)
	}
}

func TestStandaloneLayout(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{Name: "shop", ProjectName: "demo"}
	p := &Publisher{}
	root := filepath.Join(dir, "envs/staging/demo/shop")
	meta := filepath.Join(root, "_targets/east/app.yaml")
	if err := os.MkdirAll(filepath.Dir(meta), 0755); err != nil {
		t.Fatal(err)
	}
	original := "valuesPath: envs/staging/demo/shop/values.yaml\n"
	if err := os.WriteFile(meta, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "values.yaml")
	if err := os.WriteFile(file, []byte("count: 1"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.moveLayout(dir, app, false, "shop"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(meta); string(b) != "valuesPath: envs/staging/shop/services/shop/values.yaml\n" {
		t.Fatal(string(b))
	}
	if err := os.WriteFile(filepath.Join(dir, "envs/staging/shop/services/shop/values.yaml"), []byte("count: 2"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := p.moveLayout(dir, app, true, "shop"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(meta); string(b) != original {
		t.Fatal(string(b))
	}
	if b, _ := os.ReadFile(file); string(b) != "count: 2" {
		t.Fatal(string(b))
	}
}
