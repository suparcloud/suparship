package changerequest

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"sigs.k8s.io/yaml"
)

type ComponentDraft struct {
	Component string `json:"component"`
	Before    Patch  `json:"valuesBefore"`
	Values    Patch  `json:"values"`
}

func componentScope(scope Scope, name string) (Scope, error) {
	folder := "/components/"
	if strings.HasSuffix(scope.ValuesPath, "/services/"+scope.Component+"/values.yaml") {
		folder = "/services/"
	}
	prefix, ok := strings.CutSuffix(scope.ValuesPath, folder+scope.Component+"/values.yaml")
	if !ok || scope.Component == "" || !nameRE.MatchString(name) {
		return Scope{}, fmt.Errorf("invalid component path")
	}
	scope.Component = name
	scope.ValuesPath = prefix + folder + name + "/values.yaml"
	return scope, nil
}

func (s *Service) componentPlan(app *domain.App, scope Scope, drafts []ComponentDraft) (*domain.App, []Scope, error) {
	if scope.Component == "" || len(drafts) == 0 || s.RenderValues == nil {
		return nil, nil, fmt.Errorf("component preview requires a configured component and renderer")
	}

	proposed := Clone(app)
	proposed.TargetProject = app.TargetProject
	scopes := make([]Scope, len(drafts))
	seen := map[string]bool{}
	for i, d := range drafts {
		if !nameRE.MatchString(d.Component) || seen[d.Component] || ValidatePatch(d.Before) != nil || ValidatePatch(d.Values) != nil {
			return nil, nil, fmt.Errorf("invalid or duplicate component draft")
		}
		seen[d.Component] = true
		enabled := false
		for _, c := range app.Spec.Components {
			if c.Name == d.Component && c.Enabled {
				enabled = true
				break
			}
		}
		if !enabled {
			return nil, nil, fmt.Errorf("component %s is not enabled", d.Component)
		}
		target, err := componentScope(scope, d.Component)
		if err != nil {
			return nil, nil, err
		}
		if Digest(ValuesObject(Values(app, target))) != Digest(d.Before) {
			return nil, nil, fmt.Errorf("saved values changed for %s. Reload your draft", d.Component)
		}
		SetValues(proposed, target, d.Values)
		scopes[i] = target
	}

	return proposed, scopes, nil
}

func (s *Service) CreateComponents(ctx context.Context, scope Scope, user, title string, drafts []ComponentDraft) (*Request, error) {
	title = strings.TrimSpace(title)
	if len(drafts) < 2 || title == "" || len(title) > 200 {
		return nil, fmt.Errorf("provide a title and at least two component edits")
	}
	id, err := s.requestAuthor(ctx, scope, user)
	if err != nil {
		return nil, err
	}
	app, err := s.Apps.GetApp(ctx, scope.Project, scope.App)
	if err != nil {
		return nil, err
	}
	if _, _, err = s.componentPlan(app, scope, drafts); err != nil {
		return nil, err
	}
	r := &Request{ID: newID(), Scope: scope, Author: id, Title: title, State: "preparing", CreatedAt: time.Now().UTC(), AppDigest: Digest(app.Spec), ValuesMode: true, Patch: Patch{}, Before: Patch{}, ComponentChanges: map[string][]ValueChange{}}
	for _, d := range drafts {
		if Digest(d.Before) == Digest(d.Values) {
			return nil, fmt.Errorf("values are unchanged for %s", d.Component)
		}
		r.ComponentChanges[d.Component] = nil
		r.Patch[d.Component] = map[string]any(d.Values)
		r.Before[d.Component] = map[string]any(d.Before)
	}
	if ValidatePatch(r.Patch) != nil || ValidatePatch(r.Before) != nil {
		return nil, fmt.Errorf("combined values exceed review size limit")
	}
	r.Branch = "suparship/change-" + r.ID
	return r, s.Store.Save(ctx, r)
}

func (s *Service) componentFiles(ctx context.Context, r *Request, app *domain.App, base string, drafts []ComponentDraft) (map[string][]byte, error) {
	scope := r.Scope
	proposed, scopes, err := s.componentPlan(app, scope, drafts)
	if err != nil {
		return nil, err
	}
	application, err := s.Argo.application(ctx, scope)
	if err != nil {
		return nil, err
	}
	for _, target := range scopes {
		if _, err = s.Argo.positionsForApplication(ctx, target, application); err != nil {
			return nil, fmt.Errorf("%s: %w", target.Component, err)
		}
	}

	digests := map[string]string{}
	files := map[string][]byte{}
	for _, target := range scopes {
		raw, err := s.GitHub.File(ctx, target.ValuesPath, base)
		if err != nil {
			return nil, err
		}
		var values map[string]any
		if yaml.Unmarshal(raw, &values) != nil || values == nil {
			return nil, fmt.Errorf("invalid GitOps values for %s", target.Component)
		}
		before, err := s.RenderValues(ctx, app, target, raw)
		if err != nil {
			return nil, err
		}
		after, err := s.RenderValues(ctx, proposed, target, raw)
		if err != nil {
			return nil, err
		}
		changes := ValueChanges(before, after)
		r.ComponentChanges[target.Component] = changes
		ApplyValueChanges(values, changes)
		digests[target.Component] = Digest(values)
		files[target.ValuesPath], err = yaml.Marshal(values)
		if err != nil {
			return nil, err
		}
	}

	r.GitDigest = Digest(digests)
	return files, nil
}

// PreviewComponents renders all drafts against one snapshot. Only sibling
// files actually consumed by this Application may enter the temporary commit.
func (s *Service) PreviewComponents(ctx context.Context, scope Scope, drafts []ComponentDraft) (*Request, error) {
	app, err := s.Apps.GetApp(ctx, scope.Project, scope.App)
	if err != nil {
		return nil, err
	}
	base, err := s.GitHub.Base(ctx)
	if err != nil {
		return nil, err
	}
	r := &Request{ID: newID(), Base: base, AppDigest: Digest(app.Spec), Scope: scope, ComponentChanges: map[string][]ValueChange{}, PreviewOnly: true, ValuesMode: true, Title: "Preview " + scope.App + " component changes", State: "preview"}
	r.Branch = "suparship/change-" + r.ID

	files, err := s.componentFiles(ctx, r, app, base, drafts)
	if err != nil {
		return nil, err
	}
	r.Scope, err = componentScope(scope, drafts[0].Component)
	if err != nil {
		return nil, err
	}
	if err = s.GitHub.Publish(ctx, r, files); err != nil {
		return nil, err
	}
	r.DesiredDiff, r.Diff, err = s.Argo.Diff(ctx, r)
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer cancel()
	if cleanupErr := s.removeProposal(cleanup, r); cleanupErr != nil {
		return nil, fmt.Errorf("could not remove temporary branch %s: %w", r.Branch, cleanupErr)
	}
	if err != nil {
		return nil, err
	}
	if err = s.checkSnapshot(ctx, r); err != nil {
		return nil, err
	}
	r.CheckedAt = time.Now().UTC()
	return r, nil
}
