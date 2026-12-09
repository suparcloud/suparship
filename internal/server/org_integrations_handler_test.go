package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/secrets"
	"github.com/suparcloud/suparship/internal/session"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestOrgIntegrationsCredentialsAndAuthorization(t *testing.T) {
	mux := http.NewServeMux()
	auth := &authHandler{sessions: session.NewStore(time.Hour)}
	store := &staticOrgProvider{org: testRBACOrg()}
	client := fake.NewSimpleClientset()
	credentials := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
	rh := &rbacHandler{auth: auth, orgStore: store, kubeClient: client, platformCredentials: credentials}
	rh.registerRoutes(mux)
	request := func(method, body, user, role string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/org/integrations", strings.NewReader(body))
		if user != "" {
			req.AddCookie(sessionCookieFor(auth, user, role))
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	if rec := request("GET", "", "", ""); rec.Code != 401 {
		t.Fatalf("unauthenticated = %d", rec.Code)
	}
	if rec := request("PUT", `{}`, "bob", "developer"); rec.Code != 403 {
		t.Fatalf("developer write = %d", rec.Code)
	}
	if rec := request("GET", "", "bob", "developer"); rec.Code != 403 {
		t.Fatalf("developer read = %d", rec.Code)
	}
	body := `{"slack":{"enabled":true,"defaultChannel":"C012345","botToken":"xoxb-secret"},"github":{"enabled":true,"defaultRepository":"acme/app","token":"github-secret"}}`
	rec := request("PUT", body, "alice", "org_admin")
	if rec.Code != 200 {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatal("token exposed in response")
	}
	raw, _ := json.Marshal(store.org)
	if strings.Contains(string(raw), "secret") {
		t.Fatal("token persisted in org")
	}
	data, err := LoadIntegrationCredentials(context.Background(), client, credentials, store.org.Integrations)
	if err != nil || string(data["slackBotToken"]) != "xoxb-secret" {
		t.Fatalf("credential persistence: %v", err)
	}
	if _, err := client.CoreV1().Secrets(integrationNamespace).Get(context.Background(), IntegrationCredentialsSecret, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("unexpected direct Kubernetes credential write: %v", err)
	}
	rec = request("PUT", `{"slack":{"enabled":true,"defaultChannel":"C987654"},"github":{"enabled":true}}`, "alice", "org_admin")
	if rec.Code != 200 {
		t.Fatalf("preserve tokens: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"tokenConfigured":true`) {
		t.Fatal("missing credential status")
	}
	rec = request("PUT", `{"slack":{"enabled":true,"defaultChannel":"C987654","botToken":""}}`, "alice", "org_admin")
	if rec.Code != 422 {
		t.Fatalf("enabled without token = %d", rec.Code)
	}
	rec = request("PUT", `{"slack":{"botToken":""},"github":{"token":""}}`, "alice", "org_admin")
	if rec.Code != 200 {
		t.Fatalf("disable and clear = %d", rec.Code)
	}
	rec = request("GET", "", "alice", "org_admin")
	if strings.Contains(rec.Body.String(), `"tokenConfigured":true`) {
		t.Fatal("cleared token still configured")
	}
}

func TestIntegrationDestinationValidation(t *testing.T) {
	for _, tc := range []struct {
		channel, repo string
		valid         bool
	}{
		{"", "", true}, {"C012345", "org/repo", true}, {"G012345", "org/repo.name", true},
		{"#general", "", false}, {"C012345", "https://github.com/org/repo", false}, {"", "org/..", false}, {"", "org/repo/path", false},
	} {
		if got := validateIntegrationDestinations(tc.channel, tc.repo) == nil; got != tc.valid {
			t.Errorf("%q %q valid=%v", tc.channel, tc.repo, got)
		}
	}
}

func TestAppIntegrationSettingsRoundTripWithoutPublish(t *testing.T) {
	pub := &updatePublisher{failPublish: true}
	mux, auth, store := newTestAppUpdateMuxWithTemplates("my-project", pub, nil)
	app := pinnedComponentApp("my-project")
	if err := store.SaveApp(context.Background(), "my-project", app); err != nil {
		t.Fatal(err)
	}
	cookie := sessionCookieFor(auth, "alice", "org_admin")
	rec := patchAppJSON(mux, cookie, "my-project", "my-app", map[string]any{"slackChannel": "C012345", "githubRepository": "acme/app"})
	if rec.Code != 200 {
		t.Fatalf("PATCH %d: %s", rec.Code, rec.Body.String())
	}
	if pub.publishApps != 0 {
		t.Fatal("integration edit triggered GitOps publication")
	}
	saved, err := store.GetApp(context.Background(), "my-project", "my-app")
	if err != nil || saved.Spec.SlackChannel != "C012345" || saved.Spec.GitHubRepository != "acme/app" {
		t.Fatalf("settings not saved: %v", err)
	}
	var response updateAppResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.App.SlackChannel != "C012345" || response.App.GitHubRepository != "acme/app" {
		t.Fatal("settings absent from response")
	}
	rec = patchAppJSON(mux, cookie, "my-project", "my-app", map[string]any{"slackChannel": "#bad"})
	if rec.Code != 422 {
		t.Fatalf("invalid channel status %d", rec.Code)
	}
	saved, _ = store.GetApp(context.Background(), "my-project", "my-app")
	if saved.Spec.SlackChannel != "C012345" {
		t.Fatal("invalid edit mutated stored settings")
	}
	rec = patchAppJSON(mux, cookie, "my-project", "my-app", map[string]any{"slackChannel": "", "githubRepository": ""})
	if rec.Code != 200 {
		t.Fatalf("clear %d: %s", rec.Code, rec.Body.String())
	}
	saved, _ = store.GetApp(context.Background(), "my-project", "my-app")
	if saved.Spec.SlackChannel != "" || saved.Spec.GitHubRepository != "" {
		t.Fatal("clear did not restore inheritance")
	}
}

func TestIntegrationDeliveryStatusAndRetry(t *testing.T) {
	mux := http.NewServeMux()
	auth := &authHandler{sessions: session.NewStore(time.Hour)}
	client := fake.NewSimpleClientset()
	rh := &rbacHandler{auth: auth, orgStore: &staticOrgProvider{org: testRBACOrg()}, kubeClient: client}
	rh.registerRoutes(mux)
	err := mutateCDOutbox(context.Background(), client, func(box *cdOutbox) bool {
		box.Pending = map[string]cdOutboxEntry{
			"failed":  {Failed: true, Attempts: 8, SlackDelivered: true, LastError: "provider-secret-response", NextAttempt: time.Now().Add(time.Hour)},
			"waiting": {Attempts: 1},
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, user, role string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(sessionCookieFor(auth, user, role))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	for _, tc := range []struct{ method, path string }{{"GET", "/api/v1/org/integrations/delivery"}, {"POST", "/api/v1/org/integrations/delivery/retry"}} {
		if rec := request(tc.method, tc.path, "bob", "developer"); rec.Code != 403 {
			t.Fatalf("developer access %d", rec.Code)
		}
	}
	rec := request("GET", "/api/v1/org/integrations/delivery", "alice", "org_admin")
	if rec.Code != 200 {
		t.Fatalf("GET %d: %s", rec.Code, rec.Body.String())
	}
	var dto IntegrationDeliveryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil {
		t.Fatal(err)
	}
	if dto.Pending != 1 || dto.Failed != 1 || dto.LastError == "" {
		t.Fatalf("status %+v", dto)
	}
	if strings.Contains(rec.Body.String(), "provider-secret-response") {
		t.Fatal("raw delivery error exposed")
	}
	rec = request("POST", "/api/v1/org/integrations/delivery/retry", "alice", "org_admin")
	if rec.Code != 200 {
		t.Fatalf("retry %d: %s", rec.Code, rec.Body.String())
	}
	box, err := loadCDOutbox(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	entry := box.Pending["failed"]
	if entry.Failed || entry.Attempts != 0 || !entry.NextAttempt.IsZero() || entry.LastError != "" {
		t.Fatalf("failed entry not reset: %+v", entry)
	}
	if !entry.SlackDelivered || entry.GitHubDelivered {
		t.Fatal("retry reset provider delivery checkpoints")
	}
	if box.Pending["waiting"].Attempts != 1 {
		t.Fatal("retry modified active item")
	}
}
