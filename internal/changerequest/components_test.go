package changerequest

import (
	"context"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
)

func TestComponentPreview(t *testing.T) {
	for _, scenario := range []string{"request", "combined", "failed diff", "duplicate", "stale", "unknown", "unreferenced", "path"} {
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
			if scenario == "request" {
				s.Config.Scopes[0] = scope
				s.Config.RequireApproval = false
				r, err := s.CreateComponents(ctx, scope, "requester", "Both components", drafts)
				if err != nil {
					t.Fatal(err)
				}
				f.files["requestID"] = []byte(r.ID)
				r, err = s.Store.Get(ctx, r.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err = s.Refresh(ctx, r); err != nil {
					t.Fatal(err)
				}
				if !r.Ready || !f.pr || f.base != "base" || len(r.ComponentChanges) != 2 || f.files[scope.Marker()] == nil || f.files[scope.ValuesPath] == nil || f.files["envs/prod/demo/api/components/worker/values.yaml"] == nil {
					t.Fatal("expected one ready PR covering both components")
				}
				if s.Review(ctx, r, "requester", r.Head, "approved") == nil {
					t.Fatal("self review allowed")
				}
				s.Authz = &testAuthz{deny: "viewer"}
				if s.Review(ctx, r, "viewer", r.Head, "approved") == nil {
					t.Fatal("unauthorized review allowed")
				}
				if err = s.Review(ctx, r, "peer", r.Head, "approved"); err != nil {
					t.Fatal(err)
				}
				if err = s.Refresh(ctx, r); err != nil {
					t.Fatal(err)
				}
				if len(r.Reviews) != 1 || r.Reviews[0].User != "peer" {
					t.Fatal("missing Suparship reviewer")
				}
				if err = s.ApplyReviewed(ctx, r, r.Head, "requester", r.CheckedAt.Format(time.RFC3339Nano)); err != nil {
					t.Fatal(err)
				}
				saved, err := s.Apps.GetApp(ctx, scope.Project, scope.App)
				if err != nil || !saved.ReviewReceipts[r.ID] {
					t.Fatal("missing receipt", err)
				}
				for _, d := range drafts {
					target, _ := componentScope(scope, d.Component)
					if Digest(Values(saved, target)) != Digest(d.Values) {
						t.Fatal("missing component", d.Component)
					}
				}
				return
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
