package gitops

import (
	"context"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"sigs.k8s.io/yaml"
)

func TestReviewRenderUsesPublicationLayeringAndInterpolation(t *testing.T) {
	p, err := NewPublisher(PublisherConfig{RepoURL: "https://invalid.example/no-git-access", ReviewGuard: func(context.Context, string, bool) error { t.Fatal("preview invoked publication guard"); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	app := &domain.App{Name: "api", ProjectName: "demo", Spec: domain.AppSpec{Components: []domain.ComponentSpec{
		{Name: "web", Enabled: true, Template: &domain.AppTemplateRef{Name: "web", Version: "1"}, Values: map[string]any{"inherit": "component-default"}},
		{Name: "worker", Enabled: true, Template: &domain.AppTemplateRef{Name: "worker", Version: "1"}},
	}, EnvironmentDefaults: map[string]domain.EnvironmentOverride{"prod": {ComponentValues: map[string]map[string]any{"web": {"inherit": "override", "args": []any{"one"}, "endpoint": "((vars.ENDPOINT))"}}}}}}
	env := AppPublishEnv{EnvName: "prod", EnvType: domain.AppEnvProd, Bound: true, Namespace: "demo-api-prod", BaseDomain: "example.com", EnvVars: map[string]string{"ENDPOINT": "https://resolved.example"}, ComponentPlatformValues: map[string]ComponentPlatformValues{"web": {Default: map[string]any{"platformInherited": "platform-default"}}}}
	path := "envs/prod/demo/api/components/web/values.yaml"
	render := func() map[string]any {
		t.Helper()
		raw, err := p.RenderReviewValues(context.Background(), app, env, path, []byte("unrelated: existing\n"))
		if err != nil {
			t.Fatal(err)
		}
		var values map[string]any
		if err = yaml.Unmarshal(raw, &values); err != nil {
			t.Fatal(err)
		}
		return values
	}
	first := render()
	if first["inherit"] != "override" || first["endpoint"] != "https://resolved.example" || first["platformInherited"] != "platform-default" {
		t.Fatalf("incorrect rendered overrides: %#v", first)
	}
	delete(app.Spec.EnvironmentDefaults["prod"].ComponentValues["web"], "inherit")
	second := render()
	if second["inherit"] != "component-default" {
		t.Fatalf("deleted override did not restore inheritance: %#v", second)
	}
	app.TargetProject = "renamed"
	path = "envs/prod/renamed/services/web/values.yaml"
	if got := render(); got["inherit"] != "component-default" {
		t.Fatalf("wrong migrated service values: %#v", got)
	}
}
