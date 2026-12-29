package gitops_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
)

func TestWorkspaceServicePublish(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{true: "existing", false: "new"}[existing], func(t *testing.T) {
			t.Setenv("TMPDIR", t.TempDir())
			repo := t.TempDir()
			run := func(args ...string) string {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir = repo
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %v %s", args, err, out)
				}
				return string(out)
			}
			run("init", "-b", "main")
			run("config", "user.email", "test@example.com")
			run("config", "user.name", "test")
			run("commit", "--allow-empty", "-m", "seed")
			remote := filepath.Join(t.TempDir(), "remote.git")
			run("clone", "--bare", repo, remote)
			run("remote", "add", "origin", remote)
			syncRepo := func() { run("fetch", "origin", "main"); run("reset", "--hard", "FETCH_HEAD") }
			cfg := gitops.PublisherConfig{RepoURL: "file://" + remote, SubPath: "deploy", TemplateLoader: keyedTemplateLoader{"web-service": "web", "worker": "worker"}}
			p, err := gitops.NewPublisher(cfg)
			if err != nil {
				t.Fatal(err)
			}
			app := composedApp()
			app.ProjectName = "crm-v2"
			app.Name = "crm-v2"
			app.Spec.ServiceApplications = true
			app.Spec.CD.Managed = !existing
			web := &app.Spec.Components[0]
			web.Name = "web"
			web.Values = map[string]any{"replicas": 2, "image": map[string]any{"tag": "seed", "repository": "registry.example/web"}}
			web.Images = []domain.ComponentImage{{TagKey: "image.tag", Repository: "registry.example/web"}}
			envs := []gitops.AppPublishEnv{{EnvName: "staging", EnvType: domain.AppEnvStaging, Bound: true, Clusters: []gitops.ClusterTarget{{Name: "eks", Server: "https://eks"}}}}
			prod := envs[0]
			prod.EnvName = "production"
			prod.EnvType = domain.AppEnvProd
			prod.Order = 2
			envs = append(envs, prod)
			ctx := t.Context()
			root := "deploy/envs/staging/crm-v2/services/"
			if existing {
				root = "deploy/envs/staging/crm-v2/crm-v2/components/"
			} else {
				app.Spec.ServiceLayout = true
			}
			if err = p.PublishApp(ctx, app, envs); err != nil {
				t.Fatal(err)
			}
			syncRepo()
			read := func(rel string) string {
				t.Helper()
				b, e := os.ReadFile(filepath.Join(repo, rel))
				if e != nil {
					t.Fatal(e)
				}
				return string(b)
			}
			promote := func(path, content string) {
				t.Helper()
				if e := os.WriteFile(filepath.Join(repo, path), []byte(content), 0644); e != nil {
					t.Fatal(e)
				}
				run("commit", "-am", "promote")
				run("push", "origin", "main")
			}
			webFile := root + "web/values.yaml"
			expectedTag := "promoted"
			promoted := strings.Replace(read(webFile), "tag: seed", "tag: \"promoted\"", 1)
			if !strings.Contains(promoted, "promoted") {
				t.Fatal(promoted)
			}
			promote(webFile, promoted)
			if !existing {
				// A restarted publisher has a shallow clone without the seed blob.
				t.Setenv("TMPDIR", t.TempDir())
				p, err = gitops.NewPublisher(cfg)
				if err != nil {
					t.Fatal(err)
				}
			}
			app.Spec.Components = append(app.Spec.Components, domain.ComponentSpec{Name: "scheduler", Enabled: true, Type: "worker", Template: &domain.AppTemplateRef{Name: "worker"}})
			if err = p.PublishApp(t.Context(), app, envs); err != nil {
				t.Fatal(err)
			}
			syncRepo()
			if read(webFile) != promoted {
				t.Fatal("changed sibling")
			}
			read(root + "scheduler/values.yaml")
			if existing {
				expectedTag = "second-promotion"
				promoted = strings.Replace(promoted, "promoted", expectedTag, 1)
				promote(webFile, promoted)
				plan, e := p.ProjectLayout(t.Context(), app.ProjectName, app.Name, app.Name, "")
				if e != nil {
					t.Fatal(e)
				}
				if _, e = p.ProjectLayout(t.Context(), app.ProjectName, app.Name, app.Name, plan.Revision); e != nil {
					t.Fatal(e)
				}
				syncRepo()
				if _, e = os.Stat(filepath.Join(repo, webFile)); !os.IsNotExist(e) {
					t.Fatal("legacy tree left behind")
				}
				webFile = "deploy/envs/staging/crm-v2/services/web/values.yaml"
				if read(webFile) != promoted {
					t.Fatal("migration changed web")
				}
			}
			prodStage := read("deploy/_infra/kargo/" + gitops.KargoNamespaceForProject(app.ProjectName) + "-crm-v2-production-stage.yaml")
			if !strings.Contains(prodStage, "./src/deploy/envs/production/crm-v2/services/web/values.yaml") {
				t.Fatal("production stage still targets legacy paths")
			}
			stage := read("deploy/_infra/kargo/" + gitops.KargoNamespaceForProject(app.ProjectName) + "-crm-v2-staging-stage.yaml")
			manifest := read("deploy/_composed-apps/staging/crm-v2/crm-v2/_targets/eks/web-application.yaml")
			if !strings.Contains(stage, "./src/"+webFile) || !strings.Contains(manifest, "$appvalues/"+webFile) {
				t.Fatalf("stale reference:\n%s\n%s", stage, manifest)
			}
			app.Spec.Components[0].Values["replicas"] = 3
			if err = p.PublishApp(t.Context(), app, envs); err != nil {
				t.Fatal(err)
			}
			syncRepo()
			if readRootImageTag(t, filepath.Join(repo, webFile)) != expectedTag || !strings.Contains(read(webFile), "replicas: 3") {
				t.Fatal(read(webFile))
			}
			if existing {
				plan, e := p.ProjectLayout(ctx, app.ProjectName, app.Name, app.Name, "")
				if e != nil || !plan.Workspace || !plan.Native {
					t.Fatalf("review rollback: %+v %v", plan, e)
				}
				if _, e = p.ProjectLayout(ctx, app.ProjectName, app.Name, app.Name, plan.Revision); e != nil {
					t.Fatal(e)
				}
				syncRepo()
				webFile = root + "web/values.yaml"
				if readRootImageTag(t, filepath.Join(repo, webFile)) != expectedTag || !strings.Contains(read(webFile), "replicas: 3") {
					t.Fatal("rollback lost live configuration")
				}
			}
			promote(webFile, strings.Replace(read(webFile), expectedTag, "another", 1)+"unexpected: true\n")
			if err = p.PublishApp(t.Context(), app, envs); err == nil || !strings.Contains(err.Error(), "externally modified") {
				t.Fatalf("accepted unrelated drift: %v", err)
			}
		})
	}
}

func TestFirstWorkspaceServiceKeepsValuesPath(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{RepoURL: "https://git.example/repo", TemplateLoader: keyedTemplateLoader{"web-service": "web", "worker": "worker"}})
	if err != nil {
		t.Fatal(err)
	}
	app := composedApp()
	app.Name = "crm-v2"
	app.ProjectName = app.Name
	app.Spec.Components = app.Spec.Components[:1]
	app.Spec.Components[0].Name = "web"
	app.Spec.Template = *app.Spec.Components[0].Template
	app.Spec.ServiceLayout = true
	app.Spec.ServiceApplications = true
	app.Spec.CD.Managed = true
	app.Spec.Components[0].Values = map[string]any{"image": map[string]any{"tag": "seed"}}
	images := []gitops.KargoImage{{Name: "web", TagKey: "image.tag", Repository: "registry.example/web"}}
	envs := []gitops.AppPublishEnv{{EnvName: "staging", EnvType: domain.AppEnvStaging, Bound: true, TemplateImages: images, Clusters: []gitops.ClusterTarget{{Name: "eks", Server: "https://eks"}, {Name: "east", Server: "https://east"}}}}
	if err = p.WriteAppTreeForTest(t.Context(), dir, app, envs); err != nil {
		t.Fatal(err)
	}
	for _, cluster := range []string{"eks", "east"} {
		path := "envs/staging/_clusters/" + cluster + "/crm-v2/services/web/values.yaml"
		meta := readAppMeta(t, filepath.Join(dir, "envs/staging/crm-v2/crm-v2/_targets", cluster, "app.yaml"))
		if meta.ValuesPath != path {
			t.Fatal(meta.ValuesPath)
		}
		stage, err := os.ReadFile(filepath.Join(dir, "_infra/kargo/kargo-crm-v2-crm-v2-staging-stage.yaml"))
		if err != nil || !strings.Contains(string(stage), "./src/"+path) {
			t.Fatalf("missing stage path %s: %v", path, err)
		}
		if err = os.WriteFile(filepath.Join(dir, path), []byte("image:\n  tag: promoted-"+cluster+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	app.Spec.Components = append(app.Spec.Components, domain.ComponentSpec{Name: "scheduler", Type: "worker", Enabled: true, Template: &domain.AppTemplateRef{Name: "worker"}})
	envs[0].ComponentTemplateImages = map[string][]gitops.KargoImage{"web": images}
	if err = p.WriteAppTreeForTest(t.Context(), dir, app, envs); err != nil {
		t.Fatal(err)
	}
	for _, cluster := range []string{"eks", "east"} {
		root := filepath.Join(dir, "envs/staging/_clusters", cluster, "crm-v2/services")
		if got := readRootImageTag(t, filepath.Join(root, "web/values.yaml")); got != "promoted-"+cluster {
			t.Fatal(got)
		}
		if _, err = os.Stat(filepath.Join(root, "scheduler/values.yaml")); err != nil {
			t.Fatal(err)
		}
	}
}
