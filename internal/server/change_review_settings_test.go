package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/domain"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func TestReviewSettingsRoutesAuthorizationAndActivation(t *testing.T) {
	_, auth, h := reviewHandler(t)
	apps := h.service.Apps.(*memAppStore)
	apps.addEnv(&domain.AppEnvironment{ProjectName: "demo", AppName: "api", EnvName: "prod"})
	m := &changerequest.Manager{Store: h.service.Store, Apps: apps, Authz: h.service.Authz, ValidateTarget: func(context.Context, changerequest.Config) error { return nil }, Probe: func(context.Context, *changerequest.Service, *changerequest.Scope) error { return nil }}
	h.service.Store.Client.(*fake.Clientset).PrependReactor("create", "secrets", func(action ktesting.Action) (bool, runtime.Object, error) {
		action.(ktesting.CreateAction).GetObject().(*corev1.Secret).ResourceVersion = "1"
		return false, nil, nil
	})
	h.manager = m
	h.service = nil
	mux := http.NewServeMux()
	h.register(mux)
	h.registerSettings(mux)
	call := func(user, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if user != "" {
			r.AddCookie(sessionCookieFor(auth, user, ""))
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	orgPath := "/api/v1/org/change-reviews"
	scopePath := "/api/v1/projects/demo/apps/api/environments/prod/change-review-settings"
	requests := "/api/v1/projects/demo/apps/api/environments/prod/change-requests"
	for _, tc := range []struct {
		user, method, path string
		status             int
	}{{"", "GET", orgPath, 401}, {"bob", "PUT", orgPath, 403}, {"carol", "GET", orgPath, 403}, {"carol", "PUT", scopePath, 403}, {"bob", "PUT", scopePath, 403}, {"carol", "GET", scopePath, 200}, {"alice", "GET", requests, 404}} {
		w := call(tc.user, tc.method, tc.path, `{}`)
		if w.Code != tc.status {
			t.Fatalf("%s %s %s: %d %s", tc.user, tc.method, tc.path, w.Code, w.Body.String())
		}
	}
	body := `{"repository":"org/gitops","branch":"main","eligibilityRepository":"org/platform","appID":1,"installationID":2,"argoServer":"argo.example.com","publicURL":"https://ship.example.com","privateKey":"private-key-value","webhookSecret":"webhook-value","argoToken":"argo-token-value"}`
	w := call("alice", "PUT", orgPath, body)
	if w.Code != 200 {
		t.Fatalf("setup: %d %s", w.Code, w.Body.String())
	}
	for _, s := range []string{"private-key-value", "webhook-value", "argo-token-value", "privateKeyFile"} {
		if strings.Contains(w.Body.String(), s) {
			t.Fatal("credential leaked")
		}
	}
	// A malicious body cannot authorize or configure a different project/app.
	w = call("alice", "PUT", scopePath, `{"version":"1","enabled":true,"scope":{"project":"other","app":"other","environment":"staging","valuesPath":"gitops-output/envs/prod/demo/api/values.yaml","argoApplication":"api-prod"}}`)
	if w.Code != 200 {
		t.Fatalf("enable: %d %s", w.Code, w.Body.String())
	}
	var state changerequest.ScopeSettings
	if e := json.Unmarshal(w.Body.Bytes(), &state); e != nil {
		t.Fatal(e)
	}
	if state.Scope.Project != "demo" || state.Scope.App != "api" || state.Scope.Environment != "prod" || !state.Enabled {
		t.Fatalf("wrong scope: %+v", state)
	}
	if w = call("alice", "GET", requests, ""); w.Code != 200 {
		t.Fatalf("not activated: %d %s", w.Code, w.Body.String())
	}
	if w = call("carol", "GET", scopePath, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"canEdit":false`) {
		t.Fatal("viewer capability incorrect")
	}
}

func TestInheritedReviewSettingsRejectDuplicateConnectionInputs(t *testing.T) {
	_, auth, h := reviewHandler(t)
	h.manager = &changerequest.Manager{Store: h.service.Store, Apps: h.service.Apps, Authz: h.service.Authz,
		Connections: func(context.Context) (changerequest.Config, error) {
			return changerequest.Config{UseExistingConnections: true, Repository: "org/gitops", EligibilityRepository: "org/gitops", Branch: "main", GitHubToken: "private-existing-pat", StatusPublisher: 99}, nil
		},
		Probe: func(context.Context, *changerequest.Service, *changerequest.Scope) error { return nil },
	}
	mux := http.NewServeMux()
	h.registerSettings(mux)
	for _, tc := range []struct {
		user, method, body string
		want               int
	}{
		{"alice", "GET", "", 200}, {"bob", "PUT", `{}`, 403},
		{"alice", "PUT", `{"repository":"attacker/repo"}`, 400},
		{"alice", "PUT", `{"privateKey":"duplicate"}`, 400},
		{"alice", "PUT", `{"argoToken":"duplicate"}`, 400},
		{"alice", "PUT", `{}`, 200},
	} {
		r := httptest.NewRequest(tc.method, "/api/v1/org/change-reviews", strings.NewReader(tc.body))
		r.AddCookie(sessionCookieFor(auth, tc.user, ""))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s %s: %d %s", tc.user, tc.method, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "private-existing-pat") {
			t.Fatal("credential leaked")
		}
	}
}
