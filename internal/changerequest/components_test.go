package changerequest

import (
	"context"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
)

func TestComponentPreview(t *testing.T) {
	for _, scenario := range []string{"combined", "failed diff", "duplicate", "stale", "unknown", "unreferenced", "path"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			s, f := fixture(t)
			scope := s.Config.Scopes[0]
			scope.Component = "web"
			scope.ValuesPath = "envs/prod/demo/api/components/web/values.yaml"
			a, _ := s.Apps.GetApp(ctx, scope.Project, scope.App)
			a.Spec.Components = []domain.ComponentSpec{{Name: "web", Enabled: true}, {Name: "worker", Enabled: true}, {Name: "other", Enabled: true}}
			if err := s.Apps.SaveApp(ctx, scope.Project, a); err != nil {
				t.Fatal(err)
			}
			run := s.Argo.Run
			s.Argo.Run = func(ctx context.Context, args []string) ([]byte, int, error) {
				if args[1] == "get" {
					return []byte(`{"spec":{"project":"demo","source":{"repoURL":"https://github.com/org/gitops.git","targetRevision":"main","path":"envs/prod/demo/api","helm":{"valueFiles":["components/web/values.yaml","components/worker/values.yaml"]}}}}`), 0, nil
				}
				if scenario == "failed diff" && args[1] == "diff" {
					return nil, 2, nil
				}
				return run(ctx, args)
			}
			s.RenderValues = func(_ context.Context, app *domain.App, target Scope, _ []byte) (map[string]any, error) {
				return ValuesObject(Values(app, target)), nil
			}
			drafts := []ComponentDraft{{"web", Patch{}, Patch{"replicaCount": 3}}, {"worker", Patch{}, Patch{"args": []any{"new"}}}}
			switch scenario {
			case "duplicate":
				drafts[1].Component = "web"
			case "stale":
				drafts[1].Before = Patch{"old": true}
			case "unknown":
				drafts[1].Component = "unknown"
			case "unreferenced":
				drafts[1].Component = "other"
			case "path":
				drafts[1].Component = "../web"
			}
			r, err := s.PreviewComponents(ctx, scope, drafts)
			if f.previewRef != "" {
				t.Fatal("temporary branch was not removed")
			}
			if scenario == "failed diff" {
				if err == nil || len(f.files) != 2 {
					t.Fatal("expected failure after both files rendered")
				}
				return
			}
			if scenario != "combined" {
				if err == nil || len(f.files) != 0 {
					t.Fatal("invalid batch published")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(f.files) != 2 || f.files[scope.ValuesPath] == nil || f.files["envs/prod/demo/api/components/worker/values.yaml"] == nil || f.pr || f.base != "base" || r.Diff == "" || r.DesiredDiff == "" {
				t.Fatal("expected one comparison with both files and no PR")
			}
		})
	}
}
