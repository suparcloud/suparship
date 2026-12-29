package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/session"
	"k8s.io/client-go/kubernetes/fake"
)

func TestDeploymentAlertDelayInheritance(t *testing.T) {
	for _, tc := range []struct{ org, app, want int }{{0, 0, 10}, {5, 0, 5}, {5, 20, 20}, {0, 30, 30}} {
		app := &domain.App{Spec: domain.AppSpec{DeploymentAlertDelayMinutes: tc.app}}
		if got := deploymentAlertDelay(app, rbac.SlackIntegration{DeploymentAlertDelayMinutes: tc.org}); got != time.Duration(tc.want)*time.Minute {
			t.Errorf("%+v: got %s", tc, got)
		}
	}
}

func TestAppAlertDelaySettingsRoundTrip(t *testing.T) {
	pub := &updatePublisher{failPublish: true}
	mux, auth, store := newTestAppUpdateMuxWithTemplates("my-project", pub, nil)
	if err := store.SaveApp(context.Background(), "my-project", pinnedComponentApp("my-project")); err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookieFor(auth, "alice", "org_admin")
	for _, delay := range []int{20, 5, 0} {
		rec := patchAppJSON(mux, cookie, "my-project", "my-app", map[string]any{"deploymentAlertDelayMinutes": delay})
		if rec.Code != 200 {
			t.Fatalf("PATCH %d: %s", rec.Code, rec.Body.String())
		}
		var response updateAppResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		saved, _ := store.GetApp(context.Background(), "my-project", "my-app")
		if saved.Spec.DeploymentAlertDelayMinutes != delay || response.App.DeploymentAlertDelayMinutes != delay {
			t.Fatal("delay did not round trip")
		}
	}
	for _, invalid := range []any{-1, 1441, 1.5} {
		rec := patchAppJSON(mux, cookie, "my-project", "my-app", map[string]any{"deploymentAlertDelayMinutes": invalid})
		if rec.Code < 400 {
			t.Fatalf("accepted invalid delay %v", invalid)
		}
	}
	if pub.publishApps != 0 {
		t.Fatal("notification edit triggered deployment")
	}
}

func TestOrgAlertDelaySettingsRoundTrip(t *testing.T) {
	mux := http.NewServeMux()
	auth := &authHandler{sessions: session.NewStore(time.Hour)}
	store := &staticOrgProvider{org: testRBACOrg()}
	rh := &rbacHandler{auth: auth, orgStore: store, kubeClient: fake.NewSimpleClientset()}
	rh.registerRoutes(mux)
	request := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/org/integrations", strings.NewReader(body))
		req.AddCookie(sessionCookieFor(auth, "alice", "org_admin"))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	for _, tc := range []struct {
		method, body string
		want         int
	}{
		{"GET", "", 10},
		{"PUT", `{"slack":{"deploymentAlertDelayMinutes":5}}`, 5},
		{"PUT", `{"slack":{"notifyOnSuccess":true}}`, 5},
		{"GET", "", 5},
		{"PUT", `{"slack":{"deploymentAlertDelayMinutes":0}}`, 10},
	} {
		rec := request(tc.method, tc.body)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", tc.body, rec.Code, rec.Body.String())
		}
		var dto OrgIntegrationsDTO
		if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
			t.Fatal(err)
		}
		if dto.Slack.DeploymentAlertDelayMinutes == nil || *dto.Slack.DeploymentAlertDelayMinutes != tc.want {
			t.Fatalf("want default %d: %s", tc.want, rec.Body.String())
		}
	}
	for _, body := range []string{`{"slack":{"deploymentAlertDelayMinutes":-1}}`, `{"slack":{"deploymentAlertDelayMinutes":1441}}`, `{"slack":{"deploymentAlertDelayMinutes":2.5}}`} {
		if rec := request("PUT", body); rec.Code < 400 {
			t.Fatalf("accepted %s", body)
		}
	}
	if store.org.Integrations.Slack.DeploymentAlertDelayMinutes != 0 {
		t.Fatal("invalid request mutated saved delay")
	}
}
