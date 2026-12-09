package kube

import (
	"context"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestSaveTemplateFormPreservesOverridesAndRejectsStaleRevision(t *testing.T) {
	ctx := context.Background()
	before := domain.TemplateOverride{DefaultValues: map[string]any{"replicas": 3}, Metadata: &domain.TemplateMetadataOverride{Title: "Team web"}}
	raw, _ := yaml.Marshal(before)
	client := fake.NewSimpleClientset(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: TemplateOverrideConfigMapName("web"), Namespace: systemNamespace, ResourceVersion: "4"}, Data: map[string]string{templateOverrideKey: string(raw)}})
	fields := []domain.ValueFieldOverride{{Path: "replicas", Type: "number"}}
	if err := SaveTemplateForm(ctx, client, "web", "3", fields); err == nil {
		t.Fatal("accepted stale revision")
	}
	if err := SaveTemplateForm(ctx, client, "web", "4", fields); err != nil {
		t.Fatal(err)
	}
	got, err := LoadTemplateOverride(ctx, client, "web")
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata.Title != "Team web" || got.DefaultValues["replicas"] != 3 || len(got.DeveloperValues) != 1 {
		t.Fatalf("lost other overrides: %+v", got)
	}
	if err := SaveTemplateForm(ctx, client, "web", "", fields); err == nil {
		t.Fatal("empty revision overwrote an existing override")
	}
}
