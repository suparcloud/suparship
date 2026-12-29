package server

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
)

func placementFixture(t *testing.T) (*appHandler, *memAppStore) {
	t.Helper()
	ah, store, _, _ := autoPromoteFixture(t, true)
	ah.orgProvider = &staticOrgProvider{org: &rbac.Org{Environments: []rbac.OrgEnvironment{
		{Name: "staging", ClusterRefs: []string{"dev"}},
		{Name: "prod", ClusterRefs: []string{"east", "west"}, ActiveClusterRef: "east"},
	}}}
	ah.kargoPromoter = &resolvingPromoter{}
	ah.argoAppGate = &fakeArgoAppGate{exists: true}
	return ah, store
}

func TestPromotionPlacement(t *testing.T) {
	for _, remember := range []bool{false, true} {
		ah, store := placementFixture(t)
		ctx := context.Background()
		plan := &PromotionTargets{Clusters: []string{"west"}, Remember: remember, ConfirmRemoval: true}
		if _, err := ah.promoteWithTargets(ctx, testProject, "my-app", "prod", plan, "verified-old"); err != nil {
			t.Fatal(err)
		}
		app := storedApp(t, store)
		ov := app.Spec.EnvironmentDefaults["prod"]
		if !slices.Equal(ov.TargetClusters, plan.Clusters) || (ov.NextTargets == nil) != remember {
			t.Fatalf("unexpected placement %+v", ov)
		}
		if !remember && *ov.NextTargets == nil {
			t.Fatal("restore default must survive JSON round trip")
		}
		ah.autoPromoteApp(ctx, app)
		ov = storedApp(t, store).Spec.EnvironmentDefaults["prod"]
		if ov.NextTargets != nil || (len(ov.TargetClusters) > 0) != remember {
			t.Fatalf("wrong automatic placement %+v", ov)
		}
	}
}

func TestRejectPromotionPlacement(t *testing.T) {
	for _, plan := range []PromotionTargets{
		{Clusters: []string{"west"}},
		{Clusters: []string{"dev"}, ConfirmRemoval: true},
		{Clusters: []string{"west", "west"}, ConfirmRemoval: true},
		{Clusters: []string{"west"}, Previous: []string{"east"}, ConfirmRemoval: true},
	} {
		ah, store := placementFixture(t)
		_, err := ah.promoteWithTargets(context.Background(), testProject, "my-app", "prod", &plan, "verified-old")
		if !errors.Is(err, errPromoteBadRequest) || len(storedApp(t, store).Spec.EnvironmentDefaults["prod"].TargetClusters) != 0 {
			t.Fatalf("unexpected result %v for %+v", err, plan)
		}
	}
}

type failingPlacementPromoter struct{ resolvingPromoter }

func (*failingPlacementPromoter) PromoteVerifiedRelease(context.Context, string, string, string, string, string) (KargoPromotionResult, error) {
	return KargoPromotionResult{}, errors.New("queue failed")
}
func TestRollBackPromotionPlacement(t *testing.T) {
	ah, store := placementFixture(t)
	ah.kargoPromoter = &failingPlacementPromoter{}
	_, err := ah.promoteWithTargets(context.Background(), testProject, "my-app", "prod", &PromotionTargets{Clusters: []string{"east", "west"}}, "verified-old")
	ov := storedApp(t, store).Spec.EnvironmentDefaults["prod"]
	if err == nil || ov.NextTargets != nil || len(ov.TargetClusters) != 0 {
		t.Fatalf("rollback failed %v %+v", err, ov)
	}
}

type failedPlacementPublisher struct{ recordingPublisher }

func (*failedPlacementPublisher) PublishApp(context.Context, *domain.App, []*domain.AppEnvironment) error {
	return errors.New("publish failed")
}

func TestPlacementFailureStopsPromotion(t *testing.T) {
	ah, store := placementFixture(t)
	ah.gitOpsPublisher = &failedPlacementPublisher{}
	_, err := ah.promoteWithTargets(context.Background(), testProject, "my-app", "prod", &PromotionTargets{Clusters: []string{"east", "west"}}, "verified-old")
	ov := storedApp(t, store).Spec.EnvironmentDefaults["prod"]
	if err == nil || ov.NextTargets != nil || len(ov.TargetClusters) != 0 || ah.kargoPromoter.(*resolvingPromoter).selected != "" {
		t.Fatalf("failed publish changed placement or queued promotion %v %+v", err, ov)
	}
}
