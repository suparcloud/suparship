package server

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/envconfig"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	sigyaml "sigs.k8s.io/yaml"
)

func renderExport(t *testing.T, raw string) map[string]*unstructured.Unstructured {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	cmd := exec.Command("helm", "template", "suparship", "../../charts/suparship", "-n", secrets.SystemNamespace, "-f", "-")
	cmd.Stdin = strings.NewReader(raw)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm: %s", out)
	}
	docs := kyaml.NewYAMLOrJSONDecoder(bytes.NewReader(out), 4096)
	objects := map[string]*unstructured.Unstructured{}
	for {
		var obj unstructured.Unstructured
		if err := docs.Decode(&obj); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if obj.GetName() == "" {
			continue
		}
		objects[obj.GetKind()+"/"+obj.GetName()] = &obj
	}
	return objects
}

func TestExportGitOpsRoundTrip(t *testing.T) {
	mux, auth, client, h := newSealedExportMux(t)
	org := h.orgProvider.(*staticOrgProvider).org
	disabled := false
	org.SecureEndpoints = &disabled
	org.DisplayName = "0123"
	org.Branding.Name = "Deploy"
	org.ResourceNaming.AppNamespace = "{project}-{app}"
	org.AI = &rbac.AIConfig{Provider: "openai", Model: "test", CredentialRef: "ai-openai"}
	org.Integrations.Slack.Enabled = true
	org.Integrations.Slack.CredentialRef = "slack-v2"
	org.Integrations.GitHub.DefaultRepository = "org/repo"
	org.Teams = []rbac.Team{{Name: "ops", Members: []string{"admin"}}}
	org.RoleBindings = []rbac.RoleBinding{{Project: "*", Team: "ops", Role: rbac.RoleOrgAdmin}}
	org.RoutingProfiles = domain.RoutingProfiles{"external": {IngressClassName: "nginx"}}
	org.EnvConfig.Vars = map[string]string{"NUM": "001", "FLAG": "true"}
	org.EnvConfig.SecretRefs = []envconfig.SecretRef{{Provider: "vault", Name: "global/demo", Key: "password", EnvKey: "PASSWORD"}}
	org.Environments = []rbac.OrgEnvironment{
		{Name: "dev", Order: 1},
		{
			Name: "prod", Order: 0, DeployMode: rbac.DeployModeAll,
			ClusterRefs:         []string{"in-cluster"},
			AppNamespacePattern: "{app}-{env}", ProjectNamespacePattern: "{project}-{env}",
			RoutingProfiles: org.RoutingProfiles,
			EnvConfig:       envconfig.EnvConfig{Vars: map[string]string{"LEVEL": "on"}},
		},
	}
	org.SecretBackend = secrets.BackendConfig{Type: secrets.Backend1Password, OnePassword: &secrets.OnePasswordConfig{GroupName: "ops", GlobalVault: secrets.VaultRef{VaultID: "009", LastError: "do-not-export"}}, ExternalSecrets: secrets.ExternalSecretSettings{RefreshInterval: "2m"}}
	if err := envconfig.NewUpperLevelEnvWriter(client).WriteClusterEnvScopedConfig(context.Background(), "in-cluster", "prod", org.EnvConfig); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/v1/org/export?format=yaml&includeSecrets=1", nil)
	req.AddCookie(sessionCookieFor(auth, "admin", "org_admin"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), "do-not-export") {
		t.Fatalf("invalid export: %s", w.Body.String())
	}
	docs := renderExport(t, w.Body.String())
	cm := docs["ConfigMap/suparship-org-config"]
	if cm == nil || docs["ConfigMap/suparship-envvars-cluster-in-cluster--env-prod"] == nil || docs["ExternalSecret/suparship-envsecrets-org"] == nil {
		t.Fatalf("missing rendered resources: %v", docs)
	}
	raw, _, _ := unstructured.NestedString(cm.Object, "data", "org.yaml")
	got, err := rbac.ParseOrg([]byte(raw))
	if err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	if len(got.Teams) != 1 || len(got.RoleBindings) != 1 || len(got.Environments) != 2 {
		t.Fatalf("missing RBAC or environments: %s", raw)
	}
	if got.DisplayName != "0123" ||
		got.EffectiveSecureEndpoints() ||
		got.Teams[0].Name != "ops" ||
		got.RoleBindings[0].Team != "ops" ||
		got.Auth.OIDC == nil ||
		got.Auth.OIDC.ClientSecretRef.Name != "custom-oidc-secret" ||
		got.AI == nil || *got.AI != *org.AI ||
		got.Branding != org.Branding ||
		got.ResourceNaming != org.ResourceNaming ||
		got.Integrations != org.Integrations || !sameEnvConfig(got.EnvConfig, org.EnvConfig) ||
		got.SecretBackend.OnePassword == nil ||
		got.SecretBackend.OnePassword.GlobalVault.VaultID != "009" ||
		got.SecretBackend.ExternalSecrets.RefreshInterval != "2m" {
		t.Fatalf("lost organization settings: %s", raw)
	}
	e := got.Environments[1]
	if e.Order != 0 ||
		e.DeployMode != rbac.DeployModeAll ||
		e.ProjectNamespacePattern != "{project}-{env}" ||
		e.RoutingProfiles["external"].IngressClassName != "nginx" ||
		e.EnvConfig.Vars["LEVEL"] != "on" {
		t.Fatalf("lost environment: %s", raw)
	}
}

func TestExportExternalSecretPrecedence(t *testing.T) {
	_, _, client, h := newSealedExportMux(t)
	seedSecret(t, client, "custom-oidc-secret", map[string][]byte{"token": []byte("rotating-value")})
	gvr := schema.GroupVersionResource{Group: "external-secrets.io", Version: "v1", Resource: "externalsecrets"}
	external := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "external-secrets.io/v1", "kind": "ExternalSecret",
		"metadata": map[string]any{"namespace": secrets.SystemNamespace, "name": "idp", "resourceVersion": "123", "annotations": map[string]any{"last-applied": "private"}},
		"spec":     map[string]any{"target": map[string]any{"name": "custom-oidc-secret"}, "dataFrom": []any{map[string]any{"extract": map[string]any{"key": "oidc"}}}},
		"status":   map[string]any{"message": "private"}}}
	h.dynClient = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "ExternalSecretList"}, external)
	ctx := context.Background()
	v := helmValues{}
	if err := h.collectOrg(ctx, &v); err != nil {
		t.Fatal(err)
	}
	if err := h.collectExtraObjects(ctx, &v); err != nil {
		t.Fatal(err)
	}
	raw := exportYAML(t, v)
	if len(v.ExtraObjects) != 1 || v.ExtraObjects[0]["kind"] != "ExternalSecret" || strings.Contains(raw, "private") || strings.Contains(raw, "rotating-value") || strings.Contains(raw, "resourceVersion") {
		t.Fatalf("bad ESO manifest: %s", raw)
	}
	if _, err := exec.LookPath("kubeseal"); err != nil {
		t.Skip("kubeseal not installed")
	}
	seedSecret(t, client, "suparship-admin-auth", map[string][]byte{"password-hash": []byte("never-plaintext")})
	cert := testSealingCertPEM(t)
	h.fetchCert = func(context.Context, kubernetes.Interface) ([]byte, error) { return cert, nil }
	v.ExtraObjects = nil
	if err := h.collectExtraObjects(ctx, &v); err != nil {
		t.Fatal(err)
	}
	raw = exportYAML(t, v)
	var data helmValues
	if err := sigyaml.Unmarshal([]byte(raw), &data); err != nil || len(data.ExtraObjects) != 2 || strings.Contains(raw, "never-plaintext") {
		t.Fatal("invalid mixed export")
	}
	docs := renderExport(t, raw)
	if docs["ExternalSecret/idp"] == nil || docs["SealedSecret/suparship-admin-auth"] == nil || docs["SealedSecret/custom-oidc-secret"] != nil {
		t.Fatal("credential ownership conflict")
	}
}

func TestExportRejectsInlineExternalSecretData(t *testing.T) {
	_, _, _, h := newSealedExportMux(t)
	gvr := schema.GroupVersionResource{Group: "external-secrets.io", Version: "v1", Resource: "externalsecrets"}
	object := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "external-secrets.io/v1", "kind": "ExternalSecret",
		"metadata": map[string]any{"namespace": secrets.SystemNamespace, "name": "suparship-admin-auth"},
		"spec":     map[string]any{"target": map[string]any{"template": map[string]any{"data": map[string]any{"password": "private-value"}}}},
	}}
	h.dynClient = dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{gvr: "ExternalSecretList"}, object)
	w := httptest.NewRecorder()
	h.handleExport(w, httptest.NewRequest("GET", "/api/v1/org/export?includeSecrets=1&format=yaml", nil))
	if w.Code != 500 || strings.Contains(w.Body.String(), "private-value") {
		t.Fatal("unsafe credential export")
	}
}

func TestExportEmptyAccessAndVault(t *testing.T) {
	_, _, _, h := newSealedExportMux(t)
	org := h.orgProvider.(*staticOrgProvider).org
	org.Teams = nil
	org.RoleBindings = nil
	org.SecretBackend = secrets.BackendConfig{
		Type:  secrets.BackendVault,
		Vault: &secrets.HCVaultConfig{Address: "https://vault.example", Mount: "kv", Namespace: "tenant", CACert: "line 1\nline 2\n", ClusterTokens: []secrets.ClusterTokenRef{{Cluster: "test", LastError: "sensitive"}}},
	}
	v := helmValues{}
	if err := h.collectOrg(context.Background(), &v); err != nil {
		t.Fatal(err)
	}
	raw := exportYAML(t, v)
	if strings.Contains(raw, "sensitive") {
		t.Fatal("runtime error included in export")
	}
	docs := renderExport(t, raw)
	rendered, _, _ := unstructured.NestedString(docs["ConfigMap/suparship-org-config"].Object, "data", "org.yaml")
	got, err := rbac.ParseOrg([]byte(rendered))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Teams) != 0 || len(got.RoleBindings) != 0 {
		t.Fatal("restored default administrator on explicit empty access")
	}
	vault := got.SecretBackend.Vault
	if vault == nil || vault.Mount != "kv" || vault.Namespace != "tenant" || vault.CACert != org.SecretBackend.Vault.CACert {
		t.Fatal("Vault settings changed")
	}
}
