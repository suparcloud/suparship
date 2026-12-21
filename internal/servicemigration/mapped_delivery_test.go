package servicemigration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/projectrelease"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func TestMappedDeliveryInventoryAndApprovalGeneration(t *testing.T) {
	ctx := context.Background()
	client, projects, apps, org := projectMappingFixture(t)
	app, err := apps.GetApp(ctx, "voiceai", "shipnotes")
	if err != nil {
		t.Fatal(err)
	}
	for i := range app.Spec.Components {
		c := &app.Spec.Components[i]
		c.Template = &domain.AppTemplateRef{Name: "chart", Version: "1"}
		if !c.Stateful {
			c.Images = []domain.ComponentImage{{TagKey: "image.tag"}}
		}
	}
	if err := apps.SaveApp(ctx, "voiceai", app); err != nil {
		t.Fatal(err)
	}
	if err := apps.SaveAppEnvironment(ctx, "voiceai", &domain.AppEnvironment{ProjectName: "voiceai", AppName: "shipnotes", EnvName: "prod", EnvType: domain.AppEnvProd, Namespace: "existing"}); err != nil {
		t.Fatal(err)
	}
	// A legacy-wide checkpoint cannot authorize an operation after mapping.
	old, err := Inventory(ctx, client, "voiceai")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ImportShadow(ctx, client, old, "operator", "backup"); err != nil {
		t.Fatal(err)
	}
	input := ProjectMappingInput{Teams: map[string]string{"voiceai": "developers"}}
	mappingPlan, err := PlanProjectMappings(ctx, projects, apps, org, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProjectMappings(ctx, client, input, mappingPlan.Generation); err != nil {
		t.Fatal(err)
	}
	logical, err := Inventory(ctx, client, "shipnotes")
	if err != nil {
		t.Fatal(err)
	}
	if logical.Plan.Project != "shipnotes" || logical.Plan.SourceProject != "voiceai" || logical.Plan.SourceApp != "shipnotes" || logical.Plan.MappingGeneration != mappingPlan.Generation || len(logical.Plan.Services) != 3 || len(logical.Plan.Blockers) != 0 {
		t.Fatal(logical.Plan)
	}
	deliverable := DeliveryCatalog(logical.Plan)
	if len(deliverable) != 2 {
		t.Fatal(deliverable)
	}
	d := projectrelease.Destination{Bindings: map[string][]projectrelease.Binding{}}
	for _, s := range deliverable {
		if s.Project != "voiceai" || s.App != "shipnotes" || s.CoupledGroup != "" || s.Stateful || s.ID != stableID("voiceai", "shipnotes", s.Component) {
			t.Fatal(s)
		}
		d.Bindings[s.ID] = []projectrelease.Binding{{Path: "envs/prod/voiceai/shipnotes/components/" + s.Component + "/values.yaml", Tag: []string{"image", "tag"}}}
	}
	if err := ValidateDeliveryBindings(logical.Plan, "prod", d); err != nil {
		t.Fatal(err)
	}
	for id, b := range d.Bindings {
		original := b[0]
		b[0].Path = "envs/prod/other/shipnotes/components/api/values.yaml"
		if err := ValidateDeliveryBindings(logical.Plan, "prod", d); err == nil {
			t.Fatal("cross-project physical path accepted")
		}
		b[0] = original
		b[0].Tag = []string{"sidecar", "tag"}
		if err := ValidateDeliveryBindings(logical.Plan, "prod", d); err == nil {
			t.Fatal("unselected chart image key accepted")
		}
		b[0] = original
		d.Bindings[id] = b
	}
	parent, err := Inventory(ctx, client, "voiceai")
	if err != nil || len(parent.Plan.Services) != 2 || parent.Plan.Fingerprint == old.Plan.Fingerprint {
		t.Fatal(parent, err)
	}
	if _, err := ImportShadow(ctx, client, logical, "operator", "logical-backup"); err != nil {
		t.Fatal(err)
	}
	makeDynamic := func() *dynamicfake.FakeDynamicClient {
		list, err := client.CoreV1().ConfigMaps(project.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		scheme := runtime.NewScheme()
		_ = corev1.AddToScheme(scheme)
		var objects []runtime.Object
		for i := range list.Items {
			objects = append(objects, &list.Items[i])
		}
		return dynamicfake.NewSimpleDynamicClient(scheme, objects...)
	}
	dyn := makeDynamic()
	loaded, err := LoadShadow(ctx, dyn, "shipnotes", logical.Plan.Fingerprint)
	if err != nil || !reflect.DeepEqual(loaded, logical.Plan) {
		t.Fatal(loaded, err)
	}
	if _, err := LoadShadow(ctx, dyn, "voiceai", old.Plan.Fingerprint); err == nil {
		t.Fatal("legacy broad generation accepted")
	}
	if err := RollbackProjectMappings(ctx, client, mappingPlan.Generation); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadShadow(ctx, makeDynamic(), "shipnotes", logical.Plan.Fingerprint); err == nil {
		t.Fatal("stale logical alias accepted")
	}
	if _, err := ImportedCatalog(ctx, makeDynamic(), "shipnotes"); err == nil {
		t.Fatal("stale imported catalog accepted")
	}
}

func TestMappedPreflightExcludesStatefulAndDisabled(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@localhost")
	plan := Plan{Project: "shipnotes", SourceProject: "demo", SourceApp: "shipnotes", MappingGeneration: "mapped", ImageTagKeys: map[string]string{}}
	d := projectrelease.Destination{Repo: dir, Branch: "main", ReleaseBranch: "releases", Pointer: "pointer.json", Manifest: "manifest.json", Bindings: map[string][]projectrelease.Binding{}}
	input := GitInput{Environment: "prod", Stage: "prod", Destination: d, Services: map[string]GitService{}}
	for _, name := range []string{"api", "worker", "db", "disabled"} {
		id := stableID("demo", "shipnotes", name)
		m := ServiceMapping{ID: id, Project: "demo", App: "shipnotes", Component: name, Enabled: name != "disabled", Stateful: name == "db"}
		plan.Services = append(plan.Services, m)
		plan.Destinations = append(plan.Destinations, Destination{ServiceID: id, Environment: "prod"})
		if !m.Enabled || m.Stateful {
			continue
		}
		p := "envs/prod/demo/shipnotes/components/" + name + "/values.yaml"
		file := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("image:\n  repository: example/"+name+"\n  tag: v1\n  digest: sha256:"+strings.Repeat("a", 64)+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		plan.ImageTagKeys[id] = "image.tag"
		input.Destination.Bindings[id] = []projectrelease.Binding{{Path: p, Repository: []string{"image", "repository"}, Tag: []string{"image", "tag"}, Digest: []string{"image", "digest"}}}
		input.Services[id] = GitService{Chart: "source/web@1", Config: "config"}
	}
	git("add", ".")
	git("commit", "-m", "legacy")
	input.Base = git("rev-parse", "HEAD")
	out, err := Preflight(ctx, plan, dir, input)
	if err != nil || len(out.Baseline.Services) != 2 || len(out.Destination.Groups) != 0 || len(out.Blockers) != 0 {
		t.Fatal(out, err)
	}
	if git("status", "--porcelain") != "" {
		t.Fatal("preflight modified checkout")
	}
}
