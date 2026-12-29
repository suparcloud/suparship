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

	"github.com/suparcloud/suparship/internal/project"
	pr "github.com/suparcloud/suparship/internal/projectrelease"
	"github.com/suparcloud/suparship/internal/servicemigration"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

// Exercise the real submission and HTTP path with simulated Kubernetes and
// Kargo objects. Both Git branches and the conditional push are real.
func TestMigrationToCallback(t *testing.T) {
	ctx := context.Background()
	p := project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: "demo"}, Spec: project.ProjectSpec{
		Environments: []project.Environment{{Name: "prod", Order: 1}},
		Services:     []project.Service{{Name: "api", Template: project.TemplateRef{Name: "web", Version: "1"}}},
	}}
	raw, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	k := fake.NewSimpleClientset(&core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: project.ConfigMapPrefix + "demo", Namespace: project.Namespace, ResourceVersion: "1"}, Data: map[string]string{project.ConfigMapKey: string(raw)}})
	inventory, err := servicemigration.Inventory(ctx, k, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = servicemigration.ImportShadow(ctx, k, inventory, "operator", "backup"); err != nil {
		t.Fatal(err)
	}
	id := inventory.Plan.Services[0].ID
	root, dir := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		b, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatal(e, string(b))
		}
		return strings.TrimSpace(string(b))
	}
	write := func(file string, v any) {
		t.Helper()
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.MkdirAll(filepath.Dir(file), 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(file, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	d := pr.Destination{Repo: root, Branch: "main", ReleaseBranch: "releases", Pointer: "current.json", Manifest: "release.json", Bindings: map[string][]pr.Binding{id: {{Path: "values.yaml", Repository: []string{"repository"}, Digest: []string{"digest"}}}}}
	a := Approval{Request: pr.Request{Operation: "op1", Project: "demo"}, Destination: d, Stage: "release-prod", Warehouse: "project-release", SourceStage: "release-validation", Expires: time.Now().Add(time.Hour), Environment: "prod", Generation: inventory.Plan.Fingerprint}
	owner := a.ownership()
	git("init", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@localhost")
	write(filepath.Join(root, owner.Path()), owner)
	art := pr.Artifact{Image: "example/api", Digest: "sha256:" + strings.Repeat("a", 64), Chart: "chart1", Config: "cfg1"}
	snapshot := pr.Snapshot{Project: "demo", Services: map[string]pr.Artifact{id: art}}
	write(filepath.Join(root, d.Pointer), snapshot)
	if err = os.WriteFile(filepath.Join(root, "values.yaml"), []byte("repository: example/api\ndigest: "+art.Digest+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "adopt")
	a.Request.Base = git("rev-parse", "HEAD")
	git("checkout", "-b", "releases")
	art.Digest = "sha256:" + strings.Repeat("b", 64)
	snapshot.Services[id] = art
	write(filepath.Join(root, d.Manifest), snapshot)
	git("add", ".")
	git("commit", "-m", "candidate")
	a.Request.Revision = git("rev-parse", "HEAD")
	a.Request.ID = snapshot.ID()
	write(filepath.Join(dir, "approval.json"), a)

	ns := "kargo-demo"
	gvr := func(resource string) schema.GroupVersionResource {
		return schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: resource}
	}
	dyn := dynfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr("freights"): "FreightList", gvr("promotions"): "PromotionList", {Version: "v1", Resource: "configmaps"}: "ConfigMapList"})
	cms, _ := k.CoreV1().ConfigMaps(project.Namespace).List(ctx, meta.ListOptions{})
	for i := range cms.Items {
		item, e := runtime.DefaultUnstructuredConverter.ToUnstructured(&cms.Items[i])
		if e != nil {
			t.Fatal(e)
		}
		item["apiVersion"] = "v1"
		item["kind"] = "ConfigMap"
		if _, e = dyn.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(project.Namespace).Create(ctx, &unstructured.Unstructured{Object: item}, meta.CreateOptions{}); e != nil {
			t.Fatal(e)
		}
	}
	create := func(resource, kind, name string, obj map[string]any) {
		obj["metadata"] = map[string]any{"namespace": ns, "name": name}
		obj["kind"] = kind
		obj["apiVersion"] = "kargo.akuity.io/v1alpha1"
		if _, e := dyn.Resource(gvr(resource)).Namespace(ns).Create(ctx, &unstructured.Unstructured{Object: obj}, meta.CreateOptions{}); e != nil {
			t.Fatal(e)
		}
	}
	imported, err := servicemigration.ImportedCatalog(ctx, dyn, "demo")
	if err != nil || imported == nil || len(imported.Services) != 1 || imported.Services[0].ID != id {
		t.Fatal(imported, err)
	}
	origin := map[string]any{"kind": "Warehouse", "name": a.Warehouse}
	create("freights", "Freight", "fr", map[string]any{"origin": origin, "commits": []any{map[string]any{"repoURL": root, "id": a.Request.Revision}}, "status": map[string]any{"verifiedIn": map[string]any{a.SourceStage: map[string]any{}}}})
	create("stages", "Stage", a.Stage, map[string]any{"spec": map[string]any{"requestedFreight": []any{map[string]any{"origin": origin, "sources": map[string]any{"stages": []any{a.SourceStage}}}}, "promotionTemplate": map[string]any{"spec": map[string]any{"steps": []any{map[string]any{"uses": "http", "as": "publish-release"}}}}}})
	create("stages", "Stage", "api-prod", map[string]any{})
	if _, err = Submit(ctx, dyn, dir, "demo", "op1"); err == nil {
		t.Fatal("accepted legacy writer")
	}
	if err = dyn.Resource(gvr("stages")).Namespace(ns).Delete(ctx, "api-prod", meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := reconcileApproved(ctx, dyn, dir); err != nil {
		t.Fatal(err)
	}
	if p, e := dyn.Resource(gvr("promotions")).Namespace(ns).List(ctx, meta.ListOptions{}); e != nil || len(p.Items) != 0 {
		t.Fatal("manual approval scheduled", e)
	}
	a.AutoSubmit = true
	write(filepath.Join(dir, "approval.json"), a)
	for i := 0; i < 2; i++ {
		if err := reconcileApproved(ctx, dyn, dir); err != nil {
			t.Fatal(err)
		}
	}
	if p, e := dyn.Resource(gvr("promotions")).Namespace(ns).List(ctx, meta.ListOptions{}); e != nil || len(p.Items) != 1 {
		t.Fatal("expected one scheduled Promotion", e)
	}
	name, err := Submit(ctx, dyn, dir, "demo", "op1")
	if err != nil {
		t.Fatal(err)
	}
	promotions := dyn.Resource(gvr("promotions")).Namespace(ns)
	promo, err := promotions.Get(ctx, name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	promo.Object["status"] = map[string]any{"phase": "Running"}
	if _, err = promotions.Update(ctx, promo, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	query := url.Values{"project": {ns}, "stage": {a.Stage}, "freight": {"fr"}, "promotion": {name}, "releaseCommit": {a.Request.Revision}}
	token := strings.Repeat("x", 32)
	send := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/publish?"+query.Encode(), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		Handler(dyn, dir, token).ServeHTTP(w, req)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	send(200)
	send(200)
	if git("rev-parse", "main^") != a.Request.Base || !strings.Contains(git("show", "main:values.yaml"), art.Digest) {
		t.Fatal("unexpected deployment")
	}
	a.Hold = true
	write(filepath.Join(dir, "approval.json"), a)
	send(403)
}
