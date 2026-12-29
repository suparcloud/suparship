package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/rbac"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestArgoLinks(t *testing.T) {
	org := &rbac.Org{Environments: []rbac.OrgEnvironment{{Name: "prod", DeployMode: rbac.DeployModeAll, ClusterRefs: []string{"east", "west"}}}}
	org.ResourceNaming.ArgoAppName = "{project}-{app}-{env}-{cluster}"
	ah := &appHandler{orgProvider: &staticOrgProvider{org: org}}
	app := appTestApp()
	app.Spec.Components = []domain.ComponentSpec{{Name: "web"}, {Name: "worker"}, {Name: "cache", Stateful: true}}
	env := &domain.AppEnvironment{EnvName: "prod"}
	links := func() []argoLink { return ah.argoLinks(context.Background(), "https://example.org/argo/", app, env) }
	if got := links(); len(got) != 4 || got[0].URL != "https://example.org/argo/applications/argocd/demo-hello-prod-east" || len(got[0].Components) != 2 || !got[1].Dedicated || got[3].Name != "demo-hello-prod-west-cache" {
		t.Fatalf("mixed: %+v", got)
	}
	env = appTestPreviewEnv()
	if got := links(); len(got) != 1 || got[0].Name != "hello-pr-1" || len(got[0].Components) != 2 {
		t.Fatalf("preview: %+v", got)
	}
	env = appTestStagingEnv()
	app.Spec.Components[0].Stateful = true
	app.Spec.Components[1].Stateful = true
	if got := links(); len(got) != 3 || !got[0].Dedicated {
		t.Fatalf("all stateful: %+v", got)
	}
	app.Spec.Components = app.Spec.Components[:1]
	if got := links(); len(got) != 1 || got[0].Dedicated {
		t.Fatalf("single: %+v", got)
	}
}

func TestArgoUISetting(t *testing.T) {
	store := gitops.NewConfigStore(kubefake.NewSimpleClientset())
	ctx := context.Background()
	if err := store.Save(ctx, &gitops.RepoConfig{RepoURL: "https://example.org/git"}); err != nil {
		t.Fatal(err)
	}
	h := gitopsHandler{store: store, logger: slog.Default(), activator: func(context.Context, *gitops.RepoConfig, string, string) error {
		t.Fatal("navigation activated publisher")
		return nil
	}}
	for raw, want := range map[string]int{"javascript:alert(1)": 400, "https://token@example.org": 400, "https://example.org/?token=x": 400, "https://example.org/ui": 200} {
		req := httptest.NewRequest("PUT", "/api/v1/gitops/config", strings.NewReader(`{"repoURL":"https://example.org/git","argoCDUIURL":"`+raw+`"}`))
		rec := httptest.NewRecorder()
		h.handleUpdateConfig(rec, req)
		if rec.Code != want {
			t.Fatalf("%s: %d", raw, rec.Code)
		}
	}
	var vals helmValues
	exporter := exportHandler{gitopsConfigStore: store}
	exporter.collectGitOps(ctx, &vals)
	if !strings.Contains(exportYAML(t, vals), "https://example.org/ui") {
		t.Fatal("missing browser URL in exported values")
	}
}

func TestArgoLinksLegacyAndFallback(t *testing.T) {
	store := newMemAppStore()
	app := appTestApp()
	app.Spec.Components = nil
	store.addApp(app)
	store.addEnv(appTestStagingEnv())
	for host, want := range map[string]string{"": "[]", "argo.example": "https://argo.example/applications/argocd/demo-hello-in-cluster"} {
		cfg := Config{ArgoServer: host}
		ah := appHandler{appStore: store, argoDefaultURL: cfg.argoDefaultURL}
		req := httptest.NewRequest("GET", "/", nil)
		req.SetPathValue("project", "demo")
		req.SetPathValue("app", "hello")
		req.SetPathValue("env", "staging")
		rec := httptest.NewRecorder()
		ah.handleArgoLinks(rec, req)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) || (host != "" && !strings.Contains(rec.Body.String(), `"components":["hello"]`)) {
			t.Fatal(rec.Body.String())
		}
	}
}

func TestArgoUIRequiresAdmin(t *testing.T) {
	h := gitopsHandler{store: gitops.NewConfigStore(kubefake.NewSimpleClientset()), admin: func(http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }
	}}
	req := httptest.NewRequest("PUT", "/", strings.NewReader(`{"repoURL":"https://example.org/git","argoCDUIURL":"https://example.org/ui"}`))
	rec := httptest.NewRecorder()
	h.handleUpdateConfig(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatal(rec.Code)
	}
}

func TestLiveServiceLinks(t *testing.T) {
	app := &domain.App{ProjectName: "voiceai", Name: "phone", TargetProject: "telephony"}
	app.Spec.Components = []domain.ComponentSpec{{Name: "web"}, {Name: "cache", Stateful: true}}
	var items []unstructured.Unstructured
	for _, cluster := range []string{"west", "east"} {
		for _, svc := range []string{"web", "cache", "platform"} {
			obj := unstructured.Unstructured{Object: map[string]any{}}
			obj.SetNamespace("argo-system")
			obj.SetName("telephony-" + cluster + "-" + svc)
			labels := map[string]string{"suparship.io/cluster": cluster}
			if svc == "web" {
				labels["suparship.io/service"] = svc
			}
			obj.SetLabels(labels)
			if svc != "platform" {
				obj.Object["spec"] = map[string]any{"sources": []any{map[string]any{"ref": "appvalues"}, map[string]any{"helm": map[string]any{"releaseName": "phone-" + svc}}}}
			}
			items = append(items, obj)
		}
	}
	got := liveArgoLinks("https://argo.example/ui/", app, items)
	if len(got) != 4 {
		t.Fatalf("targets %+v", got)
	}
	for i, link := range got {
		want := []string{"east-cache", "east-web", "west-cache", "west-web"}[i]
		if !link.Dedicated || link.URL != "https://argo.example/ui/applications/argo-system/telephony-"+want || len(link.Components) != 1 || link.Cluster+"-"+link.Components[0] != want {
			t.Fatalf("link %+v", link)
		}
	}
}
