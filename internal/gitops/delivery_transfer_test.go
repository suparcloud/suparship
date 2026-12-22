package gitops

import (
	"context"
	"errors"
	"github.com/suparcloud/suparship/internal/domain"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeliveryTransferResumeAndReverse(t *testing.T) {
	repo, remote := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	git("init", "-b", "main")
	git("init", "--bare", remote)
	git("remote", "add", "origin", remote)
	write := func(name, data string) {
		path := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const root = "_infra/kargo/"
	write(".suparship/layouts/notes.json", `{"dedicated":true,"isolated":true,"target":"shipnotes","sourceScope":"demo","project":"notes"}`)
	write(root+"kargo-demo-notes-staging-stage.yaml", `apiVersion: kargo.akuity.io/v1alpha1
kind: Stage
metadata:
    name: notes-staging
    namespace: kargo-demo
    labels:
        kargo.akuity.io/project: kargo-demo
        suparship.io/app: notes
        suparship.io/project: demo
spec:
    promotionTemplate:
        spec:
            steps:
                - uses: git-commit
                  config:
                    message: promote demo/notes to staging
`)
	write(root+"kargo-demo-projectconfig.yaml", `spec:
    promotionPolicies:
        - stage: notes-staging
          autoPromotionEnabled: true
        - stage: notes-api-staging
          autoPromotionEnabled: true
`)
	const app = "_composed-apps/staging/demo/notes/_targets/local/api-application.yaml"
	write(app, "metadata:\n    annotations:\n        kargo.akuity.io/authorized-stage: kargo-demo:notes-staging\n")
	git("add", ".")
	git("-c", "user.name=local", "-c", "user.email=local@localhost", "commit", "-m", "init")
	git("push", "origin", "main")
	ctx := context.Background()
	stop := errors.New("interrupted")
	interrupted := false
	p := &Publisher{repoCacheDir: filepath.Join(t.TempDir(), "repo"), cfg: PublisherConfig{RepoURL: remote, Branch: "main", DeliveryCheck: func(_ context.Context, d *DeliveryTransfer) error {
		if !d.Moved {
			d.Stages["notes-staging"] = "pinned"
			return nil
		}
		if d.Stages["notes-staging"] != "pinned" {
			t.Fatal("lost release")
		}
		if !interrupted {
			interrupted = true
			return stop
		}
		return nil
	}}}
	move := func(reverse bool) error { return p.TransferDelivery(ctx, "demo", "notes", "shipnotes", reverse, "") }
	show := func(file string) string { git("fetch", "origin"); return git("show", "origin/main:"+file) }
	if err := p.EnsureDeliveryProject(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
	if err := move(false); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if strings.Contains(show(root+"kargo-shipnotes-projectconfig.yaml"), "autoPromotionEnabled: true") {
		t.Fatal("premature automation")
	}
	if err := move(false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(show(root+"kargo-shipnotes-notes-staging-stage.yaml"), "promote shipnotes to staging") || !strings.Contains(show(app), "kargo-shipnotes:notes-staging") || !strings.Contains(show(root+"kargo-shipnotes-projectconfig.yaml"), "autoPromotionEnabled: true") {
		t.Fatal("incorrect dedicated pipeline")
	}
	if err := move(true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(show(app), "kargo-demo:notes-staging") || strings.Count(show(root+"kargo-demo-projectconfig.yaml"), "autoPromotionEnabled: true") != 2 {
		t.Fatal("failed to restore source or sibling")
	}
	if err := move(false); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrapDeliveryAndRepublish(t *testing.T) {
	p := &Publisher{cfg: PublisherConfig{ArgoCDRepoURL: "https://example.com/gitops.git"}}
	dir := t.TempDir()
	app := &domain.App{ProjectName: "demo", Name: "notes"}
	if err := p.writeFile(p.layoutFile(dir, "notes"), []byte(`{"dedicated":true,"isolated":true,"target":"shipnotes","sourceScope":"demo","project":"notes"}`)); err != nil {
		t.Fatal(err)
	}
	envs := []AppPublishEnv{{EnvName: "staging", Bound: true, EnvType: domain.AppEnvStaging, TemplateImages: []KargoImage{{Repository: "ghcr.io/demo/notes", TagKey: "image.tag"}}}}
	for i := 0; i < 2; i++ {
		if err := p.bootstrapDelivery(dir, "demo", "notes"); err != nil {
			t.Fatal(err)
		}
		if err := p.publishKargoCRs(dir, app, envs); err != nil {
			t.Fatal(err)
		}
		if err := p.publishKargoCRs(dir, &domain.App{ProjectName: "demo", Name: "other"}, envs); err != nil {
			t.Fatal(err)
		}
		if name, _, err := p.deliveryProject(dir, "demo", "notes"); err != nil || name != "shipnotes" {
			t.Fatal(name, err)
		}
	}
	for file, want := range map[string]string{"kargo-shipnotes-notes-staging-stage.yaml": "promote shipnotes to staging", "kargo-shipnotes-notes-warehouse.yaml": "namespace: kargo-shipnotes", "kargo-demo-other-staging-stage.yaml": "promote demo/other to staging"} {
		data, err := os.ReadFile(filepath.Join(dir, "_infra", "kargo", file))
		if err != nil || !strings.Contains(string(data), want) {
			t.Fatalf("%s missing %q: %v", file, want, err)
		}
	}
}
