package server

import (
	"context"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"k8s.io/client-go/kubernetes"

	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
)

func TestOrgAI(t *testing.T) {
	mux, ah := newSecretsMux()
	const path = "/api/v1/org/ai"
	input := map[string]string{"provider": "openai", "model": "test-model", "apiKey": "private-token"}
	for _, method := range []string{"GET", "PUT"} {
		if w := do(t, mux, ah, method, path, "carol", "viewer", input); w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	for _, method := range []string{"PUT", "GET"} {
		w := do(t, mux, ah, method, path, "alice", "org_admin", input)
		if w.Code != 200 || strings.Contains(w.Body.String(), "private-token") || !strings.Contains(w.Body.String(), `"configured":true`) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	input["apiKey"] = " "
	if w := do(t, mux, ah, "PUT", path, "alice", "org_admin", input); w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func TestOrgAIExport(t *testing.T) {
	mux, ah, client, h := newSealedExportMux(t)
	ctx := context.Background()
	org, _ := h.orgProvider.GetOrg(ctx)
	org.AI = &rbac.AIConfig{Provider: "openai", CredentialRef: "ai-openai"}
	store := secrets.NewPlatformCredentialStore(secrets.NewK8sVaultStore(client))
	if err := store.SavePlatformCredentials(ctx, "ai-openai", map[string][]byte{"apiKey": []byte("private-token")}); err != nil {
		t.Fatal(err)
	}
	check := func(query string, sealed bool) {
		w := do(t, mux, ah, "GET", "/api/v1/org/export?format=yaml"+query, "admin", "org_admin", nil)
		s := w.Body.String()
		if w.Code != 200 || !strings.Contains(s, "ai-openai") || strings.Contains(s, "private-token") || strings.Contains(s, "platform.ai-openai") != sealed || (sealed && !strings.Contains(s, secrets.GlobalVaultName())) {
			t.Fatal(w.Code, s)
		}
	}
	check("", false)
	if _, err := exec.LookPath("kubeseal"); err != nil {
		t.Skip("kubeseal unavailable")
	}
	cert := testSealingCertPEM(t)
	h.fetchCert = func(context.Context, kubernetes.Interface) ([]byte, error) { return cert, nil }
	check("&includeSecrets=1", true)
	org.SecretBackend.Type = secrets.BackendVault
	check("&includeSecrets=1", false)
}

func TestAssistantUsesOrgCredentials(t *testing.T) {
	ctx := context.Background()
	org := &staticOrgProvider{org: testRBACOrg()}
	store := secrets.NewMemVaultStore()
	handler := &secretsHandler{orgStore: org, vault: store}
	runtime := &assistantHandler{org: org, credentials: platformStore(store)}
	for _, key := range []string{"first", "rotated"} {
		req := httptest.NewRequest("PUT", "/api/v1/org/ai", strings.NewReader(`{"provider":"claude","model":"test-model","apiKey":"`+key+`"}`))
		rec := httptest.NewRecorder()
		handler.handleAI(rec, req)
		providers := runtime.activeConfig(ctx).Providers
		if rec.Code != 200 || len(providers) != 1 || providers[0].Key != key || providers[0].Model != "test-model" || providers[0].Name != "claude" {
			t.Fatal("assistant did not load saved credentials")
		}
	}
	runtime.credentials = platformStore(secrets.NewMemVaultStore())
	if len(runtime.activeConfig(ctx).Providers) != 0 {
		t.Fatal("unexpected provider after backend change")
	}
}
