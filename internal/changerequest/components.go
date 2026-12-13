package changerequest

import (
	"context"
	"fmt"
	"strings"
	"time"

	"sigs.k8s.io/yaml"
)

type ComponentDraft struct {
	Component string `json:"component"`
	Before    Patch  `json:"valuesBefore"`
	Values    Patch  `json:"values"`
}

// PreviewComponents renders all drafts against one snapshot. Only sibling
// files actually consumed by this Application may enter the temporary commit.
func (s *Service) PreviewComponents(ctx context.Context, scope Scope, drafts []ComponentDraft) (*Request, error) {
	if scope.Component == "" || len(drafts) == 0 || s.RenderValues == nil {
		return nil, fmt.Errorf("component preview requires a configured component and renderer")
	}
	prefix, ok := strings.CutSuffix(scope.ValuesPath, "/components/"+scope.Component+"/values.yaml")
	if !ok {
		return nil, fmt.Errorf("invalid component path")
	}
	app, err := s.Apps.GetApp(ctx, scope.Project, scope.App)
	if err != nil {
		return nil, err
	}
	proposed := Clone(app)
	scopes := make([]Scope, len(drafts))
	seen := map[string]bool{}
	for i, d := range drafts {
		if !nameRE.MatchString(d.Component) || seen[d.Component] || ValidatePatch(d.Before) != nil || ValidatePatch(d.Values) != nil {
			return nil, fmt.Errorf("invalid or duplicate component draft")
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
			return nil, fmt.Errorf("component %s is not enabled", d.Component)
		}
		target := scope
		target.Component = d.Component
		target.ValuesPath = prefix + "/components/" + d.Component + "/values.yaml"
		if Digest(ValuesObject(Values(app, target))) != Digest(d.Before) {
			return nil, fmt.Errorf("saved values changed for %s. Reload your draft", d.Component)
		}
		SetValues(proposed, target, d.Values)
		scopes[i] = target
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
	base, err := s.GitHub.Base(ctx)
	if err != nil {
		return nil, err
	}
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
		ApplyValueChanges(values, ValueChanges(before, after))
		files[target.ValuesPath], err = yaml.Marshal(values)
		if err != nil {
			return nil, err
		}
	}
	r := &Request{ID: newID(), Base: base, AppDigest: Digest(app.Spec), Scope: scopes[0], PreviewOnly: true, ValuesMode: true, Title: "Preview " + scope.App + " component changes", State: "preview"}
	r.Branch = "suparship/change-" + r.ID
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
