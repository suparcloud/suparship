package product

import (
	"encoding/json"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"strings"
	"testing"
)

func TestInventoryIsolatesProjectsAndOmitsValues(t *testing.T) {
	private := Configuration{Values: map[string]any{"password": "private"}, SecretRefs: []domain.AppSecretRef{{}}, ClusterOverrides: map[string]domain.ClusterValueOverride{"private": {}}}
	plan := ImportPlan{
		Projects:     []Project{{ID: "b"}, {ID: "a", Configuration: private}},
		Services:     []Service{{ProjectID: "a", Spec: ServiceSpec{Stateful: true, EnvironmentOverrides: map[string]ServiceEnvironmentOverride{"prod": {Configuration: private}}}}},
		Environments: []Environment{{ProjectID: "a", Slug: "prod", Order: 2}, {ProjectID: "a", Slug: "stage", Order: 1}},
	}
	report := plan.Inventory(LegacyImportInput{})
	a, b := report.Projects[0], report.Projects[1]
	if a.SecretRefs != 1 || a.Environments[0].Name != "stage" || !a.Services[0].Stateful || a.Services[0].ClusterOverrides != 1 || len(b.Services) != 0 || len(b.Environments) != 0 {
		t.Fatal("incorrect inventory scope")
	}
	data, err := json.Marshal(report)
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "password") {
		t.Fatal("inventory leaked configuration")
	}
}

func TestInventoryLegacyTopology(t *testing.T) {
	input := LegacyImportInput{Organization: &rbac.Org{Name: "demo"}, Apps: []*domain.App{
		{ProjectName: "voiceai", Name: "suite", Spec: domain.AppSpec{
			Components:          []domain.ComponentSpec{{Name: "web", Enabled: true}, {Name: "cache", Enabled: true, Stateful: true}},
			EnvironmentDefaults: map[string]domain.EnvironmentOverride{"prod": {TargetClusters: []string{"us-east"}, ClusterOverrides: map[string]domain.ClusterValueOverride{"us-east": {}}}},
		}},
		{ProjectName: "voiceai", Name: "standalone", Spec: domain.AppSpec{DeliveryMode: domain.DeliveryDirect}},
	}}
	plan, err := PlanLegacyImport(input)
	if err != nil {
		t.Fatal(err)
	}
	report := plan.Inventory(input)
	if len(report.Projects) != 2 {
		t.Fatal("expected one project per app")
	}
	for _, p := range report.Projects {
		if p.DirectDelivery {
			if p.Name != "standalone" || len(p.Services) != 1 {
				t.Fatal("standalone app lost")
			}
		} else {
			if len(p.Services) != 2 || !p.Services[0].Stateful || len(p.Environments) != 1 || p.Environments[0].TargetClusters[0] != "us-east" || p.Environments[0].ClusterOverrides != 1 {
				t.Fatal("composed app lost scope")
			}
		}
	}
}
