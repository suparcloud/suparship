package server

import (
	"context"
	"errors"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/secrets"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServiceSecretsIsolation(t *testing.T) {
	store := newMemAppStore()
	store.addApp(&domain.App{ProjectName: "demo", Name: "crm", Spec: domain.AppSpec{Components: []domain.ComponentSpec{{Name: "worker"}, {Name: "web"}}}})
	store.addEnv(&domain.AppEnvironment{ProjectName: "demo", AppName: "crm", EnvName: "staging"})
	h := secretsHandler{appStore: store, vault: secrets.NewMemVaultStore(), republish: func(context.Context, *domain.App) error { return errors.New("vault-detail") }}
	call := func(method, service, env string, status int) string {
		r := httptest.NewRequest(method, "/", strings.NewReader(`{"entries":{"TOKEN":"private-sample"}}`))
		for k, v := range map[string]string{"project": "demo", "app": "crm", "service": service, "env": env, "key": "TOKEN"} {
			r.SetPathValue(k, v)
		}
		w := httptest.NewRecorder()
		h.handleServiceSecrets(w, r)
		s := w.Body.String()
		if w.Code != status || strings.Contains(s, "private-sample") || strings.Contains(s, "vault-detail") {
			t.Fatalf("unexpected response %d %s", w.Code, s)
		}
		return s
	}
	if !strings.Contains(call("POST", "worker", "staging", 200), `"publishPending":true`) {
		t.Fatal("publication failure lost")
	}
	call("POST", "missing", "staging", 404)
	call("POST", "worker", "missing", 404)
	if !strings.Contains(call("GET", "worker", "staging", 200), "TOKEN") || strings.Contains(call("GET", "web", "staging", 200), "TOKEN") || strings.Contains(call("GET", "worker", "", 200), "TOKEN") {
		t.Fatal("scope isolation failed")
	}
	call("DELETE", "worker", "staging", 200)
	if strings.Contains(call("GET", "worker", "staging", 200), "TOKEN") {
		t.Fatal("key still listed")
	}
}
