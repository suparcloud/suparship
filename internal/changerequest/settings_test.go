package changerequest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

type settingsApps struct{ domain.AppStore }

func (a settingsApps) GetAppEnvironment(_ context.Context, project, app, env string) (*domain.AppEnvironment, error) {
	if env != "prod" {
		return nil, fmt.Errorf("not found")
	}
	return &domain.AppEnvironment{EnvName: env}, nil
}
func managerFixture(t *testing.T) (*Manager, OrganizationUpdate) {
	t.Helper()
	s, _ := fixture(t)
	client := s.Store.Client.(*fake.Clientset)
	version := 0
	client.PrependReactor("*", "secrets", func(action ktesting.Action) (bool, runtime.Object, error) {
		var secret *corev1.Secret
		switch action.GetVerb() {
		case "create":
			secret = action.(ktesting.CreateAction).GetObject().(*corev1.Secret)
		case "update":
			secret = action.(ktesting.UpdateAction).GetObject().(*corev1.Secret)
			old, e := client.Tracker().Get(corev1.SchemeGroupVersion.WithResource("secrets"), namespace, secret.Name)
			if e != nil {
				return true, nil, e
			}
			if old.(*corev1.Secret).ResourceVersion != secret.ResourceVersion {
				return true, nil, apierrors.NewConflict(corev1.Resource("secrets"), secret.Name, fmt.Errorf("stale"))
			}
		default:
			return false, nil, nil
		}
		version++
		secret.ResourceVersion = fmt.Sprint(version)
		return false, nil, nil
	})
	m := &Manager{Store: s.Store, Apps: settingsApps{s.Apps}, Authz: s.Authz, ValidateTarget: func(_ context.Context, c Config) error {
		return (&Service{Config: c}).ValidateRepository("https://github.com/org/gitops.git", "main")
	}, Probe: func(context.Context, *Service, *Scope) error { return nil }}
	in := OrganizationUpdate{OrganizationSettings: OrganizationSettings{Repository: "org/gitops", Branch: "main", EligibilityRepository: "org/platform", AppID: 1, InstallationID: 2, ArgoServer: "argo.example.com", PublicURL: "https://ship.example.com"}, PrivateKey: "private-key-value", WebhookSecret: "webhook-secret-value", ArgoToken: "argo-token-value"}
	return m, in
}
func TestReviewSettingsPersistReloadAndPreserveCredentials(t *testing.T) {
	ctx := context.Background()
	m, in := managerFixture(t)
	if s, e := m.Service(ctx); s != nil || e != nil {
		t.Fatalf("default should be disabled: %v", e)
	}
	if e := m.Guard(ctx, t.TempDir(), false); e != nil {
		t.Fatal(e)
	}
	if e := m.SaveOrganization(ctx, in); e != nil {
		t.Fatal(e)
	}
	out, e := m.Organization(ctx)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(out)
	for _, secret := range []string{in.PrivateKey, in.WebhookSecret, in.ArgoToken, "privateKeyFile"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("credential leaked")
		}
	}
	replica := &Manager{Store: m.Store, Apps: m.Apps, Authz: m.Authz}
	before, e := replica.Service(ctx)
	if e != nil || before.Config.PrivateKey != in.PrivateKey {
		t.Fatal("replica did not load credentials")
	}
	update := OrganizationUpdate{OrganizationSettings: out, ArgoToken: "rotated-token"}
	if e = m.SaveOrganization(ctx, update); e != nil {
		t.Fatal(e)
	}
	if e = before.CheckCurrent(ctx); e == nil {
		t.Fatal("stale snapshot accepted")
	}
	after, e := replica.Service(ctx)
	if e != nil || after.Config.ArgoToken != "rotated-token" || after.Config.PrivateKey != in.PrivateKey || after.Config.WebhookSecret != in.WebhookSecret {
		t.Fatal("rotation or blank preservation failed")
	}
	if e = m.SaveOrganization(ctx, update); e == nil {
		t.Fatal("stale update accepted")
	}
}
func TestReviewScopeEnableValidationAndDrain(t *testing.T) {
	ctx := context.Background()
	m, in := managerFixture(t)
	if e := m.SaveOrganization(ctx, in); e != nil {
		t.Fatal(e)
	}
	scope := testConfig().Scopes[0]
	state, _ := m.Scope(ctx, scope.Project, scope.App, scope.Environment)
	state.Enabled = true
	state.Scope = scope
	m.Probe = func(context.Context, *Service, *Scope) error { return fmt.Errorf("mapping mismatch") }
	if e := m.SaveScope(ctx, state); e == nil {
		t.Fatal("invalid mapping enabled")
	}
	saved, _ := m.Scope(ctx, scope.Project, scope.App, scope.Environment)
	if saved.Enabled {
		t.Fatal("failed validation persisted")
	}
	m.Probe = func(context.Context, *Service, *Scope) error { return nil }
	if e := m.SaveScope(ctx, state); e != nil {
		t.Fatal(e)
	}
	saved, _ = m.Scope(ctx, scope.Project, scope.App, scope.Environment)
	if !saved.Enabled {
		t.Fatal("not enabled")
	}
	s, e := m.Service(ctx)
	if e != nil || len(s.Config.Scopes) != 1 {
		t.Fatal("not active without restart")
	}
	org, _ := m.Organization(ctx)
	org.ArgoServer = "other.example.com"
	if e = m.SaveOrganization(ctx, OrganizationUpdate{OrganizationSettings: org}); e == nil {
		t.Fatal("active target changed")
	}
	request := &Request{ID: "pending", Scope: scope, State: "open"}
	if e = m.Store.Save(ctx, request); e != nil {
		t.Fatal(e)
	}
	saved.Enabled = false
	if e = m.SaveScope(ctx, saved); e == nil {
		t.Fatal("disabled with open request")
	}
	request.State = "merged"
	if e = m.Store.Save(ctx, request); e != nil {
		t.Fatal(e)
	}
	if e = m.SaveScope(ctx, saved); e == nil {
		t.Fatal("disabled with unreconciled merge")
	}
	app, _ := m.Apps.GetApp(ctx, scope.Project, scope.App)
	app.ReviewReceipts = map[string]bool{request.ID: true}
	if e = m.Apps.SaveApp(ctx, scope.Project, app); e != nil {
		t.Fatal(e)
	}
	if e = m.SaveScope(ctx, saved); e != nil {
		t.Fatal(e)
	}
	s, e = m.Service(ctx)
	if e != nil || len(s.Config.Scopes) != 0 {
		t.Fatal("disable not applied")
	}
}
func TestReviewSetupRejectsInvalidInputAndStorageFailures(t *testing.T) {
	for _, kind := range []string{"repository", "url", "credentials", "server", "storage"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			m, in := managerFixture(t)
			switch kind {
			case "repository":
				in.Repository = "other/repo"
			case "url":
				in.PublicURL = "https://"
			case "credentials":
				in.PrivateKey = ""
			case "server":
				in.ArgoServer = "--insecure"
			case "storage":
				m.Store.Client.(*fake.Clientset).PrependReactor("get", "secrets", func(ktesting.Action) (bool, runtime.Object, error) { return true, nil, fmt.Errorf("unavailable") })
			}
			if e := m.SaveOrganization(ctx, in); e == nil {
				t.Fatal("invalid setup accepted")
			}
			if _, e := m.Store.Client.CoreV1().Secrets(namespace).Get(ctx, settingsSecret, metav1.GetOptions{}); e == nil {
				t.Fatal("invalid setup persisted")
			}
			if kind == "storage" {
				if e := m.Guard(ctx, t.TempDir(), true); e == nil {
					t.Fatal("guard failed open")
				}
			}
		})
	}
}

func TestLegacyReviewConfigAdoptedWithoutReturningFilePaths(t *testing.T) {
	ctx := context.Background()
	m, in := managerFixture(t)
	c := testConfig()
	c.Scopes = nil
	c.Repository = in.Repository
	c.EligibilityRepository = in.EligibilityRepository
	c.AppID = in.AppID
	c.InstallationID = in.InstallationID
	dir := t.TempDir()
	for name, value := range map[string]string{"private": in.PrivateKey, "webhook": in.WebhookSecret, "argo": in.ArgoToken} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	c.PrivateKeyFile = filepath.Join(dir, "private")
	c.WebhookSecretFile = filepath.Join(dir, "webhook")
	c.ArgoTokenFile = filepath.Join(dir, "argo")
	m.Fallback = &c
	out, e := m.Organization(ctx)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(out)
	if strings.Contains(string(b), dir) {
		t.Fatal("operator path leaked")
	}
	if e = m.SaveOrganization(ctx, OrganizationUpdate{OrganizationSettings: out}); e != nil {
		t.Fatal(e)
	}
	m.Fallback = nil
	s, e := m.Service(ctx)
	if e != nil || s.Config.PrivateKey != in.PrivateKey || s.Config.PrivateKeyFile != "" {
		t.Fatal("operator adoption failed")
	}
}

func TestReviewSetupArgoAuthentication(t *testing.T) {
	for _, tc := range []struct {
		body string
		code int
		ok   bool
	}{{`{"loggedIn":true}`, 0, true}, {`{"loggedIn":false}`, 0, false}, {`<html>`, 0, false}, {`{"loggedIn":true}`, 1, false}} {
		a := &Argo{Run: func(context.Context, []string) ([]byte, int, error) { return []byte(tc.body), tc.code, nil }}
		if err := a.Authenticate(context.Background()); (err == nil) != tc.ok {
			t.Fatalf("authentication accepted=%v want=%v", err == nil, tc.ok)
		}
	}
}
