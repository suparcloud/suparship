package servicemigration

import (
	"context"
	"reflect"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func projectMappingFixture(t *testing.T) (*fake.Clientset, project.Store, domain.AppStore, *rbac.K8sOrgProvider) {
	t.Helper()
	ctx := context.Background()
	client := fake.NewSimpleClientset()
	projects := project.NewK8sStore(client)
	apps := kube.NewK8sAppStore(client)
	orgProvider := rbac.NewK8sOrgProvider(client, nil)
	org := rbac.NewDefaultOrg("test-org", "Test Organization", "admin")
	org.Teams = append(org.Teams, rbac.Team{Name: "developers", DisplayName: "Developers", Members: []string{"dev"}})
	if err := orgProvider.SaveOrg(ctx, org); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"voiceai", "other"} {
		p := &project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: name}, Spec: project.ProjectSpec{DisplayName: name + " team"}}
		if name == "voiceai" {
			p.Spec.Services = []project.Service{{Name: "legacy", Template: project.TemplateRef{Name: "web"}}}
		}
		if err := projects.Save(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for _, app := range []*domain.App{
		{Name: "plain", ProjectName: "voiceai", Spec: domain.AppSpec{Template: domain.AppTemplateRef{Name: "web"}}},
		{Name: "shipnotes", ProjectName: "voiceai", Spec: domain.AppSpec{DisplayName: "Shipnotes", Components: []domain.ComponentSpec{
			{Name: "api", Enabled: true}, {Name: "worker", Enabled: true}, {Name: "db", Stateful: true, Enabled: true},
		}}},
		{Name: "shipnotes", ProjectName: "other", Spec: domain.AppSpec{Components: []domain.ComponentSpec{{Name: "api", Enabled: true}, {Name: "worker", Enabled: true}}}},
	} {
		if err := apps.SaveApp(ctx, app.ProjectName, app); err != nil {
			t.Fatal(err)
		}
	}
	return client, projects, apps, orgProvider
}

func TestProjectMappingsPlanApplyReadRollback(t *testing.T) {
	ctx := context.Background()
	client, projects, apps, org := projectMappingFixture(t)
	input := ProjectMappingInput{Teams: map[string]string{"voiceai": "developers"}, Projects: map[string]string{}}
	plan, err := PlanProjectMappings(ctx, projects, apps, org, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Mappings) != 2 || len(plan.Services) != 5 || plan.Generation == "" {
		t.Fatal(plan)
	}
	for _, m := range plan.Mappings {
		if m.Team != "developers" || m.SourceProject != "voiceai" {
			t.Fatal(m)
		}
		if m.SourceApp == "" && m.Name != "voiceai" {
			t.Fatal(m)
		}
		if m.SourceApp == "shipnotes" && (m.Name != "shipnotes" || m.DisplayName != "Shipnotes") {
			t.Fatal(m)
		}
	}
	for _, s := range plan.Services {
		if s.SourceApp == "shipnotes" && s.Project != "shipnotes" || s.SourceApp != "shipnotes" && s.Project != "voiceai" {
			t.Fatal(s)
		}
	}
	repeat, err := PlanProjectMappings(ctx, projects, apps, org, input)
	if err != nil || !reflect.DeepEqual(plan, repeat) {
		t.Fatal(repeat, err)
	}
	legacyBefore, err := client.CoreV1().ConfigMaps(project.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProjectMappings(ctx, client, input, "wrong"); err == nil {
		t.Fatal("wrong generation applied")
	}
	applied, err := ApplyProjectMappings(ctx, client, input, plan.Generation)
	if err != nil || !reflect.DeepEqual(applied, plan) {
		t.Fatal(applied, err)
	}
	applied, err = ApplyProjectMappings(ctx, client, input, plan.Generation)
	if err != nil || !reflect.DeepEqual(applied, plan) {
		t.Fatal("not idempotent", err)
	}
	cm, err := client.CoreV1().ConfigMaps(project.Namespace).Get(ctx, ProjectMappingsConfigMap, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	dyn := dynamicfake.NewSimpleDynamicClient(scheme, cm)
	mappings, err := ReadProjectMappings(ctx, dyn)
	if err != nil || !reflect.DeepEqual(mappings, plan.Mappings) {
		t.Fatal(mappings, err)
	}
	if empty, err := ReadProjectMappings(ctx, nil); err != nil || empty != nil {
		t.Fatal(empty, err)
	}
	if err := RollbackProjectMappings(ctx, client, "wrong"); err == nil {
		t.Fatal("wrong generation rolled back")
	}
	if err := RollbackProjectMappings(ctx, client, plan.Generation); err != nil {
		t.Fatal(err)
	}
	if err := RollbackProjectMappings(ctx, client, plan.Generation); err != nil {
		t.Fatal(err)
	}
	legacyAfter, err := client.CoreV1().ConfigMaps(project.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil || !reflect.DeepEqual(legacyBefore.Items, legacyAfter.Items) {
		t.Fatal("legacy inventory changed", err)
	}
}

func TestProjectMappingsCollisionsAndDrift(t *testing.T) {
	ctx := context.Background()
	client, projects, apps, org := projectMappingFixture(t)
	input := ProjectMappingInput{Teams: map[string]string{"voiceai": "developers", "other": "admins"}}
	if _, err := PlanProjectMappings(ctx, projects, apps, org, input); err == nil {
		t.Fatal("duplicate child logical project accepted")
	}
	input.Projects = map[string]string{"other/shipnotes": "other-shipnotes"}
	p, err := PlanProjectMappings(ctx, projects, apps, org, input)
	if err != nil || len(p.Mappings) != 4 {
		t.Fatal(p, err)
	}
	input.Projects["other/shipnotes"] = "voiceai"
	if _, err := PlanProjectMappings(ctx, projects, apps, org, input); err == nil {
		t.Fatal("physical project collision accepted")
	}
	input.Projects["other/shipnotes"] = "other-shipnotes"
	input.Projects["voiceai/plain"] = "plain-child"
	if _, err := PlanProjectMappings(ctx, projects, apps, org, input); err == nil {
		t.Fatal("plain app override accepted")
	}
	delete(input.Projects, "voiceai/plain")
	input.Teams["voiceai"] = "missing"
	if _, err := PlanProjectMappings(ctx, projects, apps, org, input); err == nil {
		t.Fatal("unknown team accepted")
	}
	input.Teams["voiceai"] = "developers"
	// A newly created native project cannot be shadowed by a reviewed alias.
	if err := projects.Save(ctx, &project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: "shipnotes"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProjectMappings(ctx, client, input, p.Generation); err == nil {
		t.Fatal("stale plan accepted")
	}
}
