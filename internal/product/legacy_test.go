package product

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/token"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func archivedFixture(t *testing.T) *corev1.ConfigMap {
	t.Helper()
	raw := `{"name":"notes","projectName":"demo","spec":{"template":{"name":"chart"},"composed":true,"components":[{"name":"api","enabled":true,"type":"web","template":{"name":"chart"}}],"previewsEnabled":false}}`
	id := LegacyServiceID("demo", "notes", "api")
	canonical := `{"apiVersion":"suparship.io/v1alpha1","kind":"ServiceUnit","sourceProject":"demo","sourceApp":"notes","shared":{"template":{"name":"chart"},"composed":true,"previewsEnabled":false},"services":[{"name":"api","id":"` + id + `","spec":{"name":"api","enabled":true,"type":"web","template":{"name":"chart"}}}]}`
	return &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "suparship-app-demo-notes", Namespace: project.Namespace, ResourceVersion: "5", Labels: map[string]string{"suparship.io/project": "demo", "suparship.io/type": "app", "suparship.io/app": "notes"}, Annotations: map[string]string{mirrorHashKey: hashRaw(raw)}}, Data: map[string]string{"app.json": raw, canonicalKey: canonical}}
}
func TestArchivedCanonicalImport(t *testing.T) {
	cm := archivedFixture(t)
	app, composed, err := canonicalApp(cm, "demo")
	if err != nil || !composed || app.Name != "notes" {
		t.Fatalf("valid canonical rejected %v", err)
	}
	input := LegacyImportInput{Organization: &rbac.Org{Name: "org"}, Apps: []*domain.App{app}, Composed: map[string]bool{LegacyProjectID("demo", "notes"): composed}}
	plan, err := PlanLegacyImport(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Services) != 1 || plan.Services[0].ID != LegacyServiceID("demo", "notes", "api") {
		t.Fatal("one remaining composed Service lost identity")
	}
	baseline := cm.Data["app.json"]
	overlay := func(original string) string {
		raw, _ := json.Marshal(map[string]any{"version": "suparship.io/v1alpha1", "resourceVersion": "2", "mirror": original, "hash": hashRaw(original), "mappingMirror": original, "mappingHash": hashRaw(original)})
		return string(raw)
	}
	validOverlay := cm.DeepCopy()
	validOverlay.Data[overlayKey] = overlay(baseline)
	if _, _, err := canonicalApp(validOverlay, "demo"); err != nil {
		t.Fatalf("valid overlay rejected: %v", err)
	}
	for _, mutation := range []func(*corev1.ConfigMap){
		func(cm *corev1.ConfigMap) {
			cm.Data[overlayKey] = overlay(strings.Replace(baseline, `"previewsEnabled":false`, `"previewsEnabled":true`, 1))
		},
		func(cm *corev1.ConfigMap) {
			cm.Data[canonicalKey] = strings.Replace(cm.Data[canonicalKey], LegacyServiceID("demo", "notes", "api"), "bad-id", 1)
		},
		func(cm *corev1.ConfigMap) {
			cm.Data[canonicalKey] = strings.Replace(cm.Data[canonicalKey], `"enabled":true`, `"enabled":false`, 1)
		},
		func(cm *corev1.ConfigMap) { cm.Data["app.json"] += " " },
		func(cm *corev1.ConfigMap) { cm.Data[overlayKey] = `{"version":"suparship.io/v1alpha1","hash":"bad"}` },
	} {
		altered := cm.DeepCopy()
		mutation(altered)
		if _, _, err := canonicalApp(altered, "demo"); err == nil {
			t.Fatal("contradictory archive accepted")
		}
	}
}

func TestLoadLegacyScopePreservesConfigurationAndTokenScope(t *testing.T) {
	cm := archivedFixture(t)
	org := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: rbac.ConfigMapName, Namespace: project.Namespace, ResourceVersion: "1"}, Data: map[string]string{rbac.ConfigMapKey: `name: org
teams:
- name: builders
  members: [alice]
roleBindings:
- project: demo
  team: builders
  role: developer
`}}
	scope := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: project.ConfigMapPrefix + "demo", Namespace: project.Namespace, ResourceVersion: "3"}, Data: map[string]string{project.ConfigMapKey: `apiVersion: suparship.io/v1alpha1
kind: Project
metadata:
  name: demo
spec:
  envConfig:
    vars:
      SCOPE_KEY: scope-value
  envConfigByEnv:
    staging:
      vars:
        SCOPE_KEY: staging-value
  environments:
  - name: staging
    order: 1
`}}
	env := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "suparship-appenv-demo-notes-staging", Namespace: project.Namespace, ResourceVersion: "8", Labels: map[string]string{"suparship.io/type": "app-environment", "suparship.io/project": "demo"}}, Data: map[string]string{"env.json": `{"appName":"notes","projectName":"demo","envName":"staging","envType":"staging","order":1,"namespace":"demo-staging"}`}}
	tokenRaw := []byte(`{"id":"token1","project":"demo","role":"viewer","secretHash":"never-import-this"}`)
	tokens := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: token.SecretName, Namespace: project.Namespace, ResourceVersion: "9"}, Data: map[string][]byte{"token1": tokenRaw}}
	client := fake.NewSimpleClientset(org, scope, cm, env, tokens)
	input, err := LoadLegacyScope(context.Background(), client, "demo")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanLegacyImport(input)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.LegacyScopes) != 1 || plan.LegacyScopes[0].Configuration.EnvConfig.Vars["SCOPE_KEY"] != "scope-value" || plan.LegacyScopes[0].EnvConfigByEnv["staging"].Vars["SCOPE_KEY"] != "staging-value" || plan.Projects[0].LegacyScopeID != plan.LegacyScopes[0].ID {
		t.Fatal("lost legacy scope configuration")
	}
	if len(plan.Environments) != 1 || plan.Environments[0].Type != domain.AppEnvStaging || plan.SourceVersions["source/"+env.Name] != "8" {
		t.Fatal("lost environment/source version")
	}
	if len(plan.TokenScopes) != 1 || len(plan.TokenScopes[0].ProjectIDs) != 1 || plan.TokenScopes[0].ProjectIDs[0] != plan.Projects[0].ID {
		t.Fatal("token scope widened or lost")
	}
	raw, _ := json.Marshal(plan)
	if strings.Contains(string(raw), "never-import-this") {
		t.Fatal("token credential leaked")
	}
	// Read-only catalog must not fetch the token Secret.
	client.ClearActions()
	if _, err := LoadLegacyScopeCatalog(context.Background(), client, "demo"); err != nil {
		t.Fatal(err)
	}
	for _, action := range client.Actions() {
		if action.GetResource().Resource == "secrets" {
			t.Fatal("catalog requested token credential")
		}
	}
}
