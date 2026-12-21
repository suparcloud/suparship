package releaseops

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/project"
	pr "github.com/suparcloud/suparship/internal/projectrelease"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/servicemigration"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestMappedProjectIndependentAndFullRelease(t *testing.T) {
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	client := fake.NewSimpleClientset()
	projects, apps, org := project.NewK8sStore(client), kube.NewK8sAppStore(client), rbac.NewK8sOrgProvider(client, nil)
	must(org.SaveOrg(ctx, rbac.NewDefaultOrg("test", "Test", "admin")))
	must(projects.Save(ctx, &project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: "voiceai"}, Spec: project.ProjectSpec{Environments: []project.Environment{{Name: "prod", Order: 1}}}}))
	components := []domain.ComponentSpec{}
	for _, name := range []string{"api", "worker", "db"} {
		component := domain.ComponentSpec{Name: name, Enabled: true, Stateful: name == "db", Template: &domain.AppTemplateRef{Name: "web", Version: "1"}}
		if !component.Stateful {
			component.Images = []domain.ComponentImage{{TagKey: "image.tag"}}
		}
		components = append(components, component)
	}
	must(apps.SaveApp(ctx, "voiceai", &domain.App{Name: "shipnotes", ProjectName: "voiceai", Spec: domain.AppSpec{Components: components}}))
	must(apps.SaveAppEnvironment(ctx, "voiceai", &domain.AppEnvironment{ProjectName: "voiceai", AppName: "shipnotes", EnvName: "prod", EnvType: domain.AppEnvProd, Namespace: "existing"}))
	orgRecord, err := org.GetOrg(ctx)
	must(err)
	team := orgRecord.Teams[0].Name
	input := servicemigration.ProjectMappingInput{Teams: map[string]string{"voiceai": team}}
	mapping, err := servicemigration.PlanProjectMappings(ctx, projects, apps, org, input)
	must(err)
	_, err = servicemigration.ApplyProjectMappings(ctx, client, input, mapping.Generation)
	must(err)
	inventory, err := servicemigration.Inventory(ctx, client, "shipnotes")
	must(err)
	_, err = servicemigration.ImportShadow(ctx, client, inventory, "operator", "backup")
	must(err)
	if len(servicemigration.DeliveryCatalog(inventory.Plan)) != 2 {
		t.Fatal("unexpected mapped catalog", inventory.Plan)
	}
	root, dir := t.TempDir(), t.TempDir()
	work := filepath.Join(root, "work")
	must(os.Mkdir(work, 0700))
	git := func(cwd string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = cwd
		raw, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(raw))
		}
		return strings.TrimSpace(string(raw))
	}
	write := func(rel string, raw []byte) {
		t.Helper()
		p := filepath.Join(work, rel)
		must(os.MkdirAll(filepath.Dir(p), 0700))
		must(os.WriteFile(p, raw, 0600))
	}
	writeJSON := func(rel string, value any) { t.Helper(); raw, err := json.Marshal(value); must(err); write(rel, raw) }
	git(work, "init", "-b", "main")
	git(work, "config", "user.email", "proof@example.com")
	git(work, "config", "user.name", "Proof")
	remote := filepath.Join(root, "remote.git")
	d := pr.Destination{Repo: remote, Branch: "main", ReleaseBranch: "releases", Manifest: "release/shipnotes.json", Pointer: "pointers/shipnotes-prod.json", Bindings: map[string][]pr.Binding{}}
	base := pr.Snapshot{Project: "shipnotes", Services: map[string]pr.Artifact{}}
	ids := map[string]string{}
	for _, s := range servicemigration.DeliveryCatalog(inventory.Plan) {
		ids[s.Component] = s.ID
		path := "envs/prod/voiceai/shipnotes/components/" + s.Component + "/values.yaml"
		d.Bindings[s.ID] = []pr.Binding{{Path: path, Repository: []string{"image", "repository"}, Tag: []string{"image", "tag"}, Digest: []string{"image", "digest"}}}
		art := pr.Artifact{Image: "example/" + s.Component, Tag: "v1", Digest: "sha256:" + strings.Repeat("a", 64), Chart: "chart1", Config: "config1"}
		base.Services[s.ID] = art
		write(path, []byte("image:\n  repository: "+art.Image+"\n  tag: v1\n  digest: "+art.Digest+"\n"))
	}
	statefulPath := "envs/prod/voiceai/shipnotes/components/db/values.yaml"
	write(statefulPath, []byte("storage: preserved\n"))
	a := Approval{Generation: inventory.Plan.Fingerprint, Environment: "prod", Stage: "release-prod", Warehouse: "project-release", SourceStage: "release-validation", Destination: d, Request: pr.Request{Project: "shipnotes"}, Expires: time.Now().Add(time.Hour)}
	writeJSON(a.ownership().Path(), a.ownership())
	writeJSON(d.Pointer, base)
	git(work, "add", ".")
	git(work, "commit", "-m", "baseline")
	git(work, "branch", "releases")
	git(root, "clone", "--bare", work, remote)
	baseCommit := git(remote, "rev-parse", "main")
	target := pr.Snapshot{Project: base.Project, Services: map[string]pr.Artifact{}}
	for id, art := range base.Services {
		art.Tag = "v2"
		art.Digest = "sha256:" + strings.Repeat("b", 64)
		target.Services[id] = art
	}
	kargoGVR := func(name string) schema.GroupVersionResource {
		return schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: name}
	}
	dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{kargoGVR("freights"): "FreightList", kargoGVR("promotions"): "PromotionList", {Version: "v1", Resource: "configmaps"}: "ConfigMapList"})
	cms, err := client.CoreV1().ConfigMaps(project.Namespace).List(ctx, meta.ListOptions{})
	must(err)
	for _, cm := range cms.Items {
		raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&cm)
		must(err)
		raw["apiVersion"], raw["kind"] = "v1", "ConfigMap"
		_, err = dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(project.Namespace).Create(ctx, &unstructured.Unstructured{Object: raw}, meta.CreateOptions{})
		must(err)
	}
	create := func(gvr schema.GroupVersionResource, ns, kind, name string, obj map[string]any) {
		t.Helper()
		obj["metadata"] = map[string]any{"name": name, "namespace": ns}
		obj["apiVersion"], obj["kind"] = gvr.Group+"/"+gvr.Version, kind
		_, err := dyn.Resource(gvr).Namespace(ns).Create(ctx, &unstructured.Unstructured{Object: obj}, meta.CreateOptions{})
		must(err)
	}
	ns := "kargo-shipnotes"
	physicalNS := "kargo-voiceai"
	origin := map[string]any{"kind": "Warehouse", "name": a.Warehouse}
	stageSpec := map[string]any{"requestedFreight": []any{map[string]any{"origin": origin, "sources": map[string]any{"stages": []any{a.SourceStage}}}}, "promotionTemplate": map[string]any{"spec": map[string]any{"steps": []any{
		map[string]any{"uses": "http", "as": "publish-release"},
		map[string]any{"uses": "argocd-update", "config": map[string]any{"apps": []any{map[string]any{"name": "physical-shipnotes-prod", "namespace": "argocd", "sources": []any{map[string]any{"repoURL": remote, "desiredRevision": "${{ outputs['publish-release'].commit }}", "updateTargetRevision": false}}}}}},
	}}}}
	create(kargoGVR("stages"), ns, "Stage", a.Stage, map[string]any{"spec": stageSpec})
	argoGVR := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	sourceRefs := []any{map[string]any{"repoURL": remote, "targetRevision": "HEAD", "ref": "values"}, map[string]any{"repoURL": remote, "targetRevision": "HEAD", "path": "charts/api"}, map[string]any{"repoURL": remote, "targetRevision": "HEAD", "path": "charts/worker"}}
	create(argoGVR, "argocd", "Application", "physical-shipnotes-prod", map[string]any{"spec": map[string]any{"project": "voiceai", "sources": sourceRefs}})
	argoApp, err := dyn.Resource(argoGVR).Namespace("argocd").Get(ctx, "physical-shipnotes-prod", meta.GetOptions{})
	must(err)
	argoApp.SetLabels(map[string]string{"suparship.io/project": "voiceai", "suparship.io/app": "shipnotes", "suparship.io/env": "prod"})
	argoApp.SetAnnotations(map[string]string{"kargo.akuity.io/authorized-stage": ns + ":" + a.Stage})
	_, err = dyn.Resource(argoGVR).Namespace("argocd").Update(ctx, argoApp, meta.UpdateOptions{})
	must(err)
	legacy := gitops.KargoStageName("shipnotes", "prod")
	create(kargoGVR("stages"), physicalNS, "Stage", legacy, map[string]any{})
	token := strings.Repeat("x", 32)
	for i, selection := range [][]string{{ids["api"]}, nil} {
		op := "single"
		if i == 1 {
			op = "whole"
		}
		q, change, err := pr.Prepare(ctx, a.ownership(), baseCommit, op, target, selection, true)
		must(err)
		a.Request = q
		raw, err := json.Marshal(a)
		must(err)
		must(os.WriteFile(filepath.Join(dir, "approval.json"), raw, 0600))
		freight := "freight-" + op
		create(kargoGVR("freights"), ns, "Freight", freight, map[string]any{"origin": origin, "commits": []any{map[string]any{"repoURL": remote, "id": q.Revision}}, "status": map[string]any{"verifiedIn": map[string]any{a.SourceStage: map[string]any{}}}})
		if i == 0 {
			if _, err := Submit(ctx, dyn, dir, "shipnotes", op); err == nil {
				t.Fatal("legacy physical stage accepted")
			}
			must(dyn.Resource(kargoGVR("stages")).Namespace(physicalNS).Delete(ctx, legacy, meta.DeleteOptions{}))
			create(kargoGVR("promotions"), physicalNS, "Promotion", "legacy-active", map[string]any{"spec": map[string]any{"stage": legacy}, "status": map[string]any{"phase": "Running"}})
			if _, err := Submit(ctx, dyn, dir, "shipnotes", op); err == nil {
				t.Fatal("legacy physical promotion accepted")
			}
			must(dyn.Resource(kargoGVR("promotions")).Namespace(physicalNS).Delete(ctx, "legacy-active", meta.DeleteOptions{}))
			if _, _, err := SubmitSelected(ctx, dyn, dir, "shipnotes", Selector{Operation: op, ServiceID: ids["worker"]}, false); err == nil {
				t.Fatal("wrong service approval")
			}
		}
		name, err := Submit(ctx, dyn, dir, "shipnotes", op)
		must(err)
		promotions := dyn.Resource(kargoGVR("promotions")).Namespace(ns)
		promo, err := promotions.Get(ctx, name, meta.GetOptions{})
		must(err)
		promo.Object["status"] = map[string]any{"phase": "Running"}
		promo, err = promotions.Update(ctx, promo, meta.UpdateOptions{})
		must(err)
		query := url.Values{"project": {ns}, "promotion": {name}, "stage": {a.Stage}, "freight": {freight}, "releaseCommit": {q.Revision}}
		send := func() pr.Result {
			t.Helper()
			w := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/publish?"+query.Encode(), nil)
			req.Header.Set("Authorization", "Bearer "+token)
			Handler(dyn, dir, token).ServeHTTP(w, req)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			var result pr.Result
			must(json.Unmarshal(w.Body.Bytes(), &result))
			return result
		}
		result := send()
		retry := send()
		if result.Commit != retry.Commit || !retry.Recovered || git(remote, "rev-parse", "main^") != baseCommit || len(result.Changed) != len(change.Changed) {
			t.Fatal("unexpected deployment or retry", result, retry, change)
		}
		paths := git(remote, "diff", "--name-only", baseCommit, result.Commit)
		expected := "envs/prod/voiceai/shipnotes/components/api/values.yaml\n" + d.Pointer
		if i == 1 {
			expected = "envs/prod/voiceai/shipnotes/components/worker/values.yaml\n" + d.Pointer
		}
		if paths != expected {
			t.Fatal("unexpected changed paths", paths)
		}
		promo.Object["status"] = map[string]any{"phase": "Succeeded", "state": map[string]any{"publish-release": map[string]any{"commit": result.Commit}}}
		_, err = promotions.Update(ctx, promo, meta.UpdateOptions{})
		must(err)
		argoApp, err = dyn.Resource(argoGVR).Namespace("argocd").Get(ctx, "physical-shipnotes-prod", meta.GetOptions{})
		must(err)
		argoApp.Object["status"] = map[string]any{"health": map[string]any{"status": "Healthy"}, "sync": map[string]any{"status": "Synced", "revisions": []any{result.Commit, result.Commit, result.Commit}, "comparedTo": map[string]any{"sources": sourceRefs}}}
		_, err = dyn.Resource(argoGVR).Namespace("argocd").Update(ctx, argoApp, meta.UpdateOptions{})
		must(err)
		binding := a.bindingForPlan(freight, inventory.Plan)
		binding.Promotion = name
		observation := kube.NewKargoStore(dyn).ObserveProjectRelease(ctx, binding)
		if observation.Health != "Healthy" || observation.ObservedCommit != result.Commit {
			t.Fatal("mapped multi-source observation", observation)
		}
		argoApp, err = dyn.Resource(argoGVR).Namespace("argocd").Get(ctx, "physical-shipnotes-prod", meta.GetOptions{})
		must(err)
		must(unstructured.SetNestedStringSlice(argoApp.Object, []string{result.Commit, result.Commit, baseCommit}, "status", "sync", "revisions"))
		_, err = dyn.Resource(argoGVR).Namespace("argocd").Update(ctx, argoApp, meta.UpdateOptions{})
		must(err)
		if observation = kube.NewKargoStore(dyn).ObserveProjectRelease(ctx, binding); observation.Health == "Healthy" || observation.ObservedCommit != "" {
			t.Fatal("mixed source revisions accepted", observation)
		}
		baseCommit = result.Commit
	}
}
