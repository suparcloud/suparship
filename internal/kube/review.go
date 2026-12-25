package kube

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/suparcloud/suparship/internal/product"
)

type TransitionPlan struct {
	Target               string
	State                TransitionReport
	Inventory            *product.ProjectInventory
	Review, Dependencies string
	Blockers             []string
	Output               map[string]any
}

func (store *K8sAppStore) ReviewTransition(ctx context.Context, cluster, scope, name string) (*TransitionPlan, error) {
	return store.ReviewTarget(ctx, cluster, scope, name, "")
}
func (store *K8sAppStore) ReviewTarget(ctx context.Context, cluster, scope, name, target string) (*TransitionPlan, error) {
	client := store.client
	input, err := product.LoadLegacyScope(ctx, client, scope)
	if err != nil {
		return nil, err
	}
	id := product.LegacyProjectID(scope, name)
	stored := input.ProjectSlugs[id]
	if stored != "" {
		if target != "" && target != stored {
			return nil, errors.New("cannot rename active migration")
		}
		target = stored
	}
	if target == "" {
		target = name
	}
	if input.ProjectSlugs == nil {
		input.ProjectSlugs = map[string]string{}
	}
	input.ProjectSlugs[id] = target
	plan, err := product.PlanLegacyImport(input)
	if err != nil {
		return nil, err
	}

	sourceKey := "suparship-app-" + scope + "-" + name
	versions := map[string]string{}
	for key, v := range input.InputVersions {
		if key != sourceKey {
			versions[key] = v
		}
	}
	snapshot, err := json.Marshal(versions)
	if err != nil {
		return nil, err
	}
	dependencies := fmt.Sprintf("%x", sha256.Sum256(snapshot))
	state, err := store.Transition(ctx, scope, name, "plan", "", dependencies)
	if err != nil {
		return nil, err
	}
	inv := plan.Inventory(input)
	var row *product.ProjectInventory
	for i := range inv.Projects {
		if inv.Projects[i].ID == state.Project {
			row = &inv.Projects[i]
		}
	}
	if row == nil {
		return nil, errors.New("missing source project")
	}
	proof := plan.CompareAccess(input, scope, state.Project)
	blockers := []string{}
	if proof.Differences > 0 {
		blockers = append(blockers, "access or token scope mismatch")
	}
	if state.Publication != "" {
		blockers = append(blockers, "publication in progress")
	}
	if state.DependencyDrift {
		blockers = append(blockers, "dependencies changed since stage")
	}

	if row.DirectDelivery {
		blockers = append(blockers, "direct delivery needs separate verification")
	}
	if len(row.Environments) == 0 {
		blockers = append(blockers, "no registered environments")
	}
	ids := map[string]bool{}
	for _, id := range state.Services {
		ids[id] = true
	}
	for _, svc := range row.Services {
		if !ids[svc.ID] {
			blockers = append(blockers, "service identity mismatch")
		}
	}
	if len(row.Services) != len(state.Services) {
		blockers = append(blockers, "service count mismatch")
	}
	if input.InputVersions["suparship-app-"+scope+"-"+name] != state.Revision {
		return nil, errors.New("source changed during planning")
	}
	raw, err := json.Marshal([]any{cluster, state, input.InputVersions})
	if err != nil {
		return nil, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	return &TransitionPlan{target, state, row, digest, dependencies, blockers, map[string]any{"access": proof, "state": state, "review": digest, "inventory": row, "blockers": blockers, "scopeBindings": inv.AccessBindings, "scopeTokens": inv.TokenScopes, "scopeStacks": inv.Stacks, "sourceCount": len(input.InputVersions)}}, nil
}
