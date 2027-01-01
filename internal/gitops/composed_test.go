package gitops_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	domainapp "github.com/suparcloud/suparship/internal/app"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/tpl"
)

// webServiceTemplate is a minimal helm template used as the app "primary" when
// creating a composed app through the real app.Create pipeline.
func webServiceTemplate() *tpl.Template {
	return &tpl.Template{
		APIVersion: tpl.CurrentAPIVersion,
		Kind:       tpl.TemplateKind,
		Metadata:   tpl.Metadata{Name: "web-service", Version: "1.0.0"},
		Spec: tpl.TemplateSpec{
			Title:  "Web Service",
			Engine: tpl.Engine{Type: tpl.EngineHelm},
		},
	}
}

// keyedTemplateLoader is a minimal TemplateLoader stub: the publisher no
// longer reads component keys or values modes from templates, so the loader
// just resolves known names to an empty template.
type keyedTemplateLoader map[string]string

func (l keyedTemplateLoader) LoadTemplate(_ context.Context, name string) (*tpl.Template, error) {
	if _, ok := l[name]; !ok {
		return nil, nil
	}
	return &tpl.Template{}, nil
}

// composedApp is a two-component composed app: api (web-service) + worker
// (worker), each carrying its own Template — so AppSpec.IsComposed() is true.
// envFromTokenValues is the BYO envFrom wiring: the platform object names reach
// the chart only as resolved ((platform.*)) tokens in the component's overlay.
func envFromTokenValues() map[string]any {
	return map[string]any{
		"envCfg": "((platform.configMapName))",
		"envSec": "((platform.secretName))",
	}
}

// readEnvFromTokens reads back the resolved envCfg/envSec tokens from a composed
// component's published values.yaml.
func readEnvFromTokens(t *testing.T, dir, app, comp string) (cm, sec string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", app, "components", comp, "values.yaml"))
	if err != nil {
		t.Fatalf("read %s values.yaml: %v", comp, err)
	}
	var v struct {
		EnvCfg string `yaml:"envCfg"`
		EnvSec string `yaml:"envSec"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal %s: %v", comp, err)
	}
	return v.EnvCfg, v.EnvSec
}

func composedApp() *domain.App {
	return &domain.App{
		Name:        "bigly",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentType("web"), Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					// Platform wiring the BYO way: a token in the component's own
					// values overlay, resolved at publish.
					Values: map[string]any{
						"ingress": map[string]any{"host": "((platform.routingHost))"},
					}},
				{Name: "worker", Type: domain.ComponentType("worker"), Enabled: true,
					Template: &domain.AppTemplateRef{Name: "worker"}},
			},
		},
	}
}

// TestBuildComposedApplication_PerComponentVersions is what makes a
// component-level upgrade meaningful: two components on the SAME template but
// different versions must resolve to two distinct chart directories, so
// upgrading one leaves the other's bytes exactly where they were.
func TestBuildComposedApplication_PerComponentVersions(t *testing.T) {
	app := &domain.App{
		Name:        "bigly",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentType("web"), Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service", Version: "2.0.0"}},
				{Name: "web", Type: domain.ComponentType("web"), Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service", Version: "1.0.0"}},
			},
		},
	}
	manifest := gitops.BuildComposedApplication(app, gitops.ComposedBuildOptions{
		RepoURL:       "https://git/repo.git",
		AppName:       "demo-bigly-staging",
		EnvName:       "staging",
		ClusterServer: "https://c1",
		Namespace:     "bigly-staging",
		ComponentValues: map[string]string{
			"api": "envs/staging/demo/bigly/components/api/values.yaml",
			"web": "envs/staging/demo/bigly/components/web/values.yaml",
		},
	})

	// Name-sorted: api (2.0.0) then web (1.0.0), each under its own version dir.
	want := []string{"charts/web-service/2.0.0", "charts/web-service/1.0.0"}
	for i, wp := range want {
		if got := manifest.Spec.Sources[i+1].Path; got != wp {
			t.Errorf("chart source %d path = %q, want %q", i, got, wp)
		}
	}
}

// TestBuildComposedApplication asserts the rendered multi-source Application:
// a values-ref source plus one chart source per component (name-sorted), each
// with its own release name and per-component values file, and NO bare `source:`.
func TestBuildComposedApplication(t *testing.T) {
	app := composedApp()
	manifest := gitops.BuildComposedApplication(app, gitops.ComposedBuildOptions{
		RepoURL:       "https://git/repo.git",
		AppName:       "demo-bigly-staging",
		EnvName:       "staging",
		ClusterName:   "c1",
		ClusterServer: "https://c1",
		Namespace:     "bigly-staging",
		SyncAutomated: true,
		ComponentValues: map[string]string{
			"api":    "envs/staging/demo/bigly/components/api/values.yaml",
			"worker": "envs/staging/demo/bigly/components/worker/values.yaml",
		},
	})

	if got := len(manifest.Spec.Sources); got != 3 {
		t.Fatalf("Sources len = %d, want 3 (values-ref + 2 charts)", got)
	}
	// Source 0: values ref — no path, Ref set.
	ref := manifest.Spec.Sources[0]
	if ref.Ref != "appvalues" || ref.Path != "" || ref.Chart != "" {
		t.Errorf("source[0] = %+v, want values-ref {Ref:appvalues, no path/chart}", ref)
	}
	// Sources 1..2: chart sources, name-sorted → api before worker.
	wantCharts := []struct {
		path, release, values string
	}{
		{"charts/web-service/latest", "bigly-api", "$appvalues/envs/staging/demo/bigly/components/api/values.yaml"},
		{"charts/worker/latest", "bigly-worker", "$appvalues/envs/staging/demo/bigly/components/worker/values.yaml"},
	}
	for i, wc := range wantCharts {
		src := manifest.Spec.Sources[i+1]
		if src.Path != wc.path {
			t.Errorf("chart source %d path = %q, want %q", i, src.Path, wc.path)
		}
		if src.Helm == nil {
			t.Fatalf("chart source %d has nil Helm", i)
		}
		if src.Helm.ReleaseName != wc.release {
			t.Errorf("chart source %d releaseName = %q, want %q", i, src.Helm.ReleaseName, wc.release)
		}
		if len(src.Helm.ValueFiles) != 1 || src.Helm.ValueFiles[0] != wc.values {
			t.Errorf("chart source %d valueFiles = %v, want [%q]", i, src.Helm.ValueFiles, wc.values)
		}
	}

	if manifest.Spec.Project != "demo" {
		t.Errorf("project = %q, want demo", manifest.Spec.Project)
	}
	if manifest.Spec.Destination.Namespace != "bigly-staging" {
		t.Errorf("dest namespace = %q, want bigly-staging", manifest.Spec.Destination.Namespace)
	}

	out, err := yaml.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(out), "source:") {
		t.Errorf("rendered Application must not carry a bare `source:` alongside `sources:`\n%s", out)
	}
}

// TestWriteComposedAppTree_RendersFiles exercises the publisher's composed path
// end-to-end (no git): per-component values files under the canonical key, the
// rendered Application manifest, and the per-env composed App-of-Apps.
func TestWriteComposedAppTree_RendersFiles(t *testing.T) {
	dir := t.TempDir()
	app := composedApp()

	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		SyncAutomated: true,
		TemplateLoader: keyedTemplateLoader{
			"web-service": "web",
			"worker":      "worker",
		},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}

	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}

	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	// Per-component values: ONLY the component's own overlay, tokens resolved,
	// never an injected schema.
	for _, comp := range []string{"api", "worker"} {
		vpath := filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", comp, "values.yaml")
		raw, err := os.ReadFile(vpath)
		if err != nil {
			t.Fatalf("read %s values.yaml: %v", comp, err)
		}
		var v map[string]any
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatalf("unmarshal %s values.yaml: %v", comp, err)
		}
		for _, k := range []string{"app", "platform", "components", "routing", "suparship"} {
			if _, present := v[k]; present {
				t.Errorf("%s: published values must not contain injected key %q:\n%s", comp, k, raw)
			}
		}
	}
	// api's overlay token resolves to the per-component routing host.
	apiRaw, _ := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", "api", "values.yaml"))
	var api struct {
		Ingress struct{ Host string } `yaml:"ingress"`
	}
	if err := yaml.Unmarshal(apiRaw, &api); err != nil {
		t.Fatalf("unmarshal api values.yaml: %v", err)
	}
	if api.Ingress.Host != "bigly-api.staging.localhost" {
		t.Errorf("api ingress.host = %q, want bigly-api.staging.localhost (resolved ((platform.routingHost)))", api.Ingress.Host)
	}

	// Rendered Application manifest for the (app, cluster) target.
	manifestPath := filepath.Join(dir, "_composed-apps", "staging", "demo", "bigly", "_targets", "c1", "application.yaml")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read application.yaml: %v", err)
	}
	if strings.Contains(string(raw), "\nsource:") {
		t.Errorf("application.yaml must not carry a bare `source:`\n%s", raw)
	}
	var manifest gitops.Application
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("unmarshal application.yaml: %v", err)
	}
	if len(manifest.Spec.Sources) != 3 {
		t.Errorf("rendered Application Sources = %d, want 3", len(manifest.Spec.Sources))
	}
	if manifest.Metadata.Name != "demo-bigly-staging-c1" && manifest.Metadata.Name != "demo-bigly-c1" {
		t.Logf("rendered Application name = %q", manifest.Metadata.Name)
	}

	// Per-env composed App-of-Apps.
	rootPath := filepath.Join(dir, "_infra", "staging-composed-appset.yaml")
	rootRaw, err := os.ReadFile(rootPath)
	if err != nil {
		t.Fatalf("read composed App-of-Apps: %v", err)
	}
	var root gitops.Application
	if err := yaml.Unmarshal(rootRaw, &root); err != nil {
		t.Fatalf("unmarshal composed App-of-Apps: %v", err)
	}
	if root.Spec.Source.Directory == nil || !root.Spec.Source.Directory.Recurse {
		t.Errorf("composed App-of-Apps must be a recursive directory source, got %+v", root.Spec.Source)
	}
	if !strings.HasSuffix(root.Spec.Source.Path, "_composed-apps/staging") {
		t.Errorf("composed App-of-Apps path = %q, want …/_composed-apps/staging", root.Spec.Source.Path)
	}
}

// TestComposedApplicationsCarryResourcesFinalizer: rendered composed
// Application manifests are pruned by a parent directory app when their file
// disappears (component removal, preview teardown, undeploy) — without the
// resources finalizer that prune deletes only the Application object and
// orphans every workload in the namespace (the pr-close teardown bug).
func TestComposedApplicationsCarryResourcesFinalizer(t *testing.T) {
	app := composedApp()
	opts := gitops.ComposedBuildOptions{
		RepoURL: "https://git/repo.git", AppName: "demo-shipnotes-staging",
		EnvName: "staging", ClusterServer: "https://c1", Namespace: "ns",
		ComponentValues: map[string]string{"api": "a.yaml", "worker": "b.yaml"},
	}
	if m := gitops.BuildComposedApplication(app, opts); len(m.Metadata.Finalizers) != 1 || m.Metadata.Finalizers[0] != gitops.ArgoCDResourcesFinalizer {
		t.Errorf("composed Application finalizers = %v, want [%s]", m.Metadata.Finalizers, gitops.ArgoCDResourcesFinalizer)
	}
	c := app.Spec.Components[0]
	if m := gitops.BuildComponentApplication(app, c, opts); len(m.Metadata.Finalizers) != 1 || m.Metadata.Finalizers[0] != gitops.ArgoCDResourcesFinalizer {
		t.Errorf("component Application finalizers = %v, want [%s]", m.Metadata.Finalizers, gitops.ArgoCDResourcesFinalizer)
	}
}

// TestWriteComposedAppTree_Suspend asserts that suspending a composed app's env
// writes each component's suspend key into its OWN values.yaml — using the
// component template's SuspendKey, falling back to the app-level key — and that
// RESUMING (clearing the flag and republishing) drops the toggle, since the
// composed tree is fully rewritten each publish. Regression: the composed publish
// path previously ignored the suspend flag entirely, so suspend/resume committed
// nothing that scaled the component workloads down.
func TestWriteComposedAppTree_Suspend(t *testing.T) {
	dir := t.TempDir()
	app := composedApp()

	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		SyncAutomated: true,
		TemplateLoader: keyedTemplateLoader{
			"web-service": "web",
			"worker":      "worker",
		},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}

	// api inherits the app-level default key ("suspend"); worker declares a custom
	// key ("paused") via its component platform values — proving per-component
	// resolution and the app-level fallback in one publish.
	compPV := map[string]gitops.ComponentPlatformValues{
		"worker": {SuspendKey: "paused"},
	}
	envs := []gitops.AppPublishEnv{
		{EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
			Namespace: "bigly-staging", BaseDomain: "localhost",
			Clusters:                []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
			SuspendKey:              "suspend",
			ComponentPlatformValues: compPV},
	}
	compPath := func(comp string) string {
		return filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", comp, "values.yaml")
	}

	// Suspend: flag set → each component's values.yaml carries its suspend toggle.
	suspended := true
	app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{
		"staging": {Suspend: &suspended},
	}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("suspend publish: %v", err)
	}
	if got, _ := readRootMap(t, compPath("api"))["suspend"].(bool); !got {
		t.Errorf("suspended api: suspend = %v, want true", got)
	}
	if got, _ := readRootMap(t, compPath("worker"))["paused"].(bool); !got {
		t.Errorf("suspended worker: paused = %v, want true (custom component key)", got)
	}

	// Resume: clear the flag and republish → the toggle is gone from both components.
	app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{
		"staging": {Suspend: nil},
	}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("resume publish: %v", err)
	}
	if _, present := readRootMap(t, compPath("api"))["suspend"]; present {
		t.Errorf("resumed api must not carry a suspend key")
	}
	if _, present := readRootMap(t, compPath("worker"))["paused"]; present {
		t.Errorf("resumed worker must not carry a paused key")
	}
}

// TestWriteComposedAppTree_FanOut asserts a composed app deploying to MULTIPLE
// clusters in one env fans out: each cluster gets its own per-component values
// tree under _clusters/<cluster>/… (with that cluster's routing host and platform
// overlay) and its own rendered Application manifest under _targets/<cluster>/,
// mirroring the single-source fan-out. No shared components/ tree is written.
func TestWriteComposedAppTree_FanOut(t *testing.T) {
	dir := t.TempDir()
	app := composedApp()

	app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{
		"staging": {TargetClusters: []string{"c1", "c2"}, ClusterOverrides: map[string]domain.ClusterValueOverride{
			"c2": {ComponentValues: map[string]map[string]any{"api": {"replicaCount": 5}}},
		}},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		SyncAutomated: true,
		TemplateLoader: keyedTemplateLoader{
			"web-service": "web",
			"worker":      "worker",
		},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}

	// Two clusters, each with its own base domain, so the per-cluster routing host
	// must differ. A cluster-scoped platform overlay on "api" proves the right
	// cluster's overlay lands in the right file.
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "example.com",
		Clusters: []gitops.ClusterTarget{
			{Name: "c1", Server: "https://c1", BaseDomain: "c1.example.com"},
			{Name: "c2", Server: "https://c2", BaseDomain: "c2.example.com"},
		},
		ComponentPlatformValues: map[string]gitops.ComponentPlatformValues{
			"api": {Cluster: map[string]map[string]any{
				"c1": {"replicaCount": 3},
			}},
		},
	}}

	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	// The default target is c1. Explicit metadata should match only the
	// two selected generators, never c3 or the inherited default generator.
	metaBytes, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "meta.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]string
	if err := yaml.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatal(err)
	}
	clusters := append(envs[0].Clusters, gitops.ClusterTarget{Name: "c3", Server: "https://c3"})
	set := gitops.BuildPlatformAppSet(gitops.AppSetEnv{EnvName: "staging", Clusters: clusters, DefaultClusters: clusters[:1]}, "repo", gitops.AppSetOptions{})
	gens := set.Spec.Generators
	if len(gens) != 4 || len(gens[0].Matrix.Generators[1].List.Elements) != 1 || meta["scopedTargets"] != "true" {
		t.Fatalf("incorrect platform targeting: %v", meta)
	}
	for i, g := range gens[1:] {
		labels := g.Selector["matchLabels"].(map[string]string)
		for key, value := range labels {
			if (meta[key] == value) != (i < 2) {
				t.Errorf("wrong platform selector for %s", clusters[i].Name)
			}
		}
	}

	// No shared (non-fan-out) component values tree.
	shared := filepath.Join(dir, "envs", "staging", "demo", "bigly", "components")
	if _, err := os.Stat(shared); !os.IsNotExist(err) {
		t.Errorf("shared components/ tree must not exist in fan-out mode: %v", err)
	}

	type wantHost struct{ cluster, host string }
	for _, w := range []wantHost{
		{"c1", "bigly-api.staging.c1.example.com"},
		{"c2", "bigly-api.staging.c2.example.com"},
	} {
		vpath := filepath.Join(dir, "envs", "staging", "_clusters", w.cluster, "demo", "bigly", "components", "api", "values.yaml")
		raw, err := os.ReadFile(vpath)
		if err != nil {
			t.Fatalf("read %s api values.yaml: %v", w.cluster, err)
		}
		var v struct {
			Ingress      struct{ Host string } `yaml:"ingress"`
			ReplicaCount int                   `yaml:"replicaCount"`
		}
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatalf("unmarshal %s api values.yaml: %v", w.cluster, err)
		}
		if v.Ingress.Host != w.host {
			t.Errorf("%s: ingress.host = %q, want %q (resolved ((platform.routingHost)))", w.cluster, v.Ingress.Host, w.host)
		}
		// The cluster-scoped platform overlay (replicaCount:3) lands ONLY on c1.
		wantReplicas := 5
		if w.cluster == "c1" {
			wantReplicas = 3
		}
		if v.ReplicaCount != wantReplicas {
			t.Errorf("%s: replicaCount = %d, want %d (cluster-scoped overlay)", w.cluster, v.ReplicaCount, wantReplicas)
		}

		// Worker component values also fan out per cluster.
		wp := filepath.Join(dir, "envs", "staging", "_clusters", w.cluster, "demo", "bigly", "components", "worker", "values.yaml")
		worker, err := os.ReadFile(wp)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(worker), "replicaCount: 5") {
			t.Errorf("API override leaked to worker on %s", w.cluster)
		}

		// Per-cluster Application manifest, referencing this cluster's values tree.
		mpath := filepath.Join(dir, "_composed-apps", "staging", "demo", "bigly", "_targets", w.cluster, "application.yaml")
		mraw, err := os.ReadFile(mpath)
		if err != nil {
			t.Fatalf("read %s application.yaml: %v", w.cluster, err)
		}
		if !strings.Contains(string(mraw), "_clusters/"+w.cluster+"/demo/bigly/components/") {
			t.Errorf("%s: manifest must reference its own _clusters/%s values tree\n%s", w.cluster, w.cluster, mraw)
		}
		other := "c1"
		if w.cluster == "c1" {
			other = "c2"
		}
		if strings.Contains(string(mraw), "_clusters/"+other+"/") {
			t.Errorf("%s: manifest must not reference the other cluster %s\n%s", w.cluster, other, mraw)
		}
	}
}

// componentImageValues builds a per-component Values overlay setting the image
// under the chart's canonical component key ("web").
func componentImageValues(repo, tag string) map[string]any {
	return map[string]any{
		"components": map[string]any{
			"web": map[string]any{
				"image": map[string]any{"repository": repo, "tag": tag},
			},
		},
	}
}

// TestCreateThenRender_ComposedPerComponentImage closes the loop: build a
// composed app through the real app.Create ingest pipeline (two web-service
// components with DIFFERENT images set via their Values overlay) and render it
// with the publisher. Each component's values.yaml must carry its OWN image under
// the chart's canonical key — proving per-component config flows create → render.
func TestCreateThenRender_ComposedPerComponentImage(t *testing.T) {
	res, err := domainapp.Create(domainapp.CreateRequest{
		ProjectName: "demo",
		AppName:     "bigly",
		Template:    webServiceTemplate(), // app "primary"
		ExplicitComponents: []domain.ComponentSpec{
			{Name: "api", Type: domain.ComponentWeb, Enabled: true,
				Template: &domain.AppTemplateRef{Name: "web-service", Version: "1.0.0"},
				Values:   componentImageValues("ghcr.io/acme/api", "v1")},
			{Name: "frontend", Type: domain.ComponentWeb, Enabled: true,
				Template: &domain.AppTemplateRef{Name: "web-service", Version: "1.0.0"},
				Values:   componentImageValues("ghcr.io/acme/frontend", "v2")},
		},
	})
	if err != nil {
		t.Fatalf("app.Create: %v", err)
	}
	if !res.App.Spec.IsComposed() {
		t.Fatal("created app is not composed")
	}

	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:        "https://git/repo.git",
		SyncAutomated:  true,
		TemplateLoader: keyedTemplateLoader{"web-service": "web"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, res.App, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	// Each component projects onto the chart's canonical key "web" but keeps its
	// own image.
	for _, tc := range []struct{ comp, repo, tag string }{
		{"api", "ghcr.io/acme/api", "v1"},
		{"frontend", "ghcr.io/acme/frontend", "v2"},
	} {
		vpath := filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", tc.comp, "values.yaml")
		raw, err := os.ReadFile(vpath)
		if err != nil {
			t.Fatalf("read %s values.yaml: %v", tc.comp, err)
		}
		var v struct {
			Components map[string]struct {
				Image struct{ Repository, Tag string } `yaml:"image"`
			} `yaml:"components"`
		}
		if err := yaml.Unmarshal(raw, &v); err != nil {
			t.Fatalf("unmarshal %s values.yaml: %v", tc.comp, err)
		}
		got := v.Components["web"].Image
		if got.Repository != tc.repo || got.Tag != tc.tag {
			t.Errorf("%s: components.web.image = %s:%s, want %s:%s", tc.comp, got.Repository, got.Tag, tc.repo, tc.tag)
		}
	}
}

// TestSingleSourceAppliesComponentValues verifies the unified model's single-
// source path: a 1-component app (not composed) still applies its component's
// Values overlay onto the rendered values.yaml.
func TestSingleSourceAppliesComponentValues(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name:        "hello",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values: map[string]any{
						"components": map[string]any{
							"web": map[string]any{"image": map[string]any{"tag": "v9"}},
						},
					}},
			},
		},
	}
	if app.Spec.IsComposed() {
		t.Fatal("1-component app must not be composed")
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true, BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}
	p := newTestPublisher(t)
	if err := p.PublishAppFilesForTest(dir, app, envs); err != nil {
		t.Fatalf("PublishAppFilesForTest: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "hello", "values.yaml"))
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}
	var v struct {
		Components map[string]struct {
			Image struct{ Tag string } `yaml:"image"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal values.yaml: %v", err)
	}
	if got := v.Components["web"].Image.Tag; got != "v9" {
		t.Errorf("components.web.image.tag = %q, want v9 (from the component Values overlay)", got)
	}
}

// TestComposedPerComponentConfigProjection verifies per-component env scoping: a
// component that opts out of app vars (InheritAppVars=false) points its
// platform.configMapName at a curated <app>-<component>-config (built from its
// EnvVars, selecting/renaming an app-config key), gets no app secrets
// (platform.secretName ""), while an inheriting sibling keeps <app>-config/secrets.
func TestComposedPerComponentConfigProjection(t *testing.T) {
	dir := t.TempDir()
	no := false
	app := &domain.App{
		Name:        "bigly",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values:   envFromTokenValues()},
				{Name: "db", Type: domain.ComponentWorker, Enabled: true,
					Template:       &domain.AppTemplateRef{Name: "web-service"},
					InheritAppVars: &no,
					Values:         envFromTokenValues(),
					EnvVars: []domain.ComponentEnvVar{
						{Name: "DB_URL", FromConfig: "DATABASE_URL"},
						{Name: "POOL", Value: "10"},
					}},
			},
		},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:        "https://git/repo.git",
		TemplateLoader: keyedTemplateLoader{"web-service": "web"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		EnvVars:  map[string]string{"DATABASE_URL": "postgres://x", "OTHER": "y"},
	}}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	// The curated names are observable only through the resolved
	// ((platform.configMapName))/((platform.secretName)) tokens in each
	// component's own overlay (envFromTokenValues).
	// Inheriting component → app-wide objects.
	if cm, sec := readEnvFromTokens(t, dir, "bigly", "api"); cm != "bigly-config" || sec != "bigly-secrets" {
		t.Errorf("api tokens = %q/%q, want bigly-config/bigly-secrets", cm, sec)
	}
	// Opt-out component → its projection ConfigMap, no app secrets.
	if cm, sec := readEnvFromTokens(t, dir, "bigly", "db"); cm != "bigly-db-config" || sec != "" {
		t.Errorf("db tokens = %q/%q, want bigly-db-config/\"\"", cm, sec)
	}
	// The projection ConfigMap has the curated, resolved keys.
	raw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-db-configmap.yaml"))
	if err != nil {
		t.Fatalf("read component-db-configmap: %v", err)
	}
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(raw, &cm); err != nil {
		t.Fatalf("unmarshal db configmap: %v", err)
	}
	if cm.Data["DB_URL"] != "postgres://x" {
		t.Errorf("db configmap DB_URL = %q, want postgres://x (renamed from DATABASE_URL)", cm.Data["DB_URL"])
	}
	if cm.Data["POOL"] != "10" {
		t.Errorf("db configmap POOL = %q, want 10 (literal)", cm.Data["POOL"])
	}
	if _, leaked := cm.Data["OTHER"]; leaked {
		t.Error("db configmap must not include unselected app var OTHER")
	}
}

// TestComposedPerEnvComponentEnvVars: an environment's component variable
// override is projected for THAT env only. staging adds FEATURE_X and overrides
// LOG_LEVEL for api; prod carries no override, so api keeps the app-wide
// objects there (no component ConfigMap at all).
func TestComposedPerEnvComponentEnvVars(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name:        "bigly",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values:   envFromTokenValues()},
				{Name: "worker", Type: domain.ComponentWorker, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values:   envFromTokenValues()},
			},
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{
				"staging": {ComponentEnvVars: map[string]domain.ComponentEnvOverride{
					"api": {EnvVars: []domain.ComponentEnvVar{{Name: "FEATURE_X", Value: "on"}, {Name: "LOG_LEVEL", Value: "debug"}}},
				}},
			},
		},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:        "https://git/repo.git",
		TemplateLoader: keyedTemplateLoader{"web-service": "web"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	mkEnv := func(name string, order int, et domain.AppEnvironmentType) gitops.AppPublishEnv {
		return gitops.AppPublishEnv{
			EnvName: name, EnvType: et, Order: order, Bound: true,
			Namespace: "bigly-" + name, BaseDomain: "localhost",
			Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
			EnvVars:  map[string]string{"LOG_LEVEL": "info", "SHARED": "app"},
		}
	}
	envs := []gitops.AppPublishEnv{mkEnv("staging", 1, domain.AppEnvStaging), mkEnv("prod", 2, domain.AppEnvProd)}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-api-configmap.yaml"))
	if err != nil {
		t.Fatalf("staging must project api's override into its own ConfigMap: %v", err)
	}
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(raw, &cm); err != nil {
		t.Fatal(err)
	}
	if cm.Data["FEATURE_X"] != "on" || cm.Data["LOG_LEVEL"] != "debug" || cm.Data["SHARED"] != "app" {
		t.Errorf("staging api configmap = %+v, want inherited SHARED + env literals winning", cm.Data)
	}
	if _, err := os.Stat(filepath.Join(dir, "_app-resources", "prod", "demo", "bigly", "component-api-configmap.yaml")); !os.IsNotExist(err) {
		t.Errorf("prod has no override for api and must keep the app-wide objects (err=%v)", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-worker-configmap.yaml")); !os.IsNotExist(err) {
		t.Errorf("worker has no override anywhere (err=%v)", err)
	}
	// The stored spec is not mutated by the per-env fold.
	if app.Spec.Components[0].EnvVars != nil {
		t.Error("publish must not write env overrides back into the app-wide list")
	}
}

// TestSingleSourcePerEnvComponentEnvVars: the same for a 1-component app —
// prod curates a secret subset only in prod.
func TestSingleSourcePerEnvComponentEnvVars(t *testing.T) {
	dir := t.TempDir()
	off := false
	app := &domain.App{
		Name:        "solo",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values:   envFromTokenValues()},
			},
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{
				"prod": {ComponentEnvVars: map[string]domain.ComponentEnvOverride{
					"web": {InheritAppVars: &off, EnvVars: []domain.ComponentEnvVar{{Name: "ONLY", Value: "prod"}}},
				}},
			},
		},
	}
	mkEnv := func(name string, order int, et domain.AppEnvironmentType) gitops.AppPublishEnv {
		return gitops.AppPublishEnv{
			EnvName: name, EnvType: et, Order: order, Bound: true, BaseDomain: "localhost",
			Namespace: "solo-" + name,
			Clusters:  []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
			EnvVars:   map[string]string{"SHARED": "app"},
		}
	}
	envs := []gitops.AppPublishEnv{mkEnv("staging", 1, domain.AppEnvStaging), mkEnv("prod", 2, domain.AppEnvProd)}
	p := newTestPublisher(t)
	if err := p.PublishAppFilesForTest(dir, app, envs); err != nil {
		t.Fatalf("PublishAppFilesForTest: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "_app-resources", "staging", "demo", "solo", "component-web-configmap.yaml")); !os.IsNotExist(err) {
		t.Errorf("staging inherits app-wide objects; no projection expected (err=%v)", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "prod", "demo", "solo", "component-web-configmap.yaml"))
	if err != nil {
		t.Fatalf("prod must project the curated override: %v", err)
	}
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(raw, &cm); err != nil {
		t.Fatal(err)
	}
	if cm.Data["ONLY"] != "prod" {
		t.Errorf("prod configmap = %+v", cm.Data)
	}
	if _, leaked := cm.Data["SHARED"]; leaked {
		t.Error("curated prod projection must not include unselected app vars")
	}
}

// TestComposedInheritExtrasProjection verifies the inherit + extend/override
// posture: an INHERITING component with literal envVars gets its own
// <app>-<component>-config holding the app/env vars MERGED with the literals
// (literal wins), its ((platform.configMapName)) points there, and its
// ((platform.secretName)) keeps pointing at the APP-WIDE secret. A sibling
// without extras keeps the app-wide objects for both.
func TestComposedInheritExtrasProjection(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name:        "bigly",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values:   envFromTokenValues()},
				{Name: "worker", Type: domain.ComponentWorker, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "worker"},
					Values:   envFromTokenValues(),
					// Inheriting (no InheritAppVars set) + literals: one new
					// key, one override of an inherited key.
					EnvVars: []domain.ComponentEnvVar{
						{Name: "WORKER_ONLY", Value: "yes"},
						{Name: "LOG_LEVEL", Value: "debug"},
					}},
			},
		},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{RepoURL: "https://git/repo.git"})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		EnvVars:  map[string]string{"LOG_LEVEL": "info", "SHARED": "app"},
	}}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	// worker → its merged ConfigMap for config, the APP-WIDE secret for secrets.
	if cm, sec := readEnvFromTokens(t, dir, "bigly", "worker"); cm != "bigly-worker-config" || sec != "bigly-secrets" {
		t.Errorf("worker tokens = %q/%q, want bigly-worker-config/bigly-secrets", cm, sec)
	}
	// api (no extras) → app-wide both.
	if cm, sec := readEnvFromTokens(t, dir, "bigly", "api"); cm != "bigly-config" || sec != "bigly-secrets" {
		t.Errorf("api tokens = %q/%q, want bigly-config/bigly-secrets", cm, sec)
	}

	// The merged ConfigMap: inherited keys present, literal added, literal
	// override wins over the inherited value.
	raw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-worker-configmap.yaml"))
	if err != nil {
		t.Fatalf("read component-worker-configmap: %v", err)
	}
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(raw, &cm); err != nil {
		t.Fatalf("unmarshal worker configmap: %v", err)
	}
	if cm.Data["SHARED"] != "app" {
		t.Errorf("SHARED = %q, want app (inherited key must flow through)", cm.Data["SHARED"])
	}
	if cm.Data["WORKER_ONLY"] != "yes" {
		t.Errorf("WORKER_ONLY = %q, want yes (literal addition)", cm.Data["WORKER_ONLY"])
	}
	if cm.Data["LOG_LEVEL"] != "debug" {
		t.Errorf("LOG_LEVEL = %q, want debug (literal override wins)", cm.Data["LOG_LEVEL"])
	}
	// No secret projection for the extend/override posture.
	if _, err := os.Stat(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-worker-externalsecret.yaml")); !os.IsNotExist(err) {
		t.Errorf("inherit+extras must not render an ExternalSecret projection (err=%v)", err)
	}
}

// TestComposedPerComponentSecretProjection verifies the secret subset/rename: an
// opt-out component that selects app secret keys (FromSecret) points its
// platform.secretName at a curated <app>-<component>-secrets ExternalSecret whose
// data[] renames each selected key, resolved to the item that holds it.
func TestComposedPerComponentSecretProjection(t *testing.T) {
	dir := t.TempDir()
	no := false
	app := &domain.App{
		Name:        "bigly",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values:   envFromTokenValues()},
				{Name: "db", Type: domain.ComponentWorker, Enabled: true,
					Template:       &domain.AppTemplateRef{Name: "web-service"},
					InheritAppVars: &no,
					Values:         envFromTokenValues(),
					EnvVars: []domain.ComponentEnvVar{
						{Name: "DB_PASS", FromSecret: "DATABASE_PASSWORD"},
					}},
			},
		},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:        "https://git/repo.git",
		TemplateLoader: keyedTemplateLoader{"web-service": "web"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters:        []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		ScopeKeys:       gitops.ScopePresence{GlobalApp: true},
		ScopeSecretKeys: gitops.ScopeSecretKeys{GlobalApp: []string{"DATABASE_PASSWORD", "OTHER_SECRET"}},
	}}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	if _, sec := readEnvFromTokens(t, dir, "bigly", "api"); sec != "bigly-secrets" {
		t.Errorf("api ((platform.secretName)) = %q, want bigly-secrets", sec)
	}
	if _, sec := readEnvFromTokens(t, dir, "bigly", "db"); sec != "bigly-db-secrets" {
		t.Errorf("db ((platform.secretName)) = %q, want bigly-db-secrets", sec)
	}

	esRaw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-db-externalsecret.yaml"))
	if err != nil {
		t.Fatalf("read component-db-externalsecret: %v", err)
	}
	es := string(esRaw)
	if !strings.Contains(es, "name: bigly-db-secrets") {
		t.Errorf("ExternalSecret name mismatch:\n%s", es)
	}
	if !strings.Contains(es, "  data:") {
		t.Errorf("expected data[] projection, got:\n%s", es)
	}
	if !strings.Contains(es, `secretKey: "DB_PASS"`) || !strings.Contains(es, `property: "DATABASE_PASSWORD"`) {
		t.Errorf("expected DB_PASS←DATABASE_PASSWORD rename, got:\n%s", es)
	}
	if !strings.Contains(es, `key: "demo-bigly-global"`) {
		t.Errorf("expected resolution to the app-global item, got:\n%s", es)
	}
	if strings.Contains(es, "OTHER_SECRET") {
		t.Errorf("unselected key OTHER_SECRET must not appear, got:\n%s", es)
	}
}

// TestSingleSourceOptOut verifies per-component env scoping on the single-source
// path: a 1-component app that opts out of app vars points platform.configMapName
// at its curated projection and gets no app secrets.
func TestSingleSourceOptOut(t *testing.T) {
	dir := t.TempDir()
	no := false
	app := &domain.App{
		Name:        "solo",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template:       &domain.AppTemplateRef{Name: "web-service"},
					InheritAppVars: &no,
					Values:         envFromTokenValues(),
					EnvVars: []domain.ComponentEnvVar{
						{Name: "DB_URL", FromConfig: "DATABASE_URL"},
					}},
			},
		},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true, BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		EnvVars:  map[string]string{"DATABASE_URL": "postgres://x", "OTHER": "y"},
	}}
	p := newTestPublisher(t)
	if err := p.PublishAppFilesForTest(dir, app, envs); err != nil {
		t.Fatalf("PublishAppFilesForTest: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "solo", "values.yaml"))
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}
	var v struct {
		EnvCfg string `yaml:"envCfg"`
		EnvSec string `yaml:"envSec"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v.EnvCfg != "solo-web-config" || v.EnvSec != "" {
		t.Errorf("tokens = %q/%q, want solo-web-config/\"\"", v.EnvCfg, v.EnvSec)
	}
	cmRaw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "solo", "component-web-configmap.yaml"))
	if err != nil {
		t.Fatalf("read component config: %v", err)
	}
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(cmRaw, &cm); err != nil {
		t.Fatalf("unmarshal cm: %v", err)
	}
	if cm.Data["DB_URL"] != "postgres://x" {
		t.Errorf("DB_URL = %q, want postgres://x", cm.Data["DB_URL"])
	}
	if _, leaked := cm.Data["OTHER"]; leaked {
		t.Error("must not include unselected app var OTHER")
	}
}

// TestComposedComponentValuesOverlayOnly is the core BYO guarantee, universal
// since the canonical schema retirement: EVERY component gets ONLY its own
// overlay in values.yaml — with ((platform.*)) tokens resolved — and never an
// injected schema (app/components/routing/platform/containerPort/suparship).
func TestComposedComponentValuesOverlayOnly(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"}},
				{Name: "byo", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Values: map[string]any{
						"image":  map[string]any{"repository": "nginx", "tag": "latest"},
						"envCfg": "((platform.configMapName))",
					}},
			},
		},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	read := func(comp string) string {
		raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", comp, "values.yaml"))
		if err != nil {
			t.Fatalf("read %s values.yaml: %v", comp, err)
		}
		return string(raw)
	}

	// BYO component: ONLY its overlay, with the platform token resolved. No
	// injected canonical/platform schema.
	byo := read("byo")
	var byoDoc map[string]any
	if err := yaml.Unmarshal([]byte(byo), &byoDoc); err != nil {
		t.Fatalf("unmarshal byo values: %v", err)
	}
	for _, k := range []string{"app", "components", "routing", "platform", "containerPort", "suparship"} {
		if _, present := byoDoc[k]; present {
			t.Errorf("BYO passthrough values must NOT contain %q, got:\n%s", k, byo)
		}
	}
	if byoDoc["envCfg"] != "bigly-config" {
		t.Errorf("expected ((platform.configMapName)) resolved to bigly-config, got %v", byoDoc["envCfg"])
	}
	if img, _ := byoDoc["image"].(map[string]any); img == nil || img["repository"] != "nginx" {
		t.Errorf("expected the overlay image to survive, got:\n%s", byo)
	}

	// The sibling with no overlay of its own publishes an empty doc — never an
	// injected schema.
	var apiDoc map[string]any
	if err := yaml.Unmarshal([]byte(read("api")), &apiDoc); err != nil {
		t.Fatalf("unmarshal api values: %v", err)
	}
	if len(apiDoc) != 0 {
		t.Errorf("component without an overlay must publish {}, got keys %v", keysOf(apiDoc))
	}
}

// TestComposedPerEnvComponentValues verifies a component's base overlay is merged
// with the per-env override (EnvironmentDefaults[env].ComponentValues[name]) — the
// env override wins on key collisions and base keys survive.
func TestComposedPerEnvComponentValues(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Values: map[string]any{
						"replicaCount": 2,
						"image":        map[string]any{"repository": "nginx", "tag": "latest"},
					}},
			},
			// Override on the published (first) env so the merge is observable.
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{
				"staging": {ComponentValues: map[string]map[string]any{
					"web": {"replicaCount": 5},
				}},
			},
		},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	envs := []gitops.AppPublishEnv{
		{EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
			Namespace: "bigly-staging", BaseDomain: "localhost",
			Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}}},
	}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", "web", "values.yaml"))
	if err != nil {
		t.Fatalf("read web values: %v", err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["replicaCount"] != 5 {
		t.Errorf("replicaCount = %v, want 5 (per-env override wins over base 2)", m["replicaCount"])
	}
	// Base keys not overridden survive.
	img, _ := m["image"].(map[string]any)
	if img == nil || img["repository"] != "nginx" {
		t.Errorf("base image must survive the merge, got %v", m["image"])
	}
}

// TestComposedComponentIncludesPlatformOverrides verifies a composed component's
// rendered values include its PE-authored template overlays (env.ComponentPlatform
// Values: Default + Env[env] + Cluster[activeCluster]) layered BENEATH the
// component's own Values (which win) and a per-env override.
func TestComposedComponentIncludesPlatformOverrides(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo"},
			Components: []domain.ComponentSpec{
				// api overrides replicaCount → its own value wins over the platform layers.
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo"},
					Values:   map[string]any{"replicaCount": 5}},
				// worker has no override → the platform Env[staging] wins over Default.
				{Name: "worker", Type: domain.ComponentWorker, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo"}},
			},
		},
	}
	// Platform overlays (as the server adapter would thread them from the template +
	// org TemplateOverride) — same for both components here.
	pv := gitops.ComponentPlatformValues{
		Default: map[string]any{
			"envConfigMapName": "((platform.configMapName))",
			"replicaCount":     1,
		},
		Env:     map[string]any{"replicaCount": 3},
		Cluster: map[string]map[string]any{"c1": {"nodeSelector": map[string]any{"zone": "scus"}}},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		ComponentPlatformValues: map[string]gitops.ComponentPlatformValues{
			"api": pv, "worker": pv,
		},
	}}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteComposedAppTreeForTest: %v", err)
	}
	read := func(comp string) map[string]any {
		raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", comp, "values.yaml"))
		if err != nil {
			t.Fatalf("read %s values: %v", comp, err)
		}
		var m map[string]any
		if err := yaml.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal %s: %v", comp, err)
		}
		return m
	}

	api := read("api")
	// Platform Default reaches the component (token resolved by the passthrough marshal).
	if api["envConfigMapName"] == nil {
		t.Errorf("api must include the platform override envConfigMapName, got %v", api)
	}
	// Per-cluster overlay for the active cluster is applied.
	if ns, _ := api["nodeSelector"].(map[string]any); ns == nil || ns["zone"] != "scus" {
		t.Errorf("api must include the per-cluster overlay, got %v", api["nodeSelector"])
	}
	// The component's own Values win over Default+Env.
	if api["replicaCount"] != 5 {
		t.Errorf("api replicaCount = %v, want 5 (component Values wins over platform layers)", api["replicaCount"])
	}
	worker := read("worker")
	if worker["replicaCount"] != 3 {
		t.Errorf("worker replicaCount = %v, want 3 (platform Env wins over Default when no component override)", worker["replicaCount"])
	}
}

// TestStatefulComponentSeparateApplication verifies the addon/stateful primitive:
// a stateful component is EXCLUDED from the composed multi-source Application and
// rendered as its own prune-disabled Application (BuildComponentApplication).
func TestStatefulComponentSeparateApplication(t *testing.T) {
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service", Version: "1.0.0"}},
				{Name: "db", Type: domain.ComponentWorker, Enabled: true, Stateful: true,
					Template: &domain.AppTemplateRef{Name: "cnpg", Version: "0.1.0"}},
			},
		},
	}
	opts := gitops.ComposedBuildOptions{
		RepoURL: "https://git/repo.git", AppName: "demo-bigly-staging",
		EnvName: "staging", ClusterName: "c1", ClusterServer: "https://c1",
		Namespace: "bigly-staging", SyncAutomated: true,
		ComponentValues: map[string]string{
			"web": "envs/staging/demo/bigly/components/web/values.yaml",
			"db":  "envs/staging/demo/bigly/components/db/values.yaml",
		},
	}

	// Composed app: only the non-stateful web source (+ appvalues ref), Prune:true.
	composed := gitops.BuildComposedApplication(app, opts)
	if got := len(composed.Spec.Sources); got != 2 {
		t.Fatalf("composed Sources = %d, want 2 (appvalues + web only)", got)
	}
	for _, s := range composed.Spec.Sources {
		if s.Helm != nil && s.Helm.ReleaseName == "bigly-db" {
			t.Error("stateful db must NOT be a source in the composed Application")
		}
	}
	if composed.Spec.SyncPolicy.Automated == nil || !composed.Spec.SyncPolicy.Automated.Prune {
		t.Error("composed Application should keep Prune:true")
	}

	// Stateful db: its own Application, Prune:false, no Kargo annotation.
	dbApp := gitops.BuildComponentApplication(app, app.Spec.StatefulComponents()[0], opts)
	if dbApp.Metadata.Name != "demo-bigly-staging-db" {
		t.Errorf("db Application name = %q, want demo-bigly-staging-db", dbApp.Metadata.Name)
	}
	if len(dbApp.Spec.Sources) != 2 {
		t.Fatalf("db Application Sources = %d, want 2 (appvalues + chart)", len(dbApp.Spec.Sources))
	}
	if dbApp.Spec.SyncPolicy.Automated == nil || dbApp.Spec.SyncPolicy.Automated.Prune {
		t.Error("stateful db Application must have Prune:false")
	}
	if _, ok := dbApp.Metadata.Annotations["kargo.akuity.io/authorized-stage"]; ok {
		t.Error("stateful db Application must carry no Kargo annotation")
	}
}

// TestComposedPublishesStatefulComponentManifest is the integration counterpart:
// publishing a web+stateful-db app writes the composed application.yaml (web only)
// and a separate db-application.yaml (Prune:false) under the same _targets dir.
func TestComposedPublishesStatefulComponentManifest(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		ArgoCDRepoURL: "https://git/repo.git",
		SyncAutomated: true,
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"}},
				{Name: "db", Type: domain.ComponentWorker, Enabled: true, Stateful: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"}},
			},
		},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}
	if err := p.WriteAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteAppTreeForTest: %v", err)
	}
	tdir := filepath.Join(dir, "_composed-apps", "staging", "demo", "bigly", "_targets", "c1")
	main, err := os.ReadFile(filepath.Join(tdir, "application.yaml"))
	if err != nil {
		t.Fatalf("read composed application.yaml: %v", err)
	}
	if strings.Contains(string(main), "bigly-db") {
		t.Error("composed application.yaml must not reference the stateful db release")
	}
	dbManifest, err := os.ReadFile(filepath.Join(tdir, "db-application.yaml"))
	if err != nil {
		t.Fatalf("read db-application.yaml: %v", err)
	}
	if !strings.Contains(string(dbManifest), "prune: false") {
		t.Errorf("db Application must have prune: false, got:\n%s", dbManifest)
	}
	// The db still gets its per-component values file.
	if _, err := os.Stat(filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", "db", "values.yaml")); err != nil {
		t.Errorf("stateful db should still get its component values: %v", err)
	}
}

// TestComposedWarehouseSubscribesAllComponentImages verifies the Phase-1 image
// foundation: each composed component's declared image binding is collected and a
// single app Warehouse subscribes to every component's repository.
func TestComposedWarehouseSubscribesAllComponentImages(t *testing.T) {
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web"},
			Components: []domain.ComponentSpec{
				{Name: "web-1", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web"},
					Images:   []domain.ComponentImage{{Repository: "ghcr.io/bigly/web", TagKey: "image.tag"}}},
				{Name: "web-2", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web"},
					Images:   []domain.ComponentImage{{Repository: "ghcr.io/bigly/web2", TagKey: "image.tag"}}},
			},
		},
	}
	// resolved=nil → the explicit-repository legacy fallback path emits each image.
	imgs := gitops.CollectComponentImagesForTest(app, nil)
	if len(imgs) != 2 {
		t.Fatalf("collected %d images, want 2: %+v", len(imgs), imgs)
	}
	// Each image carries its owning component (for per-component promotion later).
	if imgs[0].Name != "web-1" || imgs[1].Name != "web-2" {
		t.Errorf("images must carry the owning component name, got %q/%q", imgs[0].Name, imgs[1].Name)
	}

	wh := gitops.BuildKargoWarehouse(app, gitops.KargoBuildOptions{
		Images:         imgs,
		KargoNamespace: "kargo-demo",
	})
	if len(wh.Spec.Subscriptions) != 2 {
		t.Fatalf("warehouse has %d subscriptions, want 2", len(wh.Spec.Subscriptions))
	}
	got := map[string]bool{}
	for _, s := range wh.Spec.Subscriptions {
		if s.Image != nil {
			got[s.Image.RepoURL] = true
		}
	}
	for _, repo := range []string{"ghcr.io/bigly/web", "ghcr.io/bigly/web2"} {
		if !got[repo] {
			t.Errorf("warehouse must subscribe to %q, got %v", repo, got)
		}
	}
}

// TestCollectComponentImages_DiscoveredAndFallback verifies the two resolution
// paths: a component whose selection was resolved from discovery (repository
// derived, in the env map) is emitted as-is; a component with an explicit legacy
// repository that discovery did NOT resolve falls back to watching that repo
// directly (with default tag pattern/strategy).
func TestCollectComponentImages_DiscoveredAndFallback(t *testing.T) {
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web"},
					Images:   []domain.ComponentImage{{TagKey: "components.web.image.tag"}}},
				{Name: "legacy", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web"},
					Images:   []domain.ComponentImage{{Repository: "ghcr.io/bigly/legacy", TagKey: "image.tag"}}},
			},
		},
	}
	// Only "api" was resolved from discovery; "legacy" has no resolved entry.
	resolved := map[string][]gitops.KargoImage{
		"api": {{Name: "api", Repository: "acr.io/api", TagKey: "components.web.image.tag",
			TagPattern: "^[0-9a-f]{7}$", SelectionStrategy: "NewestBuild"}},
	}
	got := gitops.CollectComponentImagesForTest(app, resolved)
	if len(got) != 2 {
		t.Fatalf("got %d images, want 2: %+v", len(got), got)
	}
	if got[0].Name != "api" || got[0].Repository != "acr.io/api" {
		t.Errorf("discovered image = %+v, want api/acr.io/api", got[0])
	}
	// Fallback: explicit legacy repo, defaults applied.
	if got[1].Name != "legacy" || got[1].Repository != "ghcr.io/bigly/legacy" {
		t.Errorf("fallback image = %+v, want legacy/ghcr.io/bigly/legacy", got[1])
	}
	if got[1].TagPattern != gitops.DefaultImageTagPattern || got[1].SelectionStrategy != gitops.DefaultImageSelectionStrategy {
		t.Errorf("fallback image defaults = %q/%q, want %q/%q", got[1].TagPattern, got[1].SelectionStrategy, gitops.DefaultImageTagPattern, gitops.DefaultImageSelectionStrategy)
	}
}

// TestComposedPublishesKargoCRsAndAnnotation verifies Phase-2 wiring: a composed
// pipeline app publishes a Kargo Warehouse + per-env Stage, and its rendered
// Application carries the authorized-stage annotation so the Stage may sync it.
func TestComposedPublishesKargoCRsAndAnnotation(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		ArgoCDRepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart"},
			Components: []domain.ComponentSpec{
				{Name: "web-1", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Images:   []domain.ComponentImage{{Repository: "ghcr.io/bigly/web", TagKey: "image.tag"}}},
				{Name: "web-2", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Images:   []domain.ComponentImage{{Repository: "ghcr.io/bigly/web2", TagKey: "image.tag"}}},
			},
		},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}
	if err := p.WriteAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("WriteAppTreeForTest: %v", err)
	}

	kargoDir := filepath.Join(dir, "_infra", "kargo")
	if m, _ := filepath.Glob(filepath.Join(kargoDir, "*bigly-warehouse.yaml")); len(m) != 1 {
		t.Errorf("expected a composed Kargo Warehouse, got %v", m)
	}
	if m, _ := filepath.Glob(filepath.Join(kargoDir, "*bigly-staging-stage.yaml")); len(m) != 1 {
		t.Errorf("expected a staging Kargo Stage, got %v", m)
	}

	appManifest := filepath.Join(dir, "_composed-apps", "staging", "demo", "bigly", "_targets", "c1", "application.yaml")
	raw, err := os.ReadFile(appManifest)
	if err != nil {
		t.Fatalf("read composed application: %v", err)
	}
	if !strings.Contains(string(raw), "kargo.akuity.io/authorized-stage") {
		t.Errorf("composed Application must carry the authorized-stage annotation, got:\n%s", raw)
	}
	// The annotation MUST be the project-qualified stage reference
	// "<kargo-project>:<stage>"; an unqualified stage name makes Kargo reject the
	// argocd-update with "…is not authorized".
	wantStage := "kargo-demo:bigly-staging"
	if !strings.Contains(string(raw), wantStage) {
		t.Errorf("composed Application authorized-stage must be project-qualified %q, got:\n%s", wantStage, raw)
	}
}

// TestComposedTagPreservedOnRepublish verifies per-component CD-tag preservation:
// with CD.Managed, a Kargo-committed tag in a component's values.yaml survives a
// republish instead of being reset to the overlay seed.
func TestComposedTagPreservedOnRepublish(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		ArgoCDRepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart"},
			CD:       domain.CDConfig{Managed: true},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Values:   map[string]any{"image": map[string]any{"tag": "seed"}},
					Images:   []domain.ComponentImage{{Repository: "ghcr.io/bigly/web", TagKey: "image.tag"}}},
			},
		},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}
	vpath := filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", "web", "values.yaml")

	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("initial publish: %v", err)
	}
	readTag := func() string {
		raw, err := os.ReadFile(vpath)
		if err != nil {
			t.Fatalf("read values: %v", err)
		}
		var m map[string]any
		if err := yaml.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		img, _ := m["image"].(map[string]any)
		if img == nil {
			return ""
		}
		s, _ := img["tag"].(string)
		return s
	}
	if got := readTag(); got != "seed" {
		t.Fatalf("initial image.tag = %q, want seed", got)
	}

	// Simulate a Kargo promotion committing a new tag into the values file.
	if err := os.WriteFile(vpath, []byte("image:\n  tag: promoted-abc123\n"), 0o644); err != nil {
		t.Fatalf("simulate promote: %v", err)
	}

	// Republish — the promoted tag must survive (not reset to the "seed" overlay).
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("republish: %v", err)
	}
	if got := readTag(); got != "promoted-abc123" {
		t.Errorf("republish reset the tag to %q, want promoted-abc123 preserved", got)
	}
}

// TestComposedTagPreservedAcrossFanOut covers the layout switch: a single-target
// env keeps component values under {project}/{app}/components/, a fan-out env
// under _clusters/{cluster}/. Adding a cluster moves the files, and the promoted
// tag must follow them instead of resetting to the overlay seed. A cluster that
// joins an existing fan-out picks up its siblings' tag.
func TestComposedTagPreservedAcrossFanOut(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		ArgoCDRepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "shop", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart"},
			CD:       domain.CDConfig{Managed: true},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Values:   map[string]any{"image": map[string]any{"tag": "seed"}},
					Images:   []domain.ComponentImage{{Repository: "registry.example.com/shop/web", TagKey: "image.tag"}}},
			},
		},
	}
	envWith := func(clusters ...string) []gitops.AppPublishEnv {
		var targets []gitops.ClusterTarget
		for _, c := range clusters {
			targets = append(targets, gitops.ClusterTarget{Name: c, Server: "https://" + c})
		}
		return []gitops.AppPublishEnv{{
			EnvName: "production", EnvType: domain.AppEnvProd, Order: 1, Bound: true,
			Namespace: "shop", BaseDomain: "localhost", Clusters: targets,
		}}
	}
	sharedPath := filepath.Join(dir, "envs", "production", "demo", "shop", "components", "web", "values.yaml")
	clusterPath := func(c string) string {
		return filepath.Join(dir, "envs", "production", "_clusters", c, "demo", "shop", "components", "web", "values.yaml")
	}
	readTag := func(path string) string {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var m struct {
			Image struct{ Tag string } `yaml:"image"`
		}
		if err := yaml.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal %s: %v", path, err)
		}
		return m.Image.Tag
	}

	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envWith("c1")); err != nil {
		t.Fatalf("initial publish: %v", err)
	}
	// Simulate a Kargo promotion into the single-target values file.
	if err := os.WriteFile(sharedPath, []byte("image:\n  tag: promoted-abc123\n"), 0o644); err != nil {
		t.Fatalf("simulate promote: %v", err)
	}

	// One cluster -> two: values move under _clusters/, the tag must move with them.
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envWith("c1", "c2")); err != nil {
		t.Fatalf("fan-out publish: %v", err)
	}
	for _, c := range []string{"c1", "c2"} {
		if got := readTag(clusterPath(c)); got != "promoted-abc123" {
			t.Errorf("after fan-out, %s image.tag = %q, want promoted-abc123", c, got)
		}
	}

	// A third cluster joins the fan-out: it takes the tag its siblings carry.
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envWith("c1", "c2", "c3")); err != nil {
		t.Fatalf("add-cluster publish: %v", err)
	}
	if got := readTag(clusterPath("c3")); got != "promoted-abc123" {
		t.Errorf("new cluster c3 image.tag = %q, want promoted-abc123", got)
	}

	// Back to one cluster: values return to the shared path, tag intact.
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envWith("c2")); err != nil {
		t.Fatalf("collapse publish: %v", err)
	}
	if got := readTag(sharedPath); got != "promoted-abc123" {
		t.Errorf("after collapse, image.tag = %q, want promoted-abc123", got)
	}
}

func TestComposedTemplateResolvedTagPreservedAndPinned(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		ArgoCDRepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart"},
			CD:       domain.CDConfig{Managed: true},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Values:   map[string]any{"image": map[string]any{"repository": "ghcr.io/bigly/web", "tag": ""}}},
			},
		},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		ComponentTemplateImages: map[string][]gitops.KargoImage{"web": {{Name: "web", Repository: "ghcr.io/bigly/web", TagKey: "image.tag"}}},
		Clusters:                []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}
	vpath := filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", "web", "values.yaml")

	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("initial publish: %v", err)
	}
	readTag := func() string {
		raw, err := os.ReadFile(vpath)
		if err != nil {
			t.Fatalf("read values: %v", err)
		}
		var m map[string]any
		if err := yaml.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		img, _ := m["image"].(map[string]any)
		if img == nil {
			return ""
		}
		s, _ := img["tag"].(string)
		return s
	}
	if got := readTag(); got != "" {
		t.Fatalf("initial image.tag = %q, want empty seed", got)
	}

	// Simulate a Kargo promotion committing a new tag into the values file.
	if err := os.WriteFile(vpath, []byte("image:\n  tag: promoted-abc123\n"), 0o644); err != nil {
		t.Fatalf("simulate promote: %v", err)
	}

	// Republish — the promoted tag must survive (not reset to the "seed" overlay).
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("republish: %v", err)
	}
	if got := readTag(); got != "promoted-abc123" {
		t.Errorf("republish reset the tag to %q, want promoted-abc123 preserved", got)
	}

	// A stable environment pin must override the previously promoted tag even
	// when there is no explicit ComponentSpec.Images selection.
	app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{
		"staging": {PinnedImageTag: "pr-894-f668d0b1"},
	}
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err != nil {
		t.Fatalf("pinned republish: %v", err)
	}
	if got := readTag(); got != "pr-894-f668d0b1" {
		t.Fatalf("pinned tag = %q", got)
	}
	// Reproduce an incomplete saved group: neither explicit nor resolved bindings
	// remain, but the stored overlay still has an empty tag. Publishing must fail
	// rather than committing that empty tag over the restored release.
	envs[0].ComponentTemplateImages = nil
	app.Spec.EnvironmentDefaults = nil
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, app, envs); err == nil || !strings.Contains(err.Error(), "refusing to clear image tag") {
		t.Fatalf("missing binding publish must reject cleared tag, got %v", err)
	}

}

// TestComposedPromoteMaterializesEnv verifies the composed promote path writes a
// target env's component values + rendered Application (so a higher env exists).
func TestComposedPromoteMaterializesEnv(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		ArgoCDRepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart"},
					Images:   []domain.ComponentImage{{Repository: "ghcr.io/bigly/web", TagKey: "image.tag"}}},
			},
		},
	}
	// Promote to prod (a non-base env that the initial pipeline publish skipped).
	prod := gitops.AppPublishEnv{
		EnvName: "prod", EnvType: domain.AppEnvProd, Order: 2, Bound: true,
		Namespace: "bigly-prod", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c2", Server: "https://c2"}},
	}
	if err := p.PublishComposedAppEnvForTest(context.Background(), dir, app, prod); err != nil {
		t.Fatalf("publish composed env: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "envs", "prod", "demo", "bigly", "components", "web", "values.yaml")); err != nil {
		t.Errorf("expected prod component values: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "_composed-apps", "prod", "demo", "bigly", "_targets", "c2", "application.yaml")); err != nil {
		t.Errorf("expected prod composed Application: %v", err)
	}
}

// TestComposedPromotionTemplatePerComponentFiles verifies the composed promotion
// template writes each component's promoted tag into its OWN
// components/<name>/values.yaml — one yaml-update step per component.
func TestComposedPromotionTemplatePerComponentFiles(t *testing.T) {
	app := &domain.App{Name: "bigly", ProjectName: "demo"}
	env := domain.AppEnvironment{AppName: "bigly", ProjectName: "demo", EnvName: "staging", EnvType: domain.AppEnvStaging}
	stage := gitops.BuildKargoStage(app, env, nil, gitops.KargoBuildOptions{
		Composed:      true,
		GitOpsRepoURL: "https://git/repo.git",
		Images: []gitops.KargoImage{
			{Name: "web-1", Repository: "ghcr.io/bigly/web", TagKey: "image.tag"},
			{Name: "web-2", Repository: "ghcr.io/bigly/web2", TagKey: "image.tag"},
		},
	})
	if stage.Spec.PromotionTemplate == nil {
		t.Fatal("expected a promotion template")
	}
	// Collect yaml-update step paths.
	paths := map[string]bool{}
	for _, step := range stage.Spec.PromotionTemplate.Spec.Steps {
		if step.Uses != "yaml-update" || !strings.HasSuffix(fmt.Sprint(step.Config["path"]), "/values.yaml") {
			continue
		}
		if p, ok := step.Config["path"].(string); ok {
			paths[p] = true
		}
	}
	// Each per-component tag value must be quote()-wrapped so a numeric-looking
	// tag is written as a string, not an int/float (akuity/kargo #3743).
	for _, step := range stage.Spec.PromotionTemplate.Spec.Steps {
		if step.Uses != "yaml-update" || !strings.HasSuffix(fmt.Sprint(step.Config["path"]), "/values.yaml") {
			continue
		}
		ups, _ := step.Config["updates"].([]map[string]any)
		for _, u := range ups {
			got, _ := u["value"].(string)
			if got != `${{ quote(imageFrom("ghcr.io/bigly/web").Tag) }}` &&
				got != `${{ quote(imageFrom("ghcr.io/bigly/web2").Tag) }}` {
				t.Errorf("composed yaml-update value not quote()-wrapped: %v", got)
			}
		}
	}
	want := []string{
		"./src/envs/staging/demo/bigly/components/web-1/values.yaml",
		"./src/envs/staging/demo/bigly/components/web-2/values.yaml",
	}
	if len(paths) != len(want) {
		t.Fatalf("expected %d per-component yaml-update steps, got %d: %v", len(want), len(paths), paths)
	}
	for _, w := range want {
		if !paths[w] {
			t.Errorf("missing yaml-update for %s, got %v", w, paths)
		}
	}
	// Base stage pulls direct from the Warehouse.
	if !stage.Spec.RequestedFreight[0].Sources.Direct {
		t.Error("base stage should pull direct from the warehouse")
	}
}

// TestComposedPromotionTemplateFanOut verifies that when a composed app fans out
// to several clusters, the promotion writes each component's tag into EVERY
// cluster's per-cluster values file (_clusters/<cluster>/…), matching where the
// publisher wrote them — so a promoted tag reaches all target clusters.
func TestComposedPromotionTemplateFanOut(t *testing.T) {
	app := &domain.App{Name: "bigly", ProjectName: "demo"}
	env := domain.AppEnvironment{AppName: "bigly", ProjectName: "demo", EnvName: "staging", EnvType: domain.AppEnvStaging}
	stage := gitops.BuildKargoStage(app, env, nil, gitops.KargoBuildOptions{
		Composed:      true,
		GitOpsRepoURL: "https://git/repo.git",
		Clusters: []gitops.ClusterTarget{
			{Name: "c1", Server: "https://c1"},
			{Name: "c2", Server: "https://c2"},
		},
		Images: []gitops.KargoImage{
			{Name: "api", Repository: "ghcr.io/bigly/api", TagKey: "image.tag"},
			{Name: "worker", Repository: "ghcr.io/bigly/worker", TagKey: "image.tag"},
		},
	})
	if stage.Spec.PromotionTemplate == nil {
		t.Fatal("expected a promotion template")
	}
	paths := map[string]bool{}
	for _, step := range stage.Spec.PromotionTemplate.Spec.Steps {
		if step.Uses != "yaml-update" || !strings.HasSuffix(fmt.Sprint(step.Config["path"]), "/values.yaml") {
			continue
		}
		if p, ok := step.Config["path"].(string); ok {
			paths[p] = true
		}
	}
	// One yaml-update per (cluster, component) = 2 × 2 = 4 steps.
	want := []string{
		"./src/envs/staging/_clusters/c1/demo/bigly/components/api/values.yaml",
		"./src/envs/staging/_clusters/c1/demo/bigly/components/worker/values.yaml",
		"./src/envs/staging/_clusters/c2/demo/bigly/components/api/values.yaml",
		"./src/envs/staging/_clusters/c2/demo/bigly/components/worker/values.yaml",
	}
	if len(paths) != len(want) {
		t.Fatalf("expected %d per-cluster×component yaml-update steps, got %d: %v", len(want), len(paths), paths)
	}
	for _, w := range want {
		if !paths[w] {
			t.Errorf("missing yaml-update for %s, got %v", w, paths)
		}
	}
}

// TestSingleToComposedTransitionPrunesTree verifies edit-to-composed cleanup: an
// app first published single-source (one chart values.yaml/app.yaml) that gains a
// second component becomes composed on republish, and the stale single-source
// files are pruned so ArgoCD drops the orphaned single-chart Application.
func TestSingleToComposedTransitionPrunesTree(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL: "https://git/repo.git",
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters: []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
	}}

	// 1) Single-source app (one component → single-chart render).
	single := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart", Version: "0.1.0"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart", Version: "0.1.0"}},
			},
		},
	}
	if err := p.WriteAppTreeForTest(context.Background(), dir, single, envs); err != nil {
		t.Fatalf("publish single: %v", err)
	}
	valuesPath := filepath.Join(dir, "envs", "staging", "demo", "bigly", "values.yaml")
	if _, err := os.Stat(valuesPath); err != nil {
		t.Fatalf("expected single-source values.yaml after single publish: %v", err)
	}

	// 2) Add a second component → composed. Republish into the same dir.
	composed := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "byo-chart", Version: "0.1.0"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart", Version: "0.1.0"}},
				{Name: "worker", Type: domain.ComponentWorker, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "byo-chart", Version: "0.1.0"}},
			},
		},
	}
	if err := p.WriteAppTreeForTest(context.Background(), dir, composed, envs); err != nil {
		t.Fatalf("publish composed: %v", err)
	}
	// Stale single-source values.yaml/app.yaml must be gone.
	if _, err := os.Stat(valuesPath); !os.IsNotExist(err) {
		t.Errorf("stale single-source values.yaml must be pruned after becoming composed (err=%v)", err)
	}
	// The per-cluster _targets/ tree must be gone too — otherwise the single-source
	// ApplicationSet (glob envs/*/*/*/_targets/*/app.yaml) keeps generating a phantom
	// Application whose ValuesPath points at the now-deleted values.yaml → render
	// fails with "no such file or directory".
	targetsDir := filepath.Join(dir, "envs", "staging", "demo", "bigly", "_targets")
	if _, err := os.Stat(targetsDir); !os.IsNotExist(err) {
		t.Errorf("stale single-source _targets/ must be pruned after becoming composed (err=%v)", err)
	}
	// Composed per-component values now exist.
	for _, comp := range []string{"web", "worker"} {
		cp := filepath.Join(dir, "envs", "staging", "demo", "bigly", "components", comp, "values.yaml")
		if _, err := os.Stat(cp); err != nil {
			t.Errorf("expected composed component values for %s: %v", comp, err)
		}
	}
}

// TestComposedProjectionPrunedOnRevert verifies that when a component reverts
// from opt-out (curated config + secret projections) back to inheriting the app
// vars, a republish removes the now-orphaned component-*-configmap.yaml /
// component-*-externalsecret.yaml so no stale ConfigMap/ExternalSecret lingers.
func TestComposedProjectionPrunedOnRevert(t *testing.T) {
	dir := t.TempDir()
	no := false
	yes := true
	mkApp := func(inherit bool) *domain.App {
		db := domain.ComponentSpec{
			Name: "db", Type: domain.ComponentWorker, Enabled: true,
			Template: &domain.AppTemplateRef{Name: "web-service"},
		}
		if inherit {
			db.InheritAppVars = &yes
		} else {
			db.InheritAppVars = &no
			db.EnvVars = []domain.ComponentEnvVar{
				{Name: "POOL", Value: "10"},
				{Name: "DB_PASS", FromSecret: "DATABASE_PASSWORD"},
			}
		}
		return &domain.App{
			Name: "bigly", ProjectName: "demo",
			Spec: domain.AppSpec{
				Template: domain.AppTemplateRef{Name: "web-service"},
				Components: []domain.ComponentSpec{
					{Name: "api", Type: domain.ComponentWeb, Enabled: true,
						Template: &domain.AppTemplateRef{Name: "web-service"}},
					db,
				},
			},
		}
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true,
		Namespace: "bigly-staging", BaseDomain: "localhost",
		Clusters:        []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		ScopeKeys:       gitops.ScopePresence{GlobalApp: true},
		ScopeSecretKeys: gitops.ScopeSecretKeys{GlobalApp: []string{"DATABASE_PASSWORD"}},
	}}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:        "https://git/repo.git",
		TemplateLoader: keyedTemplateLoader{"web-service": "web"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}

	cm := filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-db-configmap.yaml")
	es := filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "component-db-externalsecret.yaml")

	// 1) Opt-out publish writes both projections.
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, mkApp(false), envs); err != nil {
		t.Fatalf("publish opt-out: %v", err)
	}
	for _, f := range []string{cm, es} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("expected %s after opt-out publish: %v", filepath.Base(f), err)
		}
	}

	// 2) Republish with the component reverted to inherit — projections must go.
	if err := p.WriteComposedAppTreeForTest(context.Background(), dir, mkApp(true), envs); err != nil {
		t.Fatalf("publish inherit: %v", err)
	}
	for _, f := range []string{cm, es} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("expected %s pruned after revert to inherit (err=%v)", filepath.Base(f), err)
		}
	}
	// The app-wide env-configmap must survive the prune.
	if _, err := os.Stat(filepath.Join(dir, "_app-resources", "staging", "demo", "bigly", "env-configmap.yaml")); err != nil {
		t.Errorf("app-wide env-configmap should survive prune: %v", err)
	}
}

// TestPreviewOfOptOutAppProjectsComponentConfig: a preview CLONES its base env,
// so a 1-component app that curates its variables gets the same per-component
// projection inside the preview: its own ConfigMap (resolved from the preview's
// merged vars) and, when a selected secret key resolves, its own ExternalSecret;
// the preview's values.yaml points ((platform.*)) at them. The app-wide preview
// objects are still written (other consumers reference them).
func TestPreviewOfOptOutAppProjectsComponentConfig(t *testing.T) {
	dir := t.TempDir()
	no := false
	app := &domain.App{
		Name: "hello", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template:       &domain.AppTemplateRef{Name: "web-service"},
					InheritAppVars: &no,
					EnvVars: []domain.ComponentEnvVar{
						{Name: "DB_URL", FromConfig: "DATABASE_URL"},
						{Name: "TOKEN", FromSecret: "API_TOKEN"},
					}},
			},
			RawValues: envFromTokenValues(),
		},
	}
	p := newTestPublisher(t)
	spec := gitops.PreviewPublishSpec{
		PreviewName:     "pr-42",
		BaseEnv:         "staging",
		ClusterServer:   "https://kubernetes.default.svc",
		Namespace:       "demo-hello-preview-pr-42", // contains the preview name → resBase stays "hello"
		BaseDomain:      "localhost",
		EnvVars:         map[string]string{"DATABASE_URL": "postgres://pr", "OTHER": "y"},
		ScopeKeys:       gitops.ScopePresence{PreviewApp: true, GlobalApp: true},
		ScopeSecretKeys: gitops.ScopeSecretKeys{GlobalApp: []string{"API_TOKEN"}},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish preview: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "previews", "staging", "demo", "pr-42", "hello", "values.yaml"))
	if err != nil {
		t.Fatalf("read preview values.yaml: %v", err)
	}
	var v struct {
		EnvCfg string `yaml:"envCfg"`
		EnvSec string `yaml:"envSec"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v.EnvCfg != "hello-web-config" || v.EnvSec != "hello-web-secrets" {
		t.Errorf("preview tokens = %q/%q, want hello-web-config/hello-web-secrets (the component's own projection)", v.EnvCfg, v.EnvSec)
	}

	resDir := filepath.Join(dir, "_app-resources", "previews", "staging", "demo", "pr-42", "hello")
	if _, err := os.Stat(filepath.Join(resDir, "env-configmap.yaml")); err != nil {
		t.Errorf("app-wide preview env-configmap must still be written: %v", err)
	}
	cmRaw, err := os.ReadFile(filepath.Join(resDir, "component-web-configmap.yaml"))
	if err != nil {
		t.Fatalf("component projection missing in preview: %v", err)
	}
	var cm struct {
		Metadata struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(cmRaw, &cm); err != nil {
		t.Fatal(err)
	}
	if cm.Metadata.Name != "hello-web-config" || cm.Metadata.Namespace != "demo-hello-preview-pr-42" {
		t.Errorf("component configmap identity = %+v", cm.Metadata)
	}
	if cm.Data["DB_URL"] != "postgres://pr" {
		t.Errorf("DB_URL = %q, want resolved from the PREVIEW's merged vars", cm.Data["DB_URL"])
	}
	if _, leaked := cm.Data["OTHER"]; leaked {
		t.Error("curated projection must not include unselected vars")
	}
	esRaw, err := os.ReadFile(filepath.Join(resDir, "component-web-externalsecret.yaml"))
	if err != nil {
		t.Fatalf("component secret projection missing in preview: %v", err)
	}
	if !strings.Contains(string(esRaw), "name: hello-web-secrets") || !strings.Contains(string(esRaw), `secretKey: "TOKEN"`) || !strings.Contains(string(esRaw), `property: "API_TOKEN"`) {
		t.Errorf("component externalsecret should project TOKEN into hello-web-secrets:\n%s", esRaw)
	}
}

// TestPreviewComponentProjection_NoOverrideStaysAppLevel: a component with no
// variable settings of its own keeps the app-wide preview objects — the
// projection is opt-in by posture, so plain apps are untouched.
func TestPreviewComponentProjection_NoOverrideStaysAppLevel(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name: "hello", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"}},
			},
			RawValues: envFromTokenValues(),
		},
	}
	p := newTestPublisher(t)
	spec := gitops.PreviewPublishSpec{
		PreviewName: "pr-42", BaseEnv: "staging", ClusterServer: "https://kubernetes.default.svc",
		Namespace: "demo-hello-preview-pr-42", BaseDomain: "localhost",
		ScopeKeys: gitops.ScopePresence{PreviewApp: true},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish preview: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "previews", "staging", "demo", "pr-42", "hello", "values.yaml"))
	var v struct {
		EnvCfg string `yaml:"envCfg"`
		EnvSec string `yaml:"envSec"`
	}
	_ = yaml.Unmarshal(raw, &v)
	if v.EnvCfg != "hello-config" || v.EnvSec != "hello-secrets" {
		t.Errorf("preview tokens = %q/%q, want the app-wide objects", v.EnvCfg, v.EnvSec)
	}
	for _, root := range []string{
		filepath.Join(dir, "previews", "staging", "demo", "pr-42", "hello"),
		filepath.Join(dir, "_app-resources", "previews", "staging", "demo", "pr-42", "hello"),
	} {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err == nil && info != nil && !info.IsDir() && strings.HasPrefix(info.Name(), "component-") {
				t.Errorf("unexpected per-component projection in preview: %s", path)
			}
			return nil
		})
	}
}

// TestPreviewComponentProjection_SharedNamespaceSuffix: previews sharing one
// namespace (pattern without the preview name) suffix the component projection
// like the app-wide objects, so two previews of the same app don't collide.
func TestPreviewComponentProjection_SharedNamespaceSuffix(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name: "hello", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					EnvVars:  []domain.ComponentEnvVar{{Name: "EXTRA", Value: "1"}}},
			},
			RawValues: envFromTokenValues(),
		},
	}
	p := newTestPublisher(t)
	spec := gitops.PreviewPublishSpec{
		PreviewName: "pr-7", BaseEnv: "staging", ClusterServer: "https://kubernetes.default.svc",
		Namespace: "demo-previews", BaseDomain: "localhost",
		EnvVars:   map[string]string{"SHARED": "app"},
		ScopeKeys: gitops.ScopePresence{PreviewApp: true},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish preview: %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "previews", "staging", "demo", "pr-7", "hello", "values.yaml"))
	var v struct {
		EnvCfg string `yaml:"envCfg"`
		EnvSec string `yaml:"envSec"`
	}
	_ = yaml.Unmarshal(raw, &v)
	// inherit + extras: own ConfigMap (suffixed), app-wide (suffixed) secret.
	if v.EnvCfg != "hello-pr-7-web-config" || v.EnvSec != "hello-pr-7-secrets" {
		t.Errorf("preview tokens = %q/%q, want hello-pr-7-web-config/hello-pr-7-secrets", v.EnvCfg, v.EnvSec)
	}
	cmRaw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "previews", "staging", "demo", "pr-7", "hello", "component-web-configmap.yaml"))
	if err != nil {
		t.Fatalf("component projection missing: %v", err)
	}
	if !strings.Contains(string(cmRaw), "name: hello-pr-7-web-config") || !strings.Contains(string(cmRaw), `SHARED: "app"`) || !strings.Contains(string(cmRaw), `EXTRA: "1"`) {
		t.Errorf("suffixed inherit+extras projection wrong:\n%s", cmRaw)
	}
}

// TestComposedPreview_ComponentEnvVarsLayering: a composed preview renders each
// component with base env ⊕ preview band variable settings: api inherits and
// extends (base env adds FEATURE_X, the band overrides LOG_LEVEL), worker is
// curated app-wide and stays curated in the preview, and a sibling with nothing
// keeps the app-wide preview objects. Republishing without the overrides prunes
// the projections.
func TestComposedPreview_ComponentEnvVarsLayering(t *testing.T) {
	dir := t.TempDir()
	no := false
	app := &domain.App{
		Name: "bigly", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"}, Values: envFromTokenValues()},
				{Name: "worker", Type: domain.ComponentWorker, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "worker"}, Values: envFromTokenValues(),
					InheritAppVars: &no,
					EnvVars:        []domain.ComponentEnvVar{{Name: "MODE", Value: "worker"}, {Name: "DB", FromConfig: "DATABASE_URL"}}},
				{Name: "plain", Type: domain.ComponentWorker, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "worker"}, Values: envFromTokenValues()},
			},
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{
				"staging": {ComponentEnvVars: map[string]domain.ComponentEnvOverride{
					"api": {EnvVars: []domain.ComponentEnvVar{{Name: "FEATURE_X", Value: "on"}, {Name: "LOG_LEVEL", Value: "debug"}}},
				}},
				"prod": {ComponentEnvVars: map[string]domain.ComponentEnvOverride{
					"api": {EnvVars: []domain.ComponentEnvVar{{Name: "FEATURE_X", Value: "prod-only"}}},
				}},
				domain.PreviewOverrideKey: {ComponentEnvVars: map[string]domain.ComponentEnvOverride{
					"api": {EnvVars: []domain.ComponentEnvVar{{Name: "LOG_LEVEL", Value: "trace"}}},
				}},
			},
		},
	}
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL: "https://git/repo.git", ArgoCDRepoURL: "https://git/repo.git", SyncAutomated: true,
		TemplateLoader: keyedTemplateLoader{"web-service": "web", "worker": "worker"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	spec := gitops.PreviewPublishSpec{
		PreviewName: "pr-9", BaseEnv: "staging", ClusterServer: "https://kubernetes.default.svc",
		Namespace: "demo-bigly-pr-9", BaseDomain: "localhost", ImageTag: "abc1234",
		EnvVars:   map[string]string{"LOG_LEVEL": "info", "SHARED": "app", "DATABASE_URL": "postgres://pr"},
		ScopeKeys: gitops.ScopePresence{PreviewApp: true},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish composed preview: %v", err)
	}
	resDir := filepath.Join(dir, "_app-resources", "previews", "staging", "demo", "pr-9", "bigly")
	readCM := func(comp string) map[string]string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(resDir, "component-"+comp+"-configmap.yaml"))
		if err != nil {
			t.Fatalf("%s projection missing: %v", comp, err)
		}
		var cm struct {
			Data map[string]string `yaml:"data"`
		}
		if err := yaml.Unmarshal(raw, &cm); err != nil {
			t.Fatal(err)
		}
		return cm.Data
	}
	api := readCM("api")
	if api["SHARED"] != "app" || api["FEATURE_X"] != "on" || api["LOG_LEVEL"] != "trace" {
		t.Errorf("api preview vars = %v, want inherited SHARED, base-env FEATURE_X=on, band LOG_LEVEL=trace", api)
	}
	worker := readCM("worker")
	if worker["MODE"] != "worker" || worker["DB"] != "postgres://pr" {
		t.Errorf("worker preview vars = %v", worker)
	}
	if _, leaked := worker["SHARED"]; leaked {
		t.Error("curated worker must not inherit unselected vars in the preview")
	}
	if _, err := os.Stat(filepath.Join(resDir, "component-plain-configmap.yaml")); !os.IsNotExist(err) {
		t.Errorf("plain component has no variable settings and must keep the app-wide objects (err=%v)", err)
	}
	// Each component's values point at its own projection (or the app-wide objects).
	compDir := filepath.Join(dir, "previews", "staging", "demo", "pr-9", "bigly", "components")
	tokens := func(comp string) (string, string) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(compDir, comp, "values.yaml"))
		if err != nil {
			t.Fatalf("read %s values: %v", comp, err)
		}
		var v struct {
			EnvCfg string `yaml:"envCfg"`
			EnvSec string `yaml:"envSec"`
		}
		_ = yaml.Unmarshal(raw, &v)
		return v.EnvCfg, v.EnvSec
	}
	if cm, sec := tokens("api"); cm != "bigly-api-config" || sec != "bigly-secrets" {
		t.Errorf("api tokens = %q/%q, want bigly-api-config/bigly-secrets (extend keeps app-wide secret)", cm, sec)
	}
	if cm, sec := tokens("worker"); cm != "bigly-worker-config" || sec != "" {
		t.Errorf("worker tokens = %q/%q, want bigly-worker-config/\"\" (curated, no secret keys)", cm, sec)
	}
	if cm, sec := tokens("plain"); cm != "bigly-config" || sec != "bigly-secrets" {
		t.Errorf("plain tokens = %q/%q, want the app-wide objects", cm, sec)
	}
	// The stored spec is untouched by the preview fold.
	if app.Spec.Components[0].EnvVars != nil {
		t.Error("preview publish must not write effective vars back into the spec")
	}

	// Revert every override and republish: the projections are pruned.
	app.Spec.EnvironmentDefaults = nil
	app.Spec.Components[1].InheritAppVars = nil
	app.Spec.Components[1].EnvVars = nil
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("republish: %v", err)
	}
	for _, comp := range []string{"api", "worker"} {
		if _, err := os.Stat(filepath.Join(resDir, "component-"+comp+"-configmap.yaml")); !os.IsNotExist(err) {
			t.Errorf("%s projection should be pruned after revert (err=%v)", comp, err)
		}
	}
}

// TestSingleSourceProjectionPrunedOnRevert is the single-source counterpart of
// TestComposedProjectionPrunedOnRevert: a 1-component opt-out app writes its
// projections, and reverting to inherit prunes them on republish.
func TestSingleSourceProjectionPrunedOnRevert(t *testing.T) {
	dir := t.TempDir()
	no := false
	yes := true
	mkApp := func(inherit bool) *domain.App {
		web := domain.ComponentSpec{
			Name: "web", Type: domain.ComponentWeb, Enabled: true,
			Template: &domain.AppTemplateRef{Name: "web-service"},
		}
		if inherit {
			web.InheritAppVars = &yes
		} else {
			web.InheritAppVars = &no
			web.EnvVars = []domain.ComponentEnvVar{{Name: "TOKEN", FromSecret: "API_TOKEN"}}
		}
		return &domain.App{
			Name: "solo", ProjectName: "demo",
			Spec: domain.AppSpec{
				Template:   domain.AppTemplateRef{Name: "web-service"},
				Components: []domain.ComponentSpec{web},
			},
		}
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true, BaseDomain: "localhost",
		Clusters:        []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		ScopeKeys:       gitops.ScopePresence{EnvApp: true},
		ScopeSecretKeys: gitops.ScopeSecretKeys{EnvApp: []string{"API_TOKEN"}},
	}}
	p := newTestPublisher(t)

	cm := filepath.Join(dir, "_app-resources", "staging", "demo", "solo", "component-web-configmap.yaml")
	es := filepath.Join(dir, "_app-resources", "staging", "demo", "solo", "component-web-externalsecret.yaml")

	if err := p.PublishAppFilesForTest(dir, mkApp(false), envs); err != nil {
		t.Fatalf("publish opt-out: %v", err)
	}
	for _, f := range []string{cm, es} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("expected %s after opt-out publish: %v", filepath.Base(f), err)
		}
	}
	if err := p.PublishAppFilesForTest(dir, mkApp(true), envs); err != nil {
		t.Fatalf("publish inherit: %v", err)
	}
	for _, f := range []string{cm, es} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("expected %s pruned after revert (err=%v)", filepath.Base(f), err)
		}
	}
}

// TestSingleSourceSecretProjection verifies secret subset/rename on the
// single-source path: a 1-component opt-out app that selects app secret keys
// points platform.secretName at its curated <app>-<component>-secrets and writes
// the data[] ExternalSecret.
func TestSingleSourceSecretProjection(t *testing.T) {
	dir := t.TempDir()
	no := false
	app := &domain.App{
		Name:        "solo",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template:       &domain.AppTemplateRef{Name: "web-service"},
					InheritAppVars: &no,
					Values:         envFromTokenValues(),
					EnvVars: []domain.ComponentEnvVar{
						{Name: "TOKEN", FromSecret: "API_TOKEN"},
					}},
			},
		},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true, BaseDomain: "localhost",
		Clusters:        []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		ScopeKeys:       gitops.ScopePresence{EnvApp: true},
		ScopeSecretKeys: gitops.ScopeSecretKeys{EnvApp: []string{"API_TOKEN"}},
	}}
	p := newTestPublisher(t)
	if err := p.PublishAppFilesForTest(dir, app, envs); err != nil {
		t.Fatalf("PublishAppFilesForTest: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "solo", "values.yaml"))
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}
	var v struct {
		EnvSec string `yaml:"envSec"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v.EnvSec != "solo-web-secrets" {
		t.Errorf("((platform.secretName)) = %q, want solo-web-secrets", v.EnvSec)
	}
	esRaw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "solo", "component-web-externalsecret.yaml"))
	if err != nil {
		t.Fatalf("read component externalsecret: %v", err)
	}
	es := string(esRaw)
	if !strings.Contains(es, "  data:") || !strings.Contains(es, `secretKey: "TOKEN"`) || !strings.Contains(es, `property: "API_TOKEN"`) {
		t.Errorf("expected TOKEN←API_TOKEN data[] projection, got:\n%s", es)
	}
	// env-app item under project demo, app solo, env staging.
	if !strings.Contains(es, `key: "demo-solo-env-staging"`) {
		t.Errorf("expected resolution to the env-app item, got:\n%s", es)
	}
}

// TestSingleSourceInheritExtras is the 1-component variant of the inherit +
// extend/override posture: the sole component's merged ConfigMap backs
// ((platform.configMapName)) while ((platform.secretName)) stays app-wide.
func TestSingleSourceInheritExtras(t *testing.T) {
	dir := t.TempDir()
	app := &domain.App{
		Name:        "solo",
		ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "web", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"},
					Values:   envFromTokenValues(),
					EnvVars: []domain.ComponentEnvVar{
						{Name: "EXTRA", Value: "1"},
						{Name: "LOG_LEVEL", Value: "debug"},
					}},
			},
		},
	}
	envs := []gitops.AppPublishEnv{{
		EnvName: "staging", EnvType: domain.AppEnvStaging, Order: 1, Bound: true, BaseDomain: "localhost",
		Namespace: "solo-staging",
		Clusters:  []gitops.ClusterTarget{{Name: "c1", Server: "https://c1"}},
		EnvVars:   map[string]string{"LOG_LEVEL": "info", "SHARED": "app"},
	}}
	p := newTestPublisher(t)
	if err := p.PublishAppFilesForTest(dir, app, envs); err != nil {
		t.Fatalf("PublishAppFilesForTest: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "envs", "staging", "demo", "solo", "values.yaml"))
	if err != nil {
		t.Fatalf("read values.yaml: %v", err)
	}
	var v struct {
		EnvCfg string `yaml:"envCfg"`
		EnvSec string `yaml:"envSec"`
	}
	if err := yaml.Unmarshal(raw, &v); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if v.EnvCfg != "solo-web-config" || v.EnvSec != "solo-secrets" {
		t.Errorf("tokens = %q/%q, want solo-web-config/solo-secrets", v.EnvCfg, v.EnvSec)
	}
	cmRaw, err := os.ReadFile(filepath.Join(dir, "_app-resources", "staging", "demo", "solo", "component-web-configmap.yaml"))
	if err != nil {
		t.Fatalf("read component config: %v", err)
	}
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	if err := yaml.Unmarshal(cmRaw, &cm); err != nil {
		t.Fatalf("unmarshal cm: %v", err)
	}
	if cm.Data["SHARED"] != "app" || cm.Data["EXTRA"] != "1" || cm.Data["LOG_LEVEL"] != "debug" {
		t.Errorf("merged data wrong: %+v", cm.Data)
	}

	// Reverting to no extras prunes the projection on republish.
	app.Spec.Components[0].EnvVars = nil
	if err := p.PublishAppFilesForTest(dir, app, envs); err != nil {
		t.Fatalf("republish without extras: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "_app-resources", "staging", "demo", "solo", "component-web-configmap.yaml")); !os.IsNotExist(err) {
		t.Errorf("expected component configmap pruned after extras removed (err=%v)", err)
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestComposedPreview_OnlyEnabledComponents verifies composed preview publishing:
// only components with preview enabled (web/worker by default; stateful + job/cron
// off) render into the preview — their per-component values + the multi-source
// Application manifest — while disabled components (a stateful DB, a migration job)
// are omitted entirely.
// A preview clones its base env, so a composed component's BASE-ENV values
// override (EnvironmentDefaults[baseEnv].ComponentValues) must reach the
// preview's component values — the composed path used to render only the
// component's base Values, dropping everything the stable env set per
// component (resources, feature flags, env-specific config). Layering above
// it is unchanged: template preview defaults and the app's preview band win.
func TestComposedPreview_InheritsBaseEnvComponentValues(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:        "https://git/repo.git",
		ArgoCDRepoURL:  "https://git/repo.git",
		SyncAutomated:  true,
		TemplateLoader: keyedTemplateLoader{"worker": "worker", "web-service": "web"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "voiceai-lk-sh", ProjectName: "voiceai",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"}},
				{Name: "express-caller", Type: domain.ComponentType("worker"), Enabled: true,
					Template: &domain.AppTemplateRef{Name: "worker"},
					Values: map[string]any{
						"maxAgents": 20,
						"caller":    map[string]any{"agentName": "base", "serverType": "EXPRESS"},
					}},
			},
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{
				// What staging itself renders with.
				"staging": {ComponentValues: map[string]map[string]any{
					"express-caller": {
						"maxAgents": 7,
						"caller":    map[string]any{"agentName": "express"},
						"agent":     map[string]any{"env": map[string]any{"TWILIO_TRUNK_ID": "ST_x"}},
					},
				}},
				// Another env's override must NOT leak into a staging-based preview.
				"prod": {ComponentValues: map[string]map[string]any{
					"express-caller": {"maxAgents": 99},
				}},
				// The preview band still sits above the base env.
				domain.PreviewOverrideKey: {ComponentValues: map[string]map[string]any{
					"express-caller": {"releaseChannel": "preview"},
				}},
			},
		},
	}
	spec := gitops.PreviewPublishSpec{
		PreviewName: "pr-830", BaseEnv: "staging",
		ClusterServer: "https://kubernetes.default.svc",
		Namespace:     "voiceai-lk-sh-pr-830", BaseDomain: "localhost", ImageTag: "pr-830-abc",
		ScopeKeys: gitops.ScopePresence{PreviewApp: true},
		ComponentPlatformValues: map[string]gitops.ComponentPlatformValues{
			"express-caller": {Preview: map[string]any{"numIdleProcesses": 2}},
		},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish composed preview: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "previews", "staging", "voiceai", "pr-830", "voiceai-lk-sh", "components", "express-caller", "values.yaml"))
	if err != nil {
		t.Fatalf("read preview values: %v", err)
	}
	got := string(raw)
	for _, want := range []string{
		"maxAgents: 7",          // base env wins over the component's base Values
		"agentName: express",    // base env override of a nested key
		"serverType: EXPRESS",   // untouched base Values key survives
		"TWILIO_TRUNK_ID: ST_x", // base-env-only subtree is inherited
		"numIdleProcesses: 2",   // template preview defaults still apply
		"releaseChannel: preview",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("preview values missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "maxAgents: 99") {
		t.Errorf("prod's component values leaked into a staging-based preview:\n%s", got)
	}
}

func TestComposedPreview_OnlyEnabledComponents(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:       "https://git/repo.git",
		ArgoCDRepoURL: "https://git/repo.git",
		SyncAutomated: true,
		TemplateLoader: keyedTemplateLoader{
			"web-service": "web",
			"worker":      "worker",
			"valkey":      "valkey",
			"job":         "job",
		},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}

	app := &domain.App{
		Name: "telephony", ProjectName: "voiceai",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "backend", Type: domain.ComponentWeb, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "web-service"}},
				{Name: "worker", Type: domain.ComponentType("worker"), Enabled: true,
					Template: &domain.AppTemplateRef{Name: "worker"}},
				{Name: "cache", Type: domain.ComponentWeb, Enabled: true, Stateful: true,
					Template: &domain.AppTemplateRef{Name: "valkey"}},
				{Name: "migration", Type: domain.ComponentJob, Enabled: true,
					Template: &domain.AppTemplateRef{Name: "job"}},
			},
		},
	}

	spec := gitops.PreviewPublishSpec{
		PreviewName:   "pr-42",
		BaseEnv:       "staging",
		ClusterServer: "https://kubernetes.default.svc",
		Namespace:     "voiceai-telephony-preview-pr-42",
		BaseDomain:    "localhost",
		ImageTag:      "abc1234",
		ScopeKeys:     gitops.ScopePresence{PreviewApp: true},
		// The worker component's template carries a preview-defaults overlay (set by
		// a platform engineer) that must land in the component's rendered preview.
		ComponentPlatformValues: map[string]gitops.ComponentPlatformValues{
			"worker": {Preview: map[string]any{"previewFlag": "on"}},
		},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish composed preview: %v", err)
	}

	compDir := filepath.Join(dir, "previews", "staging", "voiceai", "pr-42", "telephony", "components")
	// Enabled (web/worker) rendered.
	for _, c := range []string{"backend", "worker"} {
		if _, err := os.Stat(filepath.Join(compDir, c, "values.yaml")); err != nil {
			t.Errorf("enabled component %q must render preview values: %v", c, err)
		}
	}
	// The component template's preview-defaults overlay is applied to the worker.
	workerRaw, err := os.ReadFile(filepath.Join(compDir, "worker", "values.yaml"))
	if err != nil {
		t.Fatalf("read worker preview values: %v", err)
	}
	if !strings.Contains(string(workerRaw), "previewFlag:") {
		t.Errorf("worker preview values must include the template preview default (previewFlag):\n%s", workerRaw)
	}
	// Disabled-by-default (stateful cache, one-shot migration) omitted.
	for _, c := range []string{"cache", "migration"} {
		if _, err := os.Stat(filepath.Join(compDir, c, "values.yaml")); !os.IsNotExist(err) {
			t.Errorf("component %q must NOT render in preview (default off): err=%v", c, err)
		}
	}

	for _, service := range []string{"backend", "worker"} {
		manifestPath := filepath.Join(dir, "_composed-apps", "_previews", "staging", "voiceai", "pr-42", "telephony", service+"-application.yaml")
		raw, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatalf("read composed preview Application: %v", err)
		}
		var manifest gitops.Application
		if err := yaml.Unmarshal(raw, &manifest); err != nil {
			t.Fatalf("unmarshal Application: %v", err)
		}
		if len(manifest.Spec.Sources) != 2 || manifest.Metadata.Name != "telephony-pr-42-"+service {
			t.Errorf("unexpected preview %s with %d sources", manifest.Metadata.Name, len(manifest.Spec.Sources))
		}
		if manifest.Spec.Destination.Namespace != "voiceai-telephony-preview-pr-42" {
			t.Errorf("preview destination namespace = %q, want the preview ns", manifest.Spec.Destination.Namespace)
		}
		// No Kargo authorized-stage annotation (previews are pinned, not promoted).
		if _, ok := manifest.Metadata.Annotations["kargo.akuity.io/authorized-stage"]; ok {
			t.Error("preview Application must NOT carry a Kargo authorized-stage annotation")
		}

	}
	// The static previews-composed root app is written for discovery.
	if _, err := os.Stat(filepath.Join(dir, "_infra", "previews-composed-appset.yaml")); err != nil {
		t.Errorf("previews-composed root app missing: %v", err)
	}
	// App-wide preview platform ConfigMap is written (shared by components).
	if _, err := os.Stat(filepath.Join(dir, "_app-resources", "previews", "staging", "voiceai", "pr-42", "telephony", "env-configmap.yaml")); err != nil {
		t.Errorf("app-wide preview env-configmap missing: %v", err)
	}
}

// TestComposedPreview_TemplatePreviewValuesSitBelowEnv pins the preview
// layering: template preview values (spec ⊕ org override) are the floor for
// preview-specific shape; the component's values and its base-env override win
// over them, and only the app's preview band wins over those.
func TestComposedPreview_TemplatePreviewValuesSitBelowEnv(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL: "https://git/repo.git", ArgoCDRepoURL: "https://git/repo.git", SyncAutomated: true,
		TemplateLoader: keyedTemplateLoader{"web-service": "web", "worker": "worker"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	app := &domain.App{
		Name: "voiceai-lk-sh", ProjectName: "voiceai",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web-service"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true, Template: &domain.AppTemplateRef{Name: "web-service"}},
				{Name: "express-caller", Type: domain.ComponentType("worker"), Enabled: true,
					Template: &domain.AppTemplateRef{Name: "worker"},
					Values:   map[string]any{"caller": map[string]any{"agentName": "express"}, "maxAgents": 20}},
			},
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{
				"staging": {ComponentValues: map[string]map[string]any{
					"express-caller": {"maxAgents": 7, "agent": map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "300m"}}}},
				}},
				domain.PreviewOverrideKey: {ComponentValues: map[string]map[string]any{
					"express-caller": {"releaseChannel": "preview", "maxAgents": 3},
				}},
			},
		},
	}
	spec := gitops.PreviewPublishSpec{
		PreviewName: "pr-830", BaseEnv: "staging", ClusterServer: "https://kubernetes.default.svc",
		Namespace: "voiceai-lk-sh-pr-830", BaseDomain: "localhost", ImageTag: "pr-830-abc",
		ScopeKeys: gitops.ScopePresence{PreviewApp: true},
		ComponentPlatformValues: map[string]gitops.ComponentPlatformValues{
			// A form-generated template preview default with an empty agentName and a
			// generic cpu request: must NOT clobber the env's values.
			"express-caller": {Preview: map[string]any{
				"caller":           map[string]any{"agentName": ""},
				"agent":            map[string]any{"resources": map[string]any{"requests": map[string]any{"cpu": "1700m"}}},
				"numIdleProcesses": 2,
				"maxAgents":        99,
			}},
		},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish composed preview: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "previews", "staging", "voiceai", "pr-830", "voiceai-lk-sh", "components", "express-caller", "values.yaml"))
	if err != nil {
		t.Fatalf("read preview values: %v", err)
	}
	got := string(raw)
	for _, want := range []string{
		"agentName: express",  // component values beat the template preview default
		"cpu: 300m",           // base-env override beats the template preview default
		"numIdleProcesses: 2", // template preview default still applies where nothing above sets it
		"maxAgents: 3",        // the app's preview band beats everything
		"releaseChannel: preview",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("preview values missing %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{`agentName: ""`, "cpu: 1700m", "maxAgents: 99", "maxAgents: 7", "maxAgents: 20"} {
		if strings.Contains(got, bad) {
			t.Errorf("preview values must not contain %q:\n%s", bad, got)
		}
	}
}

// Single-source counterpart: TemplatePreviewValues sit below the app / base-env
// raw values and above nothing but the platform/stack overlays.
func TestSingleSourcePreview_TemplatePreviewValuesSitBelowEnv(t *testing.T) {
	dir := t.TempDir()
	p := newTestPublisher(t)
	app := &domain.App{
		Name: "hello", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template:  domain.AppTemplateRef{Name: "web-service"},
			RawValues: map[string]any{"replicaCount": 4, "image": map[string]any{"pullPolicy": "Always"}},
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{
				"staging":                 {RawValues: map[string]any{"replicaCount": 2}},
				domain.PreviewOverrideKey: {RawValues: map[string]any{"ingress": map[string]any{"enabled": false}}},
			},
		},
	}
	spec := gitops.PreviewPublishSpec{
		PreviewName: "pr-1", BaseEnv: "staging", ClusterServer: "https://kubernetes.default.svc",
		Namespace: "demo-hello-preview-pr-1", BaseDomain: "localhost",
		ScopeKeys: gitops.ScopePresence{PreviewApp: true},
		TemplatePreviewValues: map[string]any{
			"replicaCount": 1,
			"image":        map[string]any{"pullPolicy": "IfNotPresent"},
			"resources":    map[string]any{"limits": map[string]any{"memory": "256Mi"}},
			"ingress":      map[string]any{"enabled": true},
		},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish preview: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "previews", "staging", "demo", "pr-1", "hello", "values.yaml"))
	if err != nil {
		t.Fatalf("read preview values: %v", err)
	}
	got := string(raw)
	for _, want := range []string{"replicaCount: 2", "pullPolicy: Always", "memory: 256Mi", "enabled: false"} {
		if !strings.Contains(got, want) {
			t.Errorf("preview values missing %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"replicaCount: 1", "replicaCount: 4", "pullPolicy: IfNotPresent", "enabled: true"} {
		if strings.Contains(got, bad) {
			t.Errorf("preview values must not contain %q:\n%s", bad, got)
		}
	}
}

// TestComposedPreview_BoundImageTagBeatsLiteralTag is the composed counterpart of
// TestPublishPreview_BoundImageTagBeatsLiteralTag: every CD-bound component
// deploys the PR build even though its values carry a literal tag, an unbound
// component is left alone, and an empty ImageTag inherits.
func TestComposedPreview_BoundImageTagBeatsLiteralTag(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL: "https://git/repo.git", ArgoCDRepoURL: "https://git/repo.git", SyncAutomated: true,
		TemplateLoader: keyedTemplateLoader{"web": "web", "postgres": "postgres"},
	})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	const prTag = "pr-1-001f056"
	webValues := func(repo string) map[string]any {
		return map[string]any{"image": map[string]any{"repository": repo, "tag": "main-b8eff88"}}
	}
	app := &domain.App{
		Name: "shipnotes", ProjectName: "demo",
		Spec: domain.AppSpec{
			Template: domain.AppTemplateRef{Name: "web"},
			Components: []domain.ComponentSpec{
				{Name: "api", Type: domain.ComponentWeb, Enabled: true, Template: &domain.AppTemplateRef{Name: "web"},
					Values: webValues("kind-registry:5000/demo/shipnotes-api"),
					Images: []domain.ComponentImage{{Name: "api", TagKey: "image.tag"}}},
				{Name: "frontend", Type: domain.ComponentWeb, Enabled: true, Template: &domain.AppTemplateRef{Name: "web"},
					Values: webValues("kind-registry:5000/demo/shipnotes-frontend"),
					Images: []domain.ComponentImage{{Name: "frontend", TagKey: "image.tag"}}},
				// Unbound: a stock image the platform must not re-tag.
				{Name: "db", Type: domain.ComponentType("worker"), Enabled: true, Template: &domain.AppTemplateRef{Name: "postgres"},
					Values: map[string]any{"image": map[string]any{"repository": "postgres", "tag": "16-alpine"}}},
			},
		},
	}
	spec := gitops.PreviewPublishSpec{
		PreviewName: "pr-1", BaseEnv: "staging", ClusterServer: "https://kubernetes.default.svc",
		Namespace: "demo-shipnotes-preview-pr-1", BaseDomain: "localhost", ImageTag: prTag,
		// The template's preview default carries the token, exactly as the dev
		// seeder sets it — and it sits BELOW the component's literal tag.
		ComponentPlatformValues: map[string]gitops.ComponentPlatformValues{
			"api":      {Preview: map[string]any{"image": map[string]any{"tag": "((platform.imageTag))"}}},
			"frontend": {Preview: map[string]any{"image": map[string]any{"tag": "((platform.imageTag))"}}},
		},
	}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish composed preview: %v", err)
	}
	read := func(preview, component string) string {
		raw, err := os.ReadFile(filepath.Join(dir, "previews", "staging", "demo", preview, "shipnotes", "components", component, "values.yaml"))
		if err != nil {
			t.Fatalf("read %s/%s values: %v", preview, component, err)
		}
		return string(raw)
	}
	for _, c := range []string{"api", "frontend"} {
		got := read("pr-1", c)
		if !strings.Contains(got, "tag: "+prTag) || strings.Contains(got, "main-b8eff88") {
			t.Errorf("%s: bound image must deploy the PR build %q, got:\n%s", c, prTag, got)
		}
	}
	if got := read("pr-1", "db"); !strings.Contains(got, "tag: 16-alpine") {
		t.Errorf("db: unbound image must keep its own tag, got:\n%s", got)
	}

	spec.PreviewName, spec.Namespace, spec.ImageTag = "pr-2", "demo-shipnotes-preview-pr-2", ""
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatalf("publish composed preview (inherit): %v", err)
	}
	if got := read("pr-2", "api"); !strings.Contains(got, "tag: main-b8eff88") {
		t.Errorf("api without imageTag must inherit the base env's tag, got:\n%s", got)
	}
}

func TestWorkspaceApplicationsPerService(t *testing.T) {
	dir := t.TempDir()
	app := composedApp()
	app.Spec.ServiceApplications = true
	p, err := gitops.NewPublisher(gitops.PublisherConfig{
		RepoURL:        "https://git/repo.git",
		TemplateLoader: keyedTemplateLoader{"web-service": "web", "worker": "worker"},
	})
	if err != nil {
		t.Fatal(err)
	}
	envs := []gitops.AppPublishEnv{{EnvName: "staging", EnvType: domain.AppEnvStaging, Bound: true, Clusters: []gitops.ClusterTarget{{Name: "eks", Server: "https://eks"}}}}
	if err := p.WriteComposedAppTreeForTest(t.Context(), dir, app, envs); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "_composed-apps", "staging", "demo", "bigly", "_targets", "eks")
	for _, name := range []string{"api", "worker"} {
		raw, err := os.ReadFile(filepath.Join(root, name+"-application.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		var manifest gitops.Application
		if err := yaml.Unmarshal(raw, &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.Metadata.Name != "demo-bigly-"+name+"-eks" || len(manifest.Spec.Sources) != 2 || manifest.Spec.Destination.Server != "https://eks" {
			t.Fatalf("unexpected service Application %s", manifest.Metadata.Name)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "application.yaml")); !os.IsNotExist(err) {
		t.Fatal("unexpected combined application")
	}
}

func TestPreviewNativeServiceRouting(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{RepoURL: "https://git/repo.git", ArgoCDRepoURL: "https://git/repo.git", TemplateLoader: keyedTemplateLoader{"web-service": "web"}, SyncAutomated: true})
	if err != nil {
		t.Fatal(err)
	}
	layouts := filepath.Join(dir, ".suparship", "layouts")
	if err := os.MkdirAll(layouts, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layouts, "crm-v2.json"), []byte(`{"workspace":true,"isolated":true,"target":"crm-v2","sourceScope":"crm-v2","project":"crm-v2"}`), 0644); err != nil {
		t.Fatal(err)
	}
	app := &domain.App{Name: "crm-v2", ProjectName: "crm-v2", Spec: domain.AppSpec{Composed: true, PreviewsEnabled: true, Components: []domain.ComponentSpec{{Name: "web", Type: domain.ComponentWeb, Enabled: true, Template: &domain.AppTemplateRef{Name: "web-service"}, Values: map[string]any{"albIngress": map[string]any{"enabled": true, "hosts": []any{"staging.example.com", "*.staging.example.com"}}}}}}}
	spec := gitops.PreviewPublishSpec{PreviewName: "pr-6269", BaseEnv: "staging", BaseDomain: "aws.example.com", Namespace: "crm-v2-previews", ClusterServer: "https://eks"}
	if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
		t.Fatal(err)
	}
	const root = "staging/crm-v2/pr-6269/crm-v2/"
	const values = "previews/" + root + "services/web/values.yaml"
	data, err := os.ReadFile(filepath.Join(dir, values))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "pr-6269.crm-v2-web.preview.aws.example.com") || strings.Contains(string(data), "staging.example.com") {
		t.Fatal(string(data))
	}
	manifest, err := os.ReadFile(filepath.Join(dir, "_composed-apps/_previews", root, "web-application.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), "$appvalues/"+values) {
		t.Fatal(string(manifest))
	}
}

func TestPreviewServiceOverrides(t *testing.T) {
	p, err := gitops.NewPublisher(gitops.PublisherConfig{RepoURL: "https://git/repo.git", ArgoCDRepoURL: "https://git/repo.git", TemplateLoader: keyedTemplateLoader{"web-service": "web"}})
	if err != nil {
		t.Fatal(err)
	}
	web := domain.ComponentSpec{Name: "web", Type: domain.ComponentWeb, Enabled: true, Template: &domain.AppTemplateRef{Name: "web-service"}, Values: map[string]any{"albIngress": map[string]any{"enabled": true}}, PreviewOverrides: map[string]domain.PreviewOverride{"staging": {Values: map[string]any{"albIngress": map[string]any{"enabled": false}, "routes": []any{map[string]any{"name": "internal", "host": "((platform.routingHost))"}}, "replicaCount": 1}, Vars: map[string]string{"LOG_LEVEL": "debug", "KEEP": "retained"}}}}
	app := &domain.App{Name: "crm", ProjectName: "crm", Spec: domain.AppSpec{Composed: true, PreviewsEnabled: true, Components: []domain.ComponentSpec{web}}}
	for _, base := range []string{"staging", "prod"} {
		dir := t.TempDir()
		app.RenderingPreview = nil
		if base == "staging" {
			app.RenderingPreview = &domain.PreviewLease{Overrides: map[string]domain.PreviewOverride{"web": {Values: map[string]any{"replicaCount": 2}, Vars: map[string]string{"LOG_LEVEL": "trace"}}}}
		}
		spec := gitops.PreviewPublishSpec{PreviewName: "pr-1", BaseEnv: base, BaseDomain: "aws.example.com", Namespace: "crm-previews", ClusterServer: "https://eks"}
		if err := p.PublishPreviewForTest(dir, app, spec); err != nil {
			t.Fatal(err)
		}
		manifestDir := filepath.Join(dir, "_composed-apps", "_previews", base, "crm/pr-1/crm")
		data, err := os.ReadFile(filepath.Join(manifestDir, "web-application.yaml"))
		if err != nil || !strings.Contains(string(data), "name: crm-pr-1-web") {
			t.Fatalf("single preview service manifest: %v %s", err, data)
		}
		if _, err := os.Stat(filepath.Join(manifestDir, "application.yaml")); !os.IsNotExist(err) {
			t.Fatal("unexpected combined application", err)
		}
		root := filepath.Join("previews", base, "crm/pr-1/crm")
		values, err := os.ReadFile(filepath.Join(dir, root, "components/web/values.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		config, err := os.ReadFile(filepath.Join(dir, "_app-resources", root, "component-web-configmap.yaml"))
		if base == "prod" {
			if !os.IsNotExist(err) || strings.Contains(string(values), "routes:") || !strings.Contains(string(values), "enabled: true") {
				t.Fatalf("leaked %s %s", values, config)
			}
			continue
		}
		if err != nil || !strings.Contains(string(config), "trace") || !strings.Contains(string(config), "retained") {
			t.Fatalf("%v %s", err, config)
		}
		for _, want := range []string{"enabled: false", "pr-1.crm-web.preview.aws.example.com", "replicaCount: 2"} {
			if !strings.Contains(string(values), want) {
				t.Fatalf("missing %s in %s", want, values)
			}
		}
	}
}
