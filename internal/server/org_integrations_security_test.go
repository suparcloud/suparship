package server

import (
	"context"
	"fmt"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/session"
	"github.com/suparcloud/suparship/internal/token"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
)

type rotatingIntegrationOrgStore struct {
	switchBackend bool
	org           *rbac.Org
	rotatedRef    string
	saves         int
	fail          bool
}

func (s *rotatingIntegrationOrgStore) GetOrg(context.Context) (*rbac.Org, error) {
	cp := *s.org
	return &cp, nil
}
func (s *rotatingIntegrationOrgStore) SaveOrg(_ context.Context, org *rbac.Org) error {
	s.saves++
	if s.saves == 1 && s.switchBackend {
		s.org.SecretBackend.Type = secrets.BackendVault
		return apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "org", nil)
	}
	if s.fail {
		return fmt.Errorf("org storage unavailable")
	}
	if s.saves == 1 && s.rotatedRef != "" {
		s.org.Integrations.GitHub.CredentialRef = s.rotatedRef
		return apierrors.NewConflict(schema.GroupResource{Resource: "configmaps"}, "org", nil)
	}
	s.org = org
	return nil
}

func TestIntegrationTokenWritePreservesConcurrentRotation(t *testing.T) {
	ctx := context.Background()
	credentials := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
	for ref, value := range map[string]string{"slack-old": "old-slack", "github-old": "old-github", "github-rotated": "rotated-github"} {
		if err := credentials.SavePlatformCredentials(ctx, ref, map[string][]byte{"token": []byte(value)}); err != nil {
			t.Fatal(err)
		}
	}
	org := testRBACOrg()
	org.Integrations.CredentialsMigrated = true
	org.Integrations.Slack.CredentialRef = "slack-old"
	org.Integrations.GitHub.CredentialRef = "github-old"
	store := &rotatingIntegrationOrgStore{org: org, rotatedRef: "github-rotated"}
	rh := &rbacHandler{orgStore: store, kubeClient: fake.NewSimpleClientset(), platformCredentials: credentials}
	req := httptest.NewRequest("PUT", "/api/v1/org/integrations", strings.NewReader(`{"slack":{"botToken":"new-slack"}}`))
	rec := httptest.NewRecorder()
	rh.handlePutOrgIntegrations(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d %s", rec.Code, rec.Body.String())
	}
	if store.org.Integrations.GitHub.CredentialRef != "github-rotated" {
		t.Fatal("concurrent GitHub rotation lost")
	}
	if store.org.Integrations.Slack.CredentialRef == "slack-old" {
		t.Fatal("Slack credential not rotated")
	}
	data, err := LoadIntegrationCredentials(ctx, rh.kubeClient, credentials, store.org.Integrations)
	if err != nil || string(data["githubToken"]) != "rotated-github" || string(data["slackBotToken"]) != "new-slack" {
		t.Fatalf("rotation lost: %v", err)
	}
	if strings.Contains(rec.Body.String(), "new-slack") || strings.Contains(rec.Body.String(), "rotated-github") {
		t.Fatal("credentials exposed")
	}
}

func TestIntegrationOrgSaveFailurePreservesPreviousCredentials(t *testing.T) {
	ctx := context.Background()
	credentials := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
	if err := credentials.SavePlatformCredentials(ctx, "slack-old", map[string][]byte{"token": []byte("old-slack")}); err != nil {
		t.Fatal(err)
	}
	org := testRBACOrg()
	org.Integrations.CredentialsMigrated = true
	org.Integrations.Slack.CredentialRef = "slack-old"
	store := &rotatingIntegrationOrgStore{org: org, fail: true}
	rh := &rbacHandler{orgStore: store, kubeClient: fake.NewSimpleClientset(), platformCredentials: credentials}
	rec := httptest.NewRecorder()
	rh.handlePutOrgIntegrations(rec, httptest.NewRequest("PUT", "/api/v1/org/integrations", strings.NewReader(`{"slack":{"botToken":"new-slack"}}`)))
	if rec.Code < 500 {
		t.Fatalf("expected failed org save: %d", rec.Code)
	}
	if store.org.Integrations.Slack.CredentialRef != "slack-old" {
		t.Fatal("failed write changed active reference")
	}
	data, err := LoadIntegrationCredentials(ctx, rh.kubeClient, credentials, store.org.Integrations)
	if err != nil || string(data["slackBotToken"]) != "old-slack" {
		t.Fatalf("failed save destroyed previous token: %v", err)
	}
}

func TestOrgIntegrationsRejectProjectTokensAndMalformedJSON(t *testing.T) {
	mux := http.NewServeMux()
	tokens := token.NewMemStore()
	auth := &authHandler{sessions: session.NewStore(time.Hour), tokenStore: tokens}
	rh := &rbacHandler{auth: auth, orgStore: &staticOrgProvider{org: testRBACOrg()}, kubeClient: fake.NewSimpleClientset()}
	rh.registerRoutes(mux)
	raw, _, err := tokens.Issue(context.Background(), token.Metadata{Name: "ci", Project: "api", Role: "project_admin", CreatedBy: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"GET", "PUT"} {
		req := httptest.NewRequest(method, "/api/v1/org/integrations", strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatalf("%s project token status=%d", method, rec.Code)
		}
	}
	for _, body := range []string{`{} {}`, `{"slack":{"webhook":"https://attacker.example"}}`, `{"unknown":true}`, `{"slack":{"credentialRef":"registry-admin"}}`, `{"credentialsMigrated":true}`} {
		req := httptest.NewRequest("PUT", "/api/v1/org/integrations", strings.NewReader(body))
		req.AddCookie(sessionCookieFor(auth, "alice", "org_admin"))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("malformed request status=%d", rec.Code)
		}
	}
}

func TestIntegrationCredentialReferenceNotCommittedAcrossBackendSwitch(t *testing.T) {
	credentials := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
	org := testRBACOrg()
	org.Integrations.CredentialsMigrated = true
	org.Integrations.Slack.CredentialRef = "old-ref"
	store := &rotatingIntegrationOrgStore{org: org, switchBackend: true}
	rh := &rbacHandler{orgStore: store, platformCredentials: credentials}
	rec := httptest.NewRecorder()
	rh.handlePutOrgIntegrations(rec, httptest.NewRequest("PUT", "/api/v1/org/integrations", strings.NewReader(`{"slack":{"botToken":"new-slack"}}`)))
	if rec.Code < 500 {
		t.Fatalf("concurrent backend switch accepted: %d", rec.Code)
	}
	if store.org.Integrations.Slack.CredentialRef != "old-ref" {
		t.Fatal("reference points at credential saved to previous backend")
	}
	if store.org.SecretBackend.Type != secrets.BackendVault {
		t.Fatal("concurrent backend switch overwritten")
	}
}
