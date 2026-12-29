package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
)

func nextTargetsDTO(defaults map[string]domain.EnvironmentOverride) map[string][]string {
	out := map[string][]string{}
	for name, ov := range defaults {
		if ov.NextTargets != nil {
			out[name] = *ov.NextTargets
		}
	}
	return out
}

// Keep the actual placement in TargetClusters so logs, Argo, and subsequent
// values edits all address the running release, even after a one-off choice.
func (ah *appHandler) applyPromotionTargets(ctx context.Context, app *domain.App, env string, plan *PromotionTargets) (func() error, error) {
	old := app.Spec.EnvironmentDefaults[env]
	next := old
	next.NextTargets = nil
	if plan == nil {
		next.TargetClusters = *old.NextTargets
	} else {
		if plan.Clusters == nil || !slices.Equal(plan.Previous, old.TargetClusters) {
			return nil, fmt.Errorf("%w: reload the deployment targets before promoting", errPromoteBadRequest)
		}
		next.TargetClusters = plan.Clusters
		if !plan.Remember {
			next.NextTargets = old.NextTargets
			if next.NextTargets == nil {
				saved := append([]string{}, old.TargetClusters...)
				next.NextTargets = &saved
			}
		}
	}
	if ah.orgProvider == nil {
		return nil, errors.New("cannot verify deployment clusters without organization configuration")
	}
	org, err := ah.orgProvider.GetOrg(ctx)
	if err != nil || org == nil {
		return nil, errors.New("cannot resolve deployment targets")
	}
	if err := validateOrgTargets(org, map[string][]string{env: next.TargetClusters}); err != nil {
		return nil, fmt.Errorf("%w: %v", errPromoteBadRequest, err)
	}
	var current, desired []string
	for _, e := range org.Environments {
		if e.Name != env {
			continue
		}
		current = domain.ResolveAppClusterTargets(old.TargetClusters, e.ResolveDeployTargets(), e.ClusterRefs)
		desired = domain.ResolveAppClusterTargets(next.TargetClusters, e.ResolveDeployTargets(), e.ClusterRefs)
		break
	}
	if len(desired) == 0 {
		return nil, fmt.Errorf("%w: no available clusters in %s", errPromoteBadRequest, env)
	}
	if plan != nil && !plan.ConfirmRemoval {
		for _, c := range current {
			if !slices.Contains(desired, c) {
				return nil, fmt.Errorf("%w: confirm removal of %s", errPromoteBadRequest, c)
			}
		}
	}
	if app.Spec.EnvironmentDefaults == nil {
		app.Spec.EnvironmentDefaults = map[string]domain.EnvironmentOverride{}
	}
	app.Spec.EnvironmentDefaults[env] = next
	if err := ah.appStore.SaveApp(ctx, app.ProjectName, app); err != nil {
		return nil, fmt.Errorf("save deployment targets: %w", err)
	}
	publish := func(c context.Context) error {
		if ah.gitOpsPublisher == nil {
			return nil
		}
		// A placement change also updates Kargo Stage targets. Publishing only
		// workload files would leave the previous cluster list in the pipeline.
		return ah.republishStable(c, app)
	}
	restore := func(republish bool) error {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		app.Spec.EnvironmentDefaults[env] = old
		if err := ah.appStore.SaveApp(c, app.ProjectName, app); err != nil {
			return fmt.Errorf("restore target configuration: %w", err)
		}
		if republish {
			if err := publish(c); err != nil {
				return fmt.Errorf("restore target manifests: %w", err)
			}
		}
		return nil
	}
	if err := publish(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("publish deployment targets: %w", err), restore(false))
	}
	return func() error { return restore(true) }, nil
}
