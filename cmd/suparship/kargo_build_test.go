package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
)

func TestKargoSharedServiceBuild(t *testing.T) {
	a := &gitOpsPublisherAdapter{}
	app := &domain.App{Name: "crm", ProjectName: "demo"}
	values := map[string]map[string]any{}
	for _, name := range []string{"web", "worker", "storage"} {
		a.builtin = append(a.builtin, overlayTemplate(name, "1.0.0"))
		app.Spec.Components = append(app.Spec.Components, domain.ComponentSpec{Name: name, Enabled: true, Template: &domain.AppTemplateRef{Name: name}, Stateful: name == "storage"})
		values[name] = map[string]any{"image": map[string]any{"repository": "registry.example/crm", "tag": strings.Repeat("a", 40)}}
	}
	app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{"staging": {ComponentValues: values}}
	var pub gitops.AppPublishEnv
	a.setComponentPlatformOverlays(t.Context(), &pub, app, "staging")
	opts := gitops.KargoBuildOptions{Composed: true, GitOpsRepoURL: "https://git.example/apps.git"}
	for _, c := range app.Spec.Components {
		opts.Images = append(opts.Images, pub.ComponentTemplateImages[c.Name]...)
	}
	if len(opts.Images) != 2 || len(gitops.BuildKargoWarehouse(app, opts).Spec.Subscriptions) != 1 {
		t.Fatalf("images: %+v", opts.Images)
	}
	stage := gitops.BuildKargoStage(app, domain.AppEnvironment{EnvName: "staging"}, nil, opts)
	raw, err := json.Marshal(stage)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "worker"} {
		if !strings.Contains(string(raw), "components/"+name+"/values.yaml") {
			t.Fatalf("missing %s update: %s", name, raw)
		}
	}
	app.Spec.CD.ImagesConfigured = true
	a.setComponentPlatformOverlays(t.Context(), &pub, app, "staging")
	if len(pub.ComponentTemplateImages) != 0 {
		t.Fatal("explicit opt-out ignored")
	}
}
