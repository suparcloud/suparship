package changerequest

import (
	"context"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
)

func TestPreviewAndApply(t *testing.T) {
	for _, scenario := range []string{"apply", "stale", "drift", "strict", "cancel", "wrong user", "expired", "wrong comparison"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			s, f := fixture(t)
			s.Config.RequireApproval = scenario == "strict"
			scope := s.Config.Scopes[0]
			s.RenderValues = func(_ context.Context, a *domain.App, _ Scope, _ []byte) (map[string]any, error) {
				return ValuesObject(Values(a, scope)), nil
			}
			r, err := s.Preview(ctx, scope, "unlinked", "Preview", Patch{"replicaCount": float64(3)}, map[string]any{"replicaCount": float64(1)})
			if err != nil {
				t.Fatal(err)
			}
			if f.pr || r.PR != 0 || r.State != "preview" || r.Diff == "" || r.DesiredDiff == "" || f.base != "base" {
				t.Fatal("preview changed GitOps or did not render")
			}
			user := "unlinked"
			compared := r.CheckedAt.Format(time.RFC3339Nano)
			switch scenario {
			case "cancel":
				if err = s.Close(ctx, r); err != nil {
					t.Fatal(err)
				}
			case "stale":
				f.base = "new"
			case "drift":
				r.Diff = "old comparison"
			case "wrong user":
				user = "someone"
			case "wrong comparison":
				compared = ""
			case "expired":
				r.CreatedAt = time.Now().Add(-2 * time.Hour)
			}
			old := f.base
			err = s.ApplyReviewed(ctx, r, r.Head, user, compared)
			a, _ := s.Apps.GetApp(ctx, scope.Project, scope.App)
			if scenario == "apply" {
				if err != nil {
					t.Fatal(err)
				}
				if f.base != r.Head || r.State != "merged" || !a.ReviewReceipts[r.ID] || Values(a, scope)["replicaCount"] != float64(3) || r.AppliedBy != user || r.AppliedAt == nil {
					t.Fatal("reviewed commit was not reconciled")
				}
			} else if err == nil || f.base != old || Values(a, scope)["replicaCount"] != float64(1) {
				t.Fatal("invalid proposal published")
			}
		})
	}
}

func TestApplyReviewedPRWithoutApproval(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	s.Config.RequireApproval = false
	r := createRequest(t, s, f)
	if err := s.Refresh(ctx, r); err != nil {
		t.Fatal(err)
	}
	if !f.pr || !r.Ready {
		t.Fatal("missing optional PR")
	}
	r.DiffCommentID = 7
	if err := s.ApplyReviewed(ctx, r, r.Head, "alice", r.CheckedAt.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if !f.closed || f.base != r.Head || f.merged || r.AppliedBy != "alice" || f.comment == "" {
		t.Fatal("PR was not finalized after publishing reviewed commit")
	}
}
