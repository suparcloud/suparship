package changerequest

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Preview renders the same scoped Git tree as a PR. A short-lived ref makes
// the immutable commit fetchable by Argo without moving the deployment branch.
func (s *Service) Preview(ctx context.Context, scope Scope, user, title string, values Patch, before map[string]any) (*Request, error) {
	r, err := s.create(ctx, scope, user, title, values, &before, true, true)
	if err != nil {
		return nil, err
	}
	if err = s.prepare(ctx, r); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
			defer cancel()
			_ = s.removeProposal(cleanup, r)
		}
	}()
	r.DesiredDiff, r.Diff, err = s.Argo.Diff(ctx, r)
	if err != nil {
		return nil, err
	}
	if err = s.checkSnapshot(ctx, r); err != nil {
		return nil, err
	}
	r.CheckedAt = time.Now().UTC()
	r.Ready = !s.Config.RequireApproval
	if err = s.Store.Save(ctx, r); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *Service) checkSnapshot(ctx context.Context, r *Request) error {
	if s.CheckCurrent != nil {
		if err := s.CheckCurrent(ctx); err != nil {
			return err
		}
	}
	app, err := s.Apps.GetApp(ctx, r.Scope.Project, r.Scope.App)
	if err != nil {
		return err
	}
	base, err := s.GitHub.Base(ctx)
	if err != nil {
		return err
	}
	if base != r.Base || Digest(app.Spec) != r.AppDigest {
		return fmt.Errorf("GitOps or saved values changed. Generate a new comparison before applying")
	}
	return nil
}

func (s *Service) removeProposal(ctx context.Context, r *Request) error {
	if r.Branch != "suparship/change-"+r.ID || r.Branch == s.Config.Branch || r.Head == "" {
		return fmt.Errorf("invalid proposal branch")
	}
	g := s.GitHub
	var ref struct{ Object struct{ SHA string } }
	err := g.Do(ctx, "GET", g.repo()+"/git/ref/heads/"+r.Branch, nil, &ref)
	var status *githubHTTPError
	if errors.As(err, &status) && status.Status == 404 {
		return nil
	}
	if err != nil {
		return err
	}
	if ref.Object.SHA != r.Head {
		return fmt.Errorf("proposal branch changed outside Suparship")
	}
	return g.Do(ctx, "DELETE", g.repo()+"/git/refs/heads/"+r.Branch, nil, nil)
}

// ApplyReviewed advances only to the exact generated child of the reviewed
// base. GitHub rejects non-fast-forwards and enforces its own repository rules.
func (s *Service) ApplyReviewed(ctx context.Context, r *Request, head, user, comparison string) error {
	scope, ok := s.Config.Scope(r.Scope.Project, r.Scope.App, r.Scope.Environment)
	if !ok || scope != r.Scope || !r.Ready || head == "" || head != r.Head || (r.State != "preview" && r.State != "open") || user == "" || comparison != r.CheckedAt.Format(time.RFC3339Nano) {
		return fmt.Errorf("comparison changed or is not ready. Review the latest changes")
	}
	if r.PreviewOnly && (r.Author.User != user || s.Config.RequireApproval || time.Since(r.CreatedAt) > time.Hour) {
		return fmt.Errorf("preview expired or requires peer review")
	}
	if err := s.checkSnapshot(ctx, r); err != nil {
		return err
	}
	desired, live := r.DesiredDiff, r.Diff
	if r.PreviewOnly {
		d, l, err := s.Argo.Diff(ctx, r)
		if err != nil {
			return err
		}
		r.DesiredDiff, r.Diff = d, l
	} else if err := s.Refresh(ctx, r); err != nil {
		return err
	}
	if !r.Ready || r.Head != head || desired != r.DesiredDiff || live != r.Diff || desired == "" || live == "" {
		return fmt.Errorf("deployment comparison changed. Review the new diff before applying")
	}
	if s.Config.RequireApproval {
		if err := s.GitHub.Merge(ctx, r); err != nil {
			return err
		}
		return s.Refresh(ctx, r)
	}
	if err := s.checkSnapshot(ctx, r); err != nil {
		return err
	}
	r.AppliedBy = user
	r.State = "applying"
	r.Ready = false
	if err := s.Store.Save(ctx, r); err != nil {
		return err
	}
	g := s.GitHub
	if err := g.Do(ctx, "PATCH", g.repo()+"/git/refs/heads/"+s.Config.Branch, map[string]any{"sha": head, "force": false}, nil); err != nil {
		var status *githubHTTPError
		if errors.As(err, &status) && status.Status >= 400 && status.Status < 500 {
			r.State = "open"
			if r.PreviewOnly {
				r.State = "preview"
			}
			r.AppliedBy = ""
		}
		return fmt.Errorf("GitHub could not confirm the update. Check branch rules and revision before retrying: %w", err)
	}
	return s.finishApply(ctx, r)
}

// Recovery only reads the result. Never replay a write after a timeout.
func (s *Service) finishApply(ctx context.Context, r *Request) error {
	if r.State == "applying" {
		base, err := s.GitHub.Base(ctx)
		if err != nil {
			return err
		}
		if base != r.Head {
			if base == r.Base {
				r.State = "open"
				if r.PreviewOnly {
					r.State = "preview"
				}
				r.AppliedBy = ""
				return fmt.Errorf("update not confirmed. Review again before applying")
			}
			var result struct{ Status string }
			if err = s.GitHub.Do(ctx, "GET", s.GitHub.repo()+"/compare/"+r.Head+"..."+base, nil, &result); err != nil {
				return err
			}
			if result.Status != "ahead" {
				return fmt.Errorf("deployment branch moved. Verify the reviewed commit before retrying")
			}
		}
		now := time.Now().UTC()
		r.AppliedAt = &now
		r.MergedSHA = r.Head
		r.Error = ""
		if err = s.reconcile(ctx, r.Marker()); err != nil {
			return err
		}
		if r.PR != 0 {
			g := s.GitHub
			pr, err := g.Pull(ctx, r.PR)
			if err != nil {
				return err
			}
			if pr.State == "open" && !pr.Merged {
				if pr.Head.SHA != r.Head {
					return fmt.Errorf("applied, but PR head changed")
				}
				if r.DiffCommentID != 0 {
					if err = g.Do(ctx, "PATCH", fmt.Sprintf("%s/issues/comments/%d", g.repo(), r.DiffCommentID), map[string]string{"body": "Applied through Suparship in commit `" + r.Head + "`. The comparison and review history are retained in Suparship."}, nil); err != nil {
						return err
					}
				}

				if err = g.Close(ctx, r); err != nil {
					return err
				}
			}
		}
		if err = s.removeProposal(ctx, r); err != nil {
			return err
		}
		r.State = "merged"
	}
	r.Deployment = s.Argo.Deployment(ctx, r)
	return s.Store.Save(ctx, r)
}
