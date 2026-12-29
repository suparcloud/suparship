package main

import (
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
)

func TestExplicitDeploymentTargetsNeverFallBackToActive(t *testing.T) {
	adapter := &gitOpsPublisherAdapter{}
	aks := gitops.ClusterTarget{Name: "aks", Server: "https://aks"}
	eks := gitops.ClusterTarget{Name: "eks", Server: "https://eks"}
	res := envResolved{bound: true, clusters: []gitops.ClusterTarget{aks}, allClusters: []gitops.ClusterTarget{aks, eks}}
	app := &domain.App{Spec: domain.AppSpec{EnvironmentDefaults: map[string]domain.EnvironmentOverride{}}}
	for _, env := range []string{"staging", "production"} {
		app.Spec.EnvironmentDefaults[env] = domain.EnvironmentOverride{TargetClusters: []string{"eks"}}
		got, err := adapter.appClusterTargets(app, env, res)
		if err != nil || len(got) != 1 || got[0].Server != eks.Server {
			t.Fatalf("%s: %v %v", env, got, err)
		}
		for _, refs := range [][]gitops.ClusterTarget{{aks}, nil} {
			missing := res
			missing.allClusters = refs
			if got, err := adapter.appClusterTargets(app, env, missing); err == nil || len(got) != 0 {
				t.Fatalf("unexpected fallback: %v", got)
			}
		}
	}
}
