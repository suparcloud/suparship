package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
	"github.com/suparcloud/suparship/internal/secrets/hcvault"
	"github.com/suparcloud/suparship/internal/secrets/onepassword"
	"github.com/suparcloud/suparship/internal/session"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func integrationBackendFixture(t *testing.T, name string, client *fake.Clientset) secrets.VaultStore {
	t.Helper()
	switch name {
	case "kubernetes":
		return secrets.NewK8sVaultStore(client)
	case "vault":
		return hcvault.NewHCVaultStore(hcvault.NewFakeClient())
	case "1password":
		op := onepassword.NewFakeClient()
		if _, err := op.CreateVault(context.Background(), "integration-test", ""); err != nil {
			t.Fatal(err)
		}
		vaults, err := op.ListVaults(context.Background())
		if err != nil || len(vaults) != 1 {
			t.Fatalf("vaults: %v %v", vaults, err)
		}
		return onepassword.NewSAVaultStore(op, func(secrets.Scope) (string, error) { return vaults[0].ID, nil })
	default:
		t.Fatalf("unknown backend %s", name)
		return nil
	}
}

func integrationBackendAPI(t *testing.T, client *fake.Clientset, platform secrets.PlatformCredentialStore) (*staticOrgProvider, func(string, string) *httptest.ResponseRecorder) {
	t.Helper()
	org := &staticOrgProvider{org: testRBACOrg()}
	auth := &authHandler{sessions: session.NewStore(time.Hour)}
	mux := http.NewServeMux()
	handler := &rbacHandler{auth: auth, orgStore: org, kubeClient: client, platformCredentials: platform}
	handler.registerRoutes(mux)
	return org, func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/org/integrations", strings.NewReader(body))
		req.AddCookie(sessionCookieFor(auth, "alice", "org_admin"))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
}

func TestIntegrationCredentialsSelectedBackendMatrix(t *testing.T) {
	for _, backendName := range []string{"kubernetes", "1password", "vault"} {
		t.Run(backendName, func(t *testing.T) {
			ctx := context.Background()
			client := fake.NewSimpleClientset()
			backend := integrationBackendFixture(t, backendName, client)
			platform := secrets.NewPlatformCredentialStore(backend)
			org, request := integrationBackendAPI(t, client, platform)
			body := `{"slack":{"enabled":true,"defaultChannel":"C012345","botToken":"xoxb-selected-backend"},"github":{"enabled":true,"defaultRepository":"acme/app","token":"ghp-selected-backend"}}`
			response := request("PUT", body)
			if response.Code != 200 {
				t.Fatalf("PUT %d: %s", response.Code, response.Body.String())
			}
			cfg := org.org.Integrations
			if backendName != "kubernetes" {
				localSecrets, err := client.CoreV1().Secrets("").List(ctx, metav1.ListOptions{})
				if err != nil || len(localSecrets.Items) != 0 {
					t.Fatal("external secret backend save also persisted a Kubernetes Secret")
				}
			}
			if !cfg.CredentialsMigrated || cfg.Slack.CredentialRef == "" || cfg.GitHub.CredentialRef == "" {
				t.Fatalf("backend references not saved: %+v", cfg)
			}
			if _, err := client.CoreV1().Secrets(integrationNamespace).Get(ctx, IntegrationCredentialsSecret, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatalf("legacy raw Secret was created: %v", err)
			}
			for key, ref := range map[string]string{"slackBotToken": cfg.Slack.CredentialRef, "githubToken": cfg.GitHub.CredentialRef} {
				stored, err := platform.LoadPlatformCredentials(ctx, ref)
				if err != nil {
					t.Fatal(err)
				}
				expected := "xoxb-selected-backend"
				if key == "githubToken" {
					expected = "ghp-selected-backend"
				}
				if string(stored["token"]) != expected {
					t.Fatal("wrong token stored in selected backend")
				}
				keys, err := backend.ListKeys(ctx, secrets.GlobalScope(), secrets.TierPlatform, ref)
				if err != nil || len(keys) != 1 || keys[0].Key != "credentials" {
					t.Fatalf("expected one concealed platform-tier field: %+v %v", keys, err)
				}
				for _, tier := range []secrets.Tier{secrets.TierApp, secrets.TierShared} {
					keys, err := backend.ListKeys(ctx, secrets.GlobalScope(), tier, ref)
					if err != nil || len(keys) != 0 {
						t.Fatalf("integration credentials mixed into app/shared tier: %v %v", keys, err)
					}
				}
			}
			loaded, err := LoadIntegrationCredentials(ctx, client, platform, cfg)
			if err != nil || string(loaded["slackBotToken"]) != "xoxb-selected-backend" || string(loaded["githubToken"]) != "ghp-selected-backend" {
				t.Fatalf("runtime credential resolution failed: %v", err)
			}
			persistedYAML, err := org.org.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			restored, err := rbac.ParseOrg(persistedYAML)
			if err != nil || restored.Integrations.Slack.CredentialRef != cfg.Slack.CredentialRef || restored.Integrations.GitHub.CredentialRef != cfg.GitHub.CredentialRef || !restored.Integrations.CredentialsMigrated {
				t.Fatalf("org YAML round-trip lost migration/references: %v", err)
			}
			persistedJSON, err := json.Marshal(org.org)
			if err != nil {
				t.Fatal(err)
			}
			for _, sensitive := range []string{"xoxb-selected-backend", "ghp-selected-backend"} {
				for _, encoded := range []string{response.Body.String(), request("GET", "").Body.String(), string(persistedYAML), string(persistedJSON)} {
					if strings.Contains(encoded, sensitive) {
						t.Fatal("credential value escaped secret backend")
					}
				}
			}
			for _, ref := range []string{cfg.Slack.CredentialRef, cfg.GitHub.CredentialRef} {
				if !strings.Contains(string(persistedYAML), ref) {
					t.Fatal("org persistence lost credential reference")
				}
				if strings.Contains(response.Body.String(), ref) || strings.Contains(string(persistedJSON), ref) {
					t.Fatal("internal credential reference exposed through JSON")
				}
			}
			response = request("PUT", `{"slack":{"enabled":true,"defaultChannel":"C012345","botToken":"xoxb-rotated-backend"}}`)
			if response.Code != 200 {
				t.Fatalf("rotation %d: %s", response.Code, response.Body.String())
			}
			if org.org.Integrations.Slack.CredentialRef == cfg.Slack.CredentialRef || org.org.Integrations.GitHub.CredentialRef != cfg.GitHub.CredentialRef {
				t.Fatal("rotation did not isolate providers")
			}
			loaded, err = LoadIntegrationCredentials(ctx, client, platform, org.org.Integrations)
			if err != nil || string(loaded["slackBotToken"]) != "xoxb-rotated-backend" || string(loaded["githubToken"]) != "ghp-selected-backend" {
				t.Fatalf("rotation runtime resolution: %v", err)
			}
		})
	}
}

type brokenIntegrationPlatformStore struct{}

func (brokenIntegrationPlatformStore) SavePlatformCredentials(context.Context, string, map[string][]byte) error {
	return errors.New("provider-secret-detail")
}
func (brokenIntegrationPlatformStore) LoadPlatformCredentials(context.Context, string) (map[string][]byte, error) {
	return nil, errors.New("provider-secret-detail")
}

func legacyIntegrationSecret() *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: IntegrationCredentialsSecret, Namespace: integrationNamespace}, Data: map[string][]byte{"slackBotToken": []byte("legacy-slack"), "githubToken": []byte("legacy-github")}}
}

func TestIntegrationCredentialsReferencedBackendNeverFallsBack(t *testing.T) {
	ctx := context.Background()
	for _, backendName := range []string{"kubernetes", "1password", "vault", "broken", "unconfigured"} {
		t.Run(backendName, func(t *testing.T) {
			client := fake.NewSimpleClientset(legacyIntegrationSecret())
			var platform secrets.PlatformCredentialStore
			switch backendName {
			case "broken":
				platform = brokenIntegrationPlatformStore{}
			case "unconfigured":
			default:
				platform = secrets.NewPlatformCredentialStore(integrationBackendFixture(t, backendName, client))
			}
			cfg := rbac.OrgIntegrations{Slack: rbac.SlackIntegration{CredentialRef: "integration-missing", Enabled: true}}
			for _, migrated := range []bool{false, true} {
				cfg.CredentialsMigrated = migrated
				loaded, err := LoadIntegrationCredentials(ctx, client, platform, cfg)
				if err == nil || len(loaded) != 0 {
					t.Fatal("missing/failing referenced backend fell back to legacy raw token")
				}
				if strings.Contains(err.Error(), "provider-secret-detail") || strings.Contains(err.Error(), "legacy-slack") {
					t.Fatal("backend error leaked credential/provider details")
				}
			}
		})
	}
	client := fake.NewSimpleClientset(legacyIntegrationSecret())
	loaded, err := LoadIntegrationCredentials(ctx, client, brokenIntegrationPlatformStore{}, rbac.OrgIntegrations{CredentialsMigrated: true})
	if err != nil || len(loaded["slackBotToken"]) != 0 || len(loaded["githubToken"]) != 0 {
		t.Fatal("cleared migrated references revived legacy credentials")
	}
}

func TestIntegrationCredentialMigrationUsesSelectedBackend(t *testing.T) {
	for _, backendName := range []string{"kubernetes", "1password", "vault"} {
		t.Run(backendName, func(t *testing.T) {
			ctx := context.Background()
			client := fake.NewSimpleClientset(legacyIntegrationSecret())
			platform := secrets.NewPlatformCredentialStore(integrationBackendFixture(t, backendName, client))
			org, request := integrationBackendAPI(t, client, platform)
			response := request("PUT", `{"slack":{"enabled":true,"defaultChannel":"C012345"}}`)
			if response.Code != 200 {
				t.Fatalf("migration %d: %s", response.Code, response.Body.String())
			}
			loaded, err := LoadIntegrationCredentials(ctx, client, platform, org.org.Integrations)
			if err != nil || string(loaded["slackBotToken"]) != "legacy-slack" || string(loaded["githubToken"]) != "legacy-github" {
				t.Fatalf("legacy tokens were not both migrated: %v", err)
			}
			if _, err := client.CoreV1().Secrets(integrationNamespace).Get(ctx, IntegrationCredentialsSecret, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Fatalf("legacy raw Secret remains after successful migration: %v", err)
			}
			response = request("PUT", `{"slack":{"enabled":false,"botToken":""}}`)
			if response.Code != 200 {
				t.Fatalf("clear %d: %s", response.Code, response.Body.String())
			}
			if _, err := client.CoreV1().Secrets(integrationNamespace).Create(ctx, legacyIntegrationSecret(), metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			loaded, err = LoadIntegrationCredentials(ctx, client, platform, org.org.Integrations)
			if err != nil || len(loaded["slackBotToken"]) != 0 || string(loaded["githubToken"]) != "legacy-github" {
				t.Fatal("explicitly cleared Slack credential revived from legacy Secret")
			}
		})
	}
}

func TestIntegrationCredentialBackendFailureDoesNotPersistRawToken(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(legacyIntegrationSecret())
	org, request := integrationBackendAPI(t, client, brokenIntegrationPlatformStore{})
	response := request("PUT", `{"slack":{"enabled":true,"defaultChannel":"C012345","botToken":"xoxb-new-token"}}`)
	if response.Code != 503 {
		t.Fatalf("backend failure status %d: %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "provider-secret-detail") || strings.Contains(response.Body.String(), "xoxb-new-token") {
		t.Fatal("save error leaked credentials")
	}
	if org.org.Integrations.CredentialsMigrated || org.org.Integrations.Slack.CredentialRef != "" {
		t.Fatal("failed save advanced org references/migration")
	}
	secret, err := client.CoreV1().Secrets(integrationNamespace).Get(ctx, IntegrationCredentialsSecret, metav1.GetOptions{})
	if err != nil || string(secret.Data["slackBotToken"]) != "legacy-slack" {
		t.Fatal("failed backend save removed/overwrote legacy credentials")
	}
}

func TestIntegrationRuntimeDeliveryReadsSelectedBackend(t *testing.T) {
	for _, backendName := range []string{"kubernetes", "1password", "vault"} {
		t.Run(backendName, func(t *testing.T) {
			ctx := context.Background()
			client := fake.NewSimpleClientset()
			platform := secrets.NewPlatformCredentialStore(integrationBackendFixture(t, backendName, client))
			org, request := integrationBackendAPI(t, client, platform)
			response := request("PUT", `{"slack":{"enabled":true,"defaultChannel":"C012345","botToken":"xoxb-runtime-backend"}}`)
			if response.Code != 200 {
				t.Fatalf("settings %d: %s", response.Code, response.Body.String())
			}
			// An unrelated broken GitHub reference must not block a Slack-only
			// deployment alert. This exercises provider-isolated runtime reads.
			org.org.Integrations.GitHub.Enabled = true
			org.org.Integrations.GitHub.CredentialRef = "integration-missing-github"
			apps := newMemAppStore()
			app := &domain.App{Name: "api", ProjectName: "demo"}
			apps.addApp(app)
			ah := &appHandler{kubeClient: client, orgProvider: org, appStore: apps, platformCredentials: platform}
			sent := 0
			ah.cdNotifications.client = &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
				sent++
				if req.URL.String() != "https://slack.com/api/chat.postMessage" || req.Header.Get("Authorization") != "Bearer xoxb-runtime-backend" {
					t.Fatal("delivery did not use selected backend credential")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"ts":"1700000000.000001","channel":"CDEFAULT"}`)), Header: http.Header{}}, nil
			})}
			event := cdNotification{Kind: "failure", Environment: "prod", Message: "Deployment needs attention"}
			if err := ah.enqueueCD(ctx, app, event); err != nil {
				t.Fatal(err)
			}
			entry, err := ah.claimCDEntry(ctx)
			if err != nil || entry == nil {
				t.Fatalf("claim %v %v", entry, err)
			}
			ah.deliverCDEntry(ctx, *entry)
			if sent != 1 {
				t.Fatalf("delivery calls %d", sent)
			}
			outbox, err := loadCDOutbox(ctx, client)
			if err != nil || len(outbox.Pending) != 0 {
				t.Fatalf("delivery not acknowledged: %v", err)
			}
		})
	}
}
