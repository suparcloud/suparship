package changerequest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const settingsSecret = "suparship-change-review-settings"

// OrganizationSettings is deliberately separate from Config: credential contents
// and operator file paths must never be returned by the settings API.
type OrganizationSettings struct {
	Inherited       bool   `json:"inherited"`
	ConnectionError string `json:"connectionError,omitempty"`

	Version                 string            `json:"version"`
	Configured              bool              `json:"configured"`
	Repository              string            `json:"repository"`
	Branch                  string            `json:"branch"`
	EligibilityRepository   string            `json:"eligibilityRepository"`
	AppID                   int64             `json:"appID"`
	InstallationID          int64             `json:"installationID"`
	ArgoAPI                 *ArgoAPIReference `json:"argoAPI,omitempty"`
	ArgoServer              string            `json:"argoServer"`
	PublicURL               string            `json:"publicURL"`
	PrivateKeyConfigured    bool              `json:"privateKeyConfigured"`
	WebhookSecretConfigured bool              `json:"webhookSecretConfigured"`
	ArgoTokenConfigured     bool              `json:"argoTokenConfigured"`
}
type OrganizationUpdate struct {
	OrganizationSettings
	PrivateKey    string `json:"privateKey,omitempty"`
	WebhookSecret string `json:"webhookSecret,omitempty"`
	ArgoToken     string `json:"argoToken,omitempty"`
}
type ScopeSettings struct {
	CanEdit                bool   `json:"canEdit"`
	Version                string `json:"version"`
	OrganizationConfigured bool   `json:"organizationConfigured"`
	Enabled                bool   `json:"enabled"`
	Scope                  Scope  `json:"scope"`
}

// Manager reads the shared Secret on every operation. Immutable snapshots avoid
// credential/configuration races and make changes visible across server replicas.
// Credentials and configuration are committed in one Kubernetes CAS operation.
type Manager struct {
	Connections func(context.Context) (Config, error)

	Store          *Store
	Apps           domain.AppStore
	Authz          rbac.Authorizer
	Fallback       *Config
	RenderValues   func(context.Context, *domain.App, Scope, []byte) (map[string]any, error)
	ValidateTarget func(context.Context, Config) error
	Probe          func(context.Context, *Service, *Scope) error
	mu             sync.Mutex
	cachedVersion  string
	cached         *Service
}

func (m *Manager) readStored(ctx context.Context) (*Config, string, error) {
	secret, err := m.Store.Client.CoreV1().Secrets(namespace).Get(ctx, settingsSecret, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if m.Fallback == nil {
			return nil, "", nil
		}
		c := *m.Fallback
		c.Scopes = append([]Scope(nil), c.Scopes...)
		return &c, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("cannot read review settings")
	}
	var c Config
	if json.Unmarshal(secret.Data["config.json"], &c) != nil {
		return nil, "", fmt.Errorf("invalid saved review settings")
	}
	c.PrivateKey = string(secret.Data["privateKey"])
	c.WebhookSecret = string(secret.Data["webhookSecret"])
	c.ArgoToken = string(secret.Data["argoToken"])
	if err = c.Validate(); err != nil {
		return nil, "", err
	}
	return &c, secret.ResourceVersion, nil
}
func (m *Manager) read(ctx context.Context) (*Config, string, error) {
	return m.readConnections(ctx, true)
}

func (m *Manager) readConnections(ctx context.Context, needArgo bool) (*Config, string, error) {
	c, v, e := m.readStored(ctx)
	if e != nil || c == nil || !c.UseExistingConnections {
		return c, v, e
	}
	if m.Connections == nil {
		return nil, v, fmt.Errorf("existing connections are unavailable")
	}
	connection, e := m.Connections(ctx)
	if e != nil {
		return nil, v, e
	}
	if connection.Repository != c.Repository || connection.Branch != c.Branch {
		return nil, v, fmt.Errorf("GitOps repository or branch changed; verify review connections again in organization settings")
	}
	c.GitHubToken = connection.GitHubToken
	c.Kubernetes = connection.Kubernetes
	if c.ArgoAPI != nil {
		if !needArgo {
			return c, v, nil
		}
		return c, v, m.resolveArgo(ctx, c)
	}
	c.ArgoServer = connection.ArgoServer
	c.ArgoToken = connection.ArgoToken
	c.ArgoTokenFile = connection.ArgoTokenFile
	return c, v, nil
}
func settings(c *Config, version string) OrganizationSettings {
	out := OrganizationSettings{Version: version}
	if c == nil {
		return out
	}
	return OrganizationSettings{Version: version, Configured: true, Repository: c.Repository, Branch: c.Branch, EligibilityRepository: c.EligibilityRepository, AppID: c.AppID, InstallationID: c.InstallationID, ArgoServer: c.ArgoServer, PublicURL: c.PublicURL, PrivateKeyConfigured: c.PrivateKey != "" || c.PrivateKeyFile != "", WebhookSecretConfigured: c.WebhookSecret != "" || c.WebhookSecretFile != "", ArgoTokenConfigured: c.ArgoToken != "" || c.ArgoTokenFile != ""}
}
func (m *Manager) Organization(ctx context.Context) (OrganizationSettings, error) {
	c, v, e := m.readStored(ctx)
	if e != nil {
		return OrganizationSettings{}, e
	}
	out := settings(c, v)
	if m.Connections != nil {
		out.Inherited = true
		if c != nil && c.UseExistingConnections {
			out.ArgoAPI = c.ArgoAPI
		}
		connection, err := m.Connections(ctx)
		if err != nil {
			out.ConnectionError = err.Error()
			out.Configured = false
		} else {
			out.Repository = connection.Repository
			out.Branch = connection.Branch
			out.EligibilityRepository = connection.Repository
			out.ArgoServer = "Existing Kubernetes connection (argocd namespace)"
			if connection.ArgoServer != "" {
				out.ArgoServer = connection.ArgoServer
				out.ArgoTokenConfigured = true
			}
			out.Configured = c != nil && c.UseExistingConnections && c.Repository == connection.Repository && c.Branch == connection.Branch
		}
	}
	return out, nil
}
func (m *Manager) Scope(ctx context.Context, project, app, env string) (ScopeSettings, error) {
	c, v, e := m.readStored(ctx)
	out := ScopeSettings{Version: v, OrganizationConfigured: c != nil, Scope: Scope{Project: project, App: app, Environment: env}}
	if c != nil {
		if scope, ok := c.Scope(project, app, env); ok {
			out.Scope = scope
			out.Enabled = true
		}
	}
	return out, e
}
func (m *Manager) Service(ctx context.Context) (*Service, error) {
	return m.service(ctx, true)
}

func (m *Manager) service(ctx context.Context, needArgo bool) (*Service, error) {
	c, v, e := m.readConnections(ctx, needArgo)
	if e != nil || c == nil {
		return nil, e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cacheVersion := v
	if c.UseExistingConnections {
		cacheVersion += Digest(c.GitHubToken) + Digest(c.ArgoToken) + c.ArgoServer
	}
	if m.cached != nil && m.cachedVersion == cacheVersion {
		return m.cached, nil
	}
	s := New(*c, m.Store, m.Apps, m.Authz)
	s.RenderValues = func(ctx context.Context, a *domain.App, scope Scope, b []byte) (map[string]any, error) {
		if m.RenderValues == nil {
			return nil, fmt.Errorf("review renderer unavailable")
		}
		return m.RenderValues(ctx, a, scope, b)
	}
	s.CheckCurrent = func(ctx context.Context) error {
		latest, current, e := m.readConnections(ctx, needArgo)
		if e != nil {
			return e
		}
		if current != v || (c.UseExistingConnections && (latest == nil || Digest(latest.GitHubToken) != Digest(c.GitHubToken))) {
			return fmt.Errorf("review settings changed; retry the operation")
		}
		return nil
	}
	m.cached = s
	m.cachedVersion = cacheVersion
	return s, nil
}
func (m *Manager) Guard(ctx context.Context, repo string, beforePush bool) error {
	stored, _, err := m.readStored(ctx)
	if err != nil {
		return err
	}
	if stored == nil || len(stored.Scopes) == 0 {
		return nil
	}
	// Direct publication checks Git markers without requiring a working diff credential.
	s, e := m.service(ctx, false)
	if e != nil {
		return e
	}
	if s == nil {
		return nil
	}
	return s.Guard(ctx, repo, beforePush)
}
func (m *Manager) ValidateRepository(repo, branch string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := m.readStored(ctx)
	if err != nil {
		return err
	}
	if c == nil || len(c.Scopes) == 0 {
		return nil
	}
	return (&Service{Config: *c}).ValidateRepository(repo, branch)
}
func (m *Manager) RunOnce(ctx context.Context) {
	s, e := m.Service(ctx)
	if e == nil && s != nil {
		s.RunOnce(ctx)
	}
}

func (m *Manager) save(ctx context.Context, c Config, version string) error {
	// Existing connections are references, never copied credentials.
	if !c.UseExistingConnections {
		for _, item := range []struct {
			value *string
			file  *string
		}{{&c.PrivateKey, &c.PrivateKeyFile}, {&c.WebhookSecret, &c.WebhookSecretFile}, {&c.ArgoToken, &c.ArgoTokenFile}} {
			b, e := Credential(*item.value, *item.file)
			if e != nil {
				return fmt.Errorf("cannot read existing review credential")
			}
			*item.value = string(b)
			*item.file = ""
		}
	}
	persisted := c
	if c.UseExistingConnections {
		persisted.ArgoTokenFile = ""
	}
	raw, e := json.Marshal(persisted)
	if e != nil {
		return e
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: settingsSecret, Namespace: namespace, ResourceVersion: version}, Type: corev1.SecretTypeOpaque, Data: map[string][]byte{"config.json": raw, "privateKey": []byte(c.PrivateKey), "webhookSecret": []byte(c.WebhookSecret), "argoToken": []byte(c.ArgoToken)}}
	if c.UseExistingConnections {
		secret.Data = map[string][]byte{"config.json": raw}
	}
	if version == "" {
		_, e = m.Store.Client.CoreV1().Secrets(namespace).Create(ctx, secret, metav1.CreateOptions{})
	} else {
		_, e = m.Store.Client.CoreV1().Secrets(namespace).Update(ctx, secret, metav1.UpdateOptions{})
	}
	if e != nil {
		return fmt.Errorf("could not save review settings; reload and retry")
	}
	m.mu.Lock()
	m.cached = nil
	m.mu.Unlock()
	return nil
}
func (m *Manager) probe(ctx context.Context, c Config, scope *Scope) error {
	if e := c.Validate(); e != nil {
		return e
	}
	if m.ValidateTarget == nil {
		return fmt.Errorf("GitOps configuration unavailable")
	}
	if e := m.ValidateTarget(ctx, c); e != nil {
		return e
	}
	s := New(c, m.Store, m.Apps, m.Authz)
	if m.Probe != nil {
		return m.Probe(ctx, s, scope)
	}
	if c.UseExistingConnections {
		if scope == nil {
			return fmt.Errorf("verify existing connections through organization settings")
		}
		if _, err := s.GitHub.File(ctx, scope.ValuesPath, c.Branch); err != nil {
			return fmt.Errorf("GitOps connection cannot read this values file; check the path and Contents read permission")
		}
		return s.Argo.Validate(ctx, *scope)
	}
	key, e := Credential(c.PrivateKey, c.PrivateKeyFile)
	if e != nil {
		return fmt.Errorf("GitHub private key unavailable")
	}
	if _, e = jwt.ParseRSAPrivateKeyFromPEM(key); e != nil {
		return fmt.Errorf("invalid GitHub App RSA private key")
	}
	if _, e = s.GitHub.Base(ctx); e != nil {
		return fmt.Errorf("cannot access GitOps repository and branch with this GitHub App installation")
	}
	var repo any
	if e = s.GitHub.Do(ctx, "GET", "/repos/"+c.EligibilityRepository, nil, &repo); e != nil {
		return fmt.Errorf("cannot access contributor eligibility repository")
	}
	if scope != nil {
		if _, e = s.GitHub.File(ctx, scope.ValuesPath, c.Branch); e != nil {
			return fmt.Errorf("configured values file does not exist in the GitOps branch")
		}
		return s.Argo.Validate(ctx, *scope)
	}
	return s.Argo.Authenticate(ctx)
}
func (m *Manager) SaveOrganization(ctx context.Context, in OrganizationUpdate) error {
	unlock, e := m.Store.Lock(ctx, newID())
	if e != nil {
		return e
	}
	defer unlock()
	old, v, e := m.read(ctx)
	if e != nil {
		return e
	}
	if v != in.Version {
		return fmt.Errorf("settings changed; reload before saving")
	}
	c := Config{Repository: strings.TrimSpace(in.Repository), Branch: strings.TrimSpace(in.Branch), EligibilityRepository: strings.TrimSpace(in.EligibilityRepository), AppID: in.AppID, InstallationID: in.InstallationID, ArgoServer: strings.TrimSpace(in.ArgoServer), PublicURL: strings.TrimRight(strings.TrimSpace(in.PublicURL), "/")}
	u, e := url.Parse(c.PublicURL)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("public URL must be an HTTPS Suparship URL")
	}
	if strings.HasPrefix(c.ArgoServer, "-") || strings.ContainsAny(c.ArgoServer, " \t\r\n") {
		return fmt.Errorf("invalid ArgoCD server")
	}
	if old != nil {
		if len(old.Scopes) > 0 && (old.Repository != c.Repository || old.Branch != c.Branch || old.EligibilityRepository != c.EligibilityRepository || old.AppID != c.AppID || old.InstallationID != c.InstallationID || old.ArgoServer != c.ArgoServer) {
			return fmt.Errorf("disable app reviews before changing integration targets")
		}
		if old.Repository != c.Repository || old.AppID != c.AppID || old.InstallationID != c.InstallationID {
			requests, err := m.Store.List(ctx)
			if err != nil {
				return err
			}
			if len(requests) > 0 {
				return fmt.Errorf("review history is bound to the existing GitHub repository and installation; retain these targets and rotate credentials instead")
			}
		}
		c.Scopes = old.Scopes
		c.PrivateKey = old.PrivateKey
		c.PrivateKeyFile = old.PrivateKeyFile
		c.WebhookSecret = old.WebhookSecret
		c.WebhookSecretFile = old.WebhookSecretFile
		c.ArgoToken = old.ArgoToken
		c.ArgoTokenFile = old.ArgoTokenFile
	}
	if in.PrivateKey != "" {
		c.PrivateKey = in.PrivateKey
	}
	if in.WebhookSecret != "" {
		c.WebhookSecret = in.WebhookSecret
	}
	if in.ArgoToken != "" {
		c.ArgoToken = in.ArgoToken
	}
	if e = m.probe(ctx, c, nil); e != nil {
		return e
	}
	for _, scope := range c.Scopes {
		if e = m.probe(ctx, c, &scope); e != nil {
			return e
		}
	}
	return m.save(ctx, c, v)
}
func (m *Manager) SaveScope(ctx context.Context, in ScopeSettings) error {
	unlock, e := m.Store.Lock(ctx, newID())
	if e != nil {
		return e
	}
	defer unlock()
	c, v, e := m.readStored(ctx)
	if e != nil {
		return e
	}
	if c == nil {
		return fmt.Errorf("configure organization change reviews first")
	}
	if v != in.Version {
		return fmt.Errorf("settings changed; reload before saving")
	}
	old, existed := c.Scope(in.Scope.Project, in.Scope.App, in.Scope.Environment)
	if existed && (!in.Enabled || old != in.Scope) {
		requests, e := m.Store.List(ctx)
		if e != nil {
			return e
		}
		for _, r := range requests {
			if r.Scope.Key() != old.Key() || r.State == "closed" {
				continue
			}
			if r.State == "merged" {
				a, e := m.Apps.GetApp(ctx, old.Project, old.App)
				if e == nil && (a.ReviewReceipts[r.ID] || a.AppliedReviews[old.Key()] == r.ID) {
					continue
				}
			}
			return fmt.Errorf("close or reconcile request %s before changing review enablement", r.ID)
		}
	}
	scopes := []Scope{}
	for _, scope := range c.Scopes {
		if scope.Key() != in.Scope.Key() {
			scopes = append(scopes, scope)
		}
	}
	if in.Enabled {
		c, _, e = m.read(ctx)
		if e != nil {
			return e
		}
		app, e := m.Apps.GetApp(ctx, in.Scope.Project, in.Scope.App)
		if e != nil {
			return fmt.Errorf("app not found")
		}
		env, envErr := m.Apps.GetAppEnvironment(ctx, in.Scope.Project, in.Scope.App, in.Scope.Environment)
		if envErr != nil || env.EnvType == domain.AppEnvironmentType("preview") {
			return fmt.Errorf("app environment not found")
		}
		componentOK := len(app.Spec.Components) == 0 && in.Scope.Component == ""
		for _, component := range app.Spec.Components {
			if component.Name == in.Scope.Component {
				componentOK = true
			}
		}
		if !componentOK {
			return fmt.Errorf("select an existing app component")
		}
		scopes = append(scopes, in.Scope)
		c.Scopes = scopes
		if e = m.probe(ctx, *c, &in.Scope); e != nil {
			return e
		}
	}
	c.Scopes = scopes
	return m.save(ctx, *c, v)
}
