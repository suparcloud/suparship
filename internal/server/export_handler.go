package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	sigyaml "sigs.k8s.io/yaml"

	"github.com/suparcloud/suparship/internal/auth"
	"github.com/suparcloud/suparship/internal/branding"
	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/envconfig"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/registry"
	"github.com/suparcloud/suparship/internal/seal"
	"github.com/suparcloud/suparship/internal/secrets"
	"github.com/suparcloud/suparship/internal/tpl"
)

// exportHandler serves GET /api/v1/org/export which assembles the current
// server configuration into a Helm-compatible values.yaml structure.
// The optional GitOps bundle adds encrypted credentials and external references.
type exportHandler struct {
	reviewManager         *changerequest.Manager
	auth                  *authHandler
	orgProvider           rbac.OrgProvider
	clusterStore          domain.ClusterStore
	gitopsConfigStore     *gitops.ConfigStore
	registryStore         *registry.Store
	templateRegistryStore *tpl.RegistryStore
	logger                *slog.Logger
	// kubeClient reads the platform's own credential Secrets for the
	// includeSecrets=1 sealed export. Optional; nil disables that mode.
	kubeClient  kubernetes.Interface
	dynClient   dynamic.Interface
	adminSecret auth.SecretRef
	// fetchCert fetches the tooling cluster's sealed-secrets certificate.
	// Injectable for tests; nil uses seal.FetchCert with default options.
	fetchCert func(ctx context.Context, client kubernetes.Interface) ([]byte, error)
}

func (h *exportHandler) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/org/export", h.requireOrgAdmin(h.handleExport))
}

// requireOrgAdmin gates the export behind the org_admin role: the plain
// export reveals the full platform topology, and the sealed export carries
// (encrypted) credentials — neither is viewer material. Mirrors
// clusterHandler.requireOrgAdmin.
func (h *exportHandler) requireOrgAdmin(next http.HandlerFunc) http.HandlerFunc {
	return h.auth.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if h.orgProvider == nil {
			next(w, r)
			return
		}
		sess := sessionFromContext(r.Context())
		org, err := h.orgProvider.GetOrg(r.Context())
		if err != nil || org == nil {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to load org config"})
			return
		}
		if !org.HasPermissionForIdentity(sess.Username, sess.Groups, "*", rbac.RoleOrgAdmin) {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "org_admin role required"})
			return
		}
		next(w, r)
	})
}

// helmValues mirrors the onboarding-relevant sections of charts/suparship/values.yaml.
// Only safe-to-export fields are included — never secret values.
type helmChangeReviews struct {
	ArgoAPI *changerequest.ArgoAPIReference `json:"argoAPI"`
}
type helmAdmin struct {
	Secret struct {
		Name            string `json:"name"`
		Namespace       string `json:"namespace"`
		UsernameKey     string `json:"usernameKey"`
		PasswordHashKey string `json:"passwordHashKey"`
	} `json:"secret"`
}
type helmValues struct {
	Admin            *helmAdmin                   `json:"admin,omitempty"`
	ClusterVariables map[string]map[string]string `json:"clusterVariables,omitempty"`
	Integrations     *helmIntegrations            `json:"integrations,omitempty"`
	Branding         branding.Config              `json:"branding,omitempty"`
	ResourceNaming   secrets.ResourceNaming       `json:"resourceNaming,omitempty"`
	EnvConfig        envconfig.EnvConfig          `json:"envConfig,omitempty"`
	RoutingProfiles  domain.RoutingProfiles       `json:"routingProfiles,omitempty"`
	ChangeReviews    *helmChangeReviews           `json:"changeReviews,omitempty"`
	Org              helmOrg                      `json:"org"`
	Environments     []helmEnvironment            `json:"environments,omitempty"`
	Clusters         []helmCluster                `json:"clusters,omitempty"`
	GitOps           *helmGitOps                  `json:"gitops,omitempty"`
	Secrets          helmSecrets                  `json:"secrets"`
	Registries       []registry.Config            `json:"registries,omitempty"`
	Registry         *helmRegistry                `json:"registry,omitempty"`
	Templates        *helmTemplates               `json:"templates,omitempty"`
	Auth             *helmAuth                    `json:"auth,omitempty"`
	Teams            []helmTeam                   `json:"teams,omitempty"`
	RoleBindings     []helmRoleBinding            `json:"roleBindings,omitempty"`
	AI               *rbac.AIConfig               `json:"ai,omitempty"`
	// ExtraObjects contains SealedSecret and ExternalSecret manifests.
	// Rendered verbatim by the chart's extra-objects.yaml template.
	ExtraObjects []map[string]any `json:"extraObjects,omitempty"`
	// skippedSecrets lists enumerated credential Secrets that did not exist
	// at export time (listed in the YAML banner; never marshalled).
	skippedSecrets []string
}

type helmOrg struct {
	ExplicitAccess  bool   `json:"explicitAccess,omitempty"`
	CreatedAt       string `json:"createdAt,omitempty"`
	SchemaVersion   string `json:"schemaVersion,omitempty"`
	Name            string `json:"name"`
	DisplayName     string `json:"displayName"`
	SecureEndpoints bool   `json:"secureEndpoints"`
}

type helmEnvironment struct {
	AppNamespacePattern     string                 `json:"appNamespacePattern,omitempty"`
	ProjectNamespacePattern string                 `json:"projectNamespacePattern,omitempty"`
	DeployMode              string                 `json:"deployMode,omitempty"`
	EnvConfig               envconfig.EnvConfig    `json:"envConfig,omitempty"`
	RoutingProfiles         domain.RoutingProfiles `json:"routingProfiles,omitempty"`
	Name                    string                 `json:"name"`
	DisplayName             string                 `json:"displayName,omitempty"`
	Order                   int                    `json:"order"`
	ClusterRefs             []string               `json:"clusterRefs,omitempty"`
	ActiveClusterRef        string                 `json:"activeClusterRef,omitempty"`
	BaseDomain              string                 `json:"baseDomain,omitempty"`
	NamespacePattern        string                 `json:"namespacePattern,omitempty"`
}

type helmCluster struct {
	ESONamespace    string                 `json:"esoNamespace,omitempty"`
	BaseDomain      string                 `json:"baseDomain,omitempty"`
	RoutingProfiles domain.RoutingProfiles `json:"routingProfiles,omitempty"`
	Name            string                 `json:"name"`
	DisplayName     string                 `json:"displayName,omitempty"`
	APIServer       string                 `json:"apiServer,omitempty"`
	InCluster       bool                   `json:"inCluster,omitempty"`
}

type helmGitOps struct {
	CommitAuthorName    string         `json:"commitAuthorName,omitempty"`
	CommitAuthorEmail   string         `json:"commitAuthorEmail,omitempty"`
	CredentialExpiresAt string         `json:"credentialExpiresAt,omitempty"`
	Provider            string         `json:"provider,omitempty"`
	RepoURL             string         `json:"repoURL,omitempty"`
	Branch              string         `json:"branch,omitempty"`
	SubPath             string         `json:"subPath,omitempty"`
	InitializeRepo      bool           `json:"initializeRepo"`
	ExistingSecret      string         `json:"existingSecret,omitempty"`
	ArgoCDUIURL         string         `json:"argoCDUIURL,omitempty"`
	ArgoCDRepoURL       string         `json:"argoCDRepoURL,omitempty"`
	KargoGitRepoURL     string         `json:"kargoGitRepoURL,omitempty"`
	GitHub              *helmGitHub    `json:"github,omitempty"`
	Bitbucket           *helmBitbucket `json:"bitbucket,omitempty"`
}

type helmGitHub struct {
	AppID          string `json:"appId,omitempty"`
	InstallationID string `json:"installationId,omitempty"`
}

type helmBitbucket struct {
	Workspace string `json:"workspace,omitempty"`
}

type helmVault struct {
	Address       string             `json:"address,omitempty"`
	Mount         string             `json:"mount,omitempty"`
	Namespace     string             `json:"namespace,omitempty"`
	CACert        string             `json:"caCert,omitempty"`
	ClusterTokens []helmClusterToken `json:"clusterTokens,omitempty"`
}

type helmSecrets struct {
	Vault           *helmVault                     `json:"vault,omitempty"`
	ExternalSecrets secrets.ExternalSecretSettings `json:"externalSecrets,omitempty"`
	Backend         string                         `json:"backend"`
	OnePassword     *helmOnePassword               `json:"onePassword,omitempty"`
}

type helmIntegrations struct {
	CredentialsMigrated bool `json:"credentialsMigrated,omitempty"`
	Slack               struct {
		rbac.SlackIntegration
		CredentialRef string `json:"credentialRef,omitempty"`
	} `json:"slack"`
	GitHub struct {
		rbac.GitHubIntegration
		CredentialRef string `json:"credentialRef,omitempty"`
	} `json:"github"`
}
type helmConnect struct {
	Endpoint string `json:"endpoint"`
}
type helmVaultRef struct {
	Key       string `json:"key,omitempty"`
	VaultID   string `json:"vaultId,omitempty"`
	VaultName string `json:"vaultName,omitempty"`
}
type helmClusterToken struct {
	Cluster         string `json:"cluster"`
	ConnectEndpoint string `json:"connectEndpoint,omitempty"`
}
type helmOnePassword struct {
	Connect       *helmConnect       `json:"connect,omitempty"`
	GlobalVault   *helmVaultRef      `json:"globalVault,omitempty"`
	EnvVaults     []helmVaultRef     `json:"envVaults,omitempty"`
	ClusterTokens []helmClusterToken `json:"clusterTokens,omitempty"`
	GroupName     string             `json:"groupName,omitempty"`
}

type helmRegistry struct {
	Enabled             bool     `json:"enabled"`
	URL                 string   `json:"url,omitempty"`
	Username            string   `json:"username,omitempty"`
	ExistingSecret      string   `json:"existingSecret,omitempty"`
	CredentialExpiresAt string   `json:"credentialExpiresAt,omitempty"`
	Environments        []string `json:"environments,omitempty"`
}

type helmTemplates struct {
	BuiltIn  []string                   `json:"builtIn,omitempty"`
	External []helmExternalTemplateRepo `json:"external,omitempty"`
}

type helmExternalTemplateRepo struct {
	Name           string `json:"name"`
	Type           string `json:"type,omitempty"`
	RepoURL        string `json:"repoURL"`
	Ref            string `json:"ref"`
	Path           string `json:"path"`
	Chart          string `json:"chart,omitempty"`
	Version        string `json:"version,omitempty"`
	Provider       string `json:"provider,omitempty"`
	ExistingSecret string `json:"existingSecret,omitempty"`
	Namespaced     bool   `json:"namespaced,omitempty"`
}

// helmAuth / helmOIDC mirror the OIDC SSO config. The client secret value is
// never exported — only the name/key of the Secret that holds it.
type helmAuth struct {
	Configured bool      `json:"configured,omitempty"`
	OIDC       *helmOIDC `json:"oidc,omitempty"`
}

type helmOIDC struct {
	Enabled         bool             `json:"enabled"`
	IssuerURL       string           `json:"issuerURL,omitempty"`
	ClientID        string           `json:"clientID,omitempty"`
	ClientSecretRef helmSecretKeyRef `json:"clientSecretRef,omitempty"`
	RedirectURL     string           `json:"redirectURL,omitempty"`
	Scopes          []string         `json:"scopes,omitempty"`
	UsernameClaim   string           `json:"usernameClaim,omitempty"`
	GroupsClaim     string           `json:"groupsClaim,omitempty"`
}

type helmSecretKeyRef struct {
	Name string `json:"name,omitempty"`
	Key  string `json:"key,omitempty"`
}

type helmTeam struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName,omitempty"`
	Members     []string `json:"members,omitempty"`
}

type helmRoleBinding struct {
	Project string `json:"project"`
	Team    string `json:"team,omitempty"`
	Group   string `json:"group,omitempty"`
	Role    string `json:"role"`
}

func (h *exportHandler) handleExport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	vals := helmValues{
		Secrets: helmSecrets{Backend: "k8s"},
	}

	if ref := h.adminSecret; ref.Name != "" {
		vals.Admin = &helmAdmin{}
		vals.Admin.Secret.Name, vals.Admin.Secret.Namespace = ref.Name, ref.Namespace
		vals.Admin.Secret.UsernameKey, vals.Admin.Secret.PasswordHashKey = ref.UsernameKey, ref.PasswordHashKey
	}
	if h.reviewManager != nil {
		ref, err := h.reviewManager.ExportArgoAPI(ctx)
		if err != nil {
			writeJSON(w, 500, errorResponse{Error: "cannot export review settings"})
			return
		}
		if ref != nil {
			vals.ChangeReviews = &helmChangeReviews{ArgoAPI: ref}
		}
	}
	for _, collect := range []func(context.Context, *helmValues) error{h.collectOrg, h.collectClusters, h.collectGitOps, h.collectRegistry, h.collectTemplates} {
		if err := collect(ctx, &vals); err != nil {
			h.logger.Error("export: incomplete configuration", "error", err)
			writeJSON(w, 500, errorResponse{Error: "could not read all platform settings"})
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	if q := r.URL.Query().Get("includeSecrets"); q == "1" || q == "true" {
		if err := h.collectExtraObjects(ctx, &vals); err != nil {
			if errors.Is(err, seal.ErrControllerNotFound) {
				writeJSON(w, http.StatusPreconditionFailed, errorResponse{
					Error: "sealed-secrets controller not found — install it (see Platform prerequisites) to export sealed credentials",
				})
				return
			}
			h.logger.Error("export: sealing credentials failed", "error", err)
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to export credential manifests"})
			return
		}
	}

	format := r.URL.Query().Get("format")
	if format == "yaml" {
		body, err := toYAML(vals)
		if err != nil {
			writeJSON(w, 500, errorResponse{Error: "cannot encode Helm values"})
			return
		}
		w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=values.yaml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(vals)
}

func (h *exportHandler) collectOrg(ctx context.Context, vals *helmValues) error {
	if h.orgProvider == nil {
		return nil
	}
	org, err := h.orgProvider.GetOrg(ctx)
	if err != nil {
		return err
	}
	if org == nil {
		return errors.New("missing organization")
	}
	vals.AI = org.AI
	vals.ResourceNaming, vals.Branding = org.ResourceNaming, org.Branding
	vals.EnvConfig, vals.RoutingProfiles = org.EnvConfig, org.RoutingProfiles
	if i := org.Integrations; i != (rbac.OrgIntegrations{}) {
		x := &helmIntegrations{CredentialsMigrated: i.CredentialsMigrated}
		x.Slack.SlackIntegration, x.Slack.CredentialRef = i.Slack, i.Slack.CredentialRef
		x.GitHub.GitHubIntegration, x.GitHub.CredentialRef = i.GitHub, i.GitHub.CredentialRef
		vals.Integrations = x
	}
	vals.Org = helmOrg{
		ExplicitAccess:  true,
		Name:            org.Name,
		CreatedAt:       org.CreatedAt,
		SchemaVersion:   org.SchemaVersion,
		DisplayName:     org.DisplayName,
		SecureEndpoints: org.EffectiveSecureEndpoints(),
	}

	for _, env := range org.Environments {
		vals.Environments = append(vals.Environments, helmEnvironment{
			Name:                    env.Name,
			AppNamespacePattern:     env.AppNamespacePattern,
			ProjectNamespacePattern: env.ProjectNamespacePattern,
			DeployMode:              env.DeployMode,
			EnvConfig:               env.EnvConfig,
			RoutingProfiles:         env.RoutingProfiles,
			DisplayName:             env.DisplayName,
			Order:                   env.Order,
			ClusterRefs:             env.ClusterRefs,
			ActiveClusterRef:        env.ActiveClusterRef,
			BaseDomain:              env.BaseDomain,
			NamespacePattern:        env.NamespacePattern,
		})
	}

	backend := org.SecretBackend
	vals.Secrets.ExternalSecrets = backend.ExternalSecrets
	if backend.Type != "" {
		vals.Secrets.Backend = string(backend.Type)
	}
	if v := backend.Vault; v != nil {
		vals.Secrets.Vault = &helmVault{Address: v.Address, Mount: v.Mount, Namespace: v.Namespace, CACert: v.CACert}
		for _, c := range v.ClusterTokens {
			vals.Secrets.Vault.ClusterTokens = append(vals.Secrets.Vault.ClusterTokens, helmClusterToken{Cluster: c.Cluster})
		}
	}
	if o := backend.OnePassword; o != nil {
		op := &helmOnePassword{GroupName: o.GroupName}
		if o.Connect.Endpoint != "" {
			op.Connect = &helmConnect{o.Connect.Endpoint}
		}
		vault := func(v secrets.VaultRef) helmVaultRef { return helmVaultRef{v.Key, v.VaultID, v.VaultName} }
		if v := vault(o.GlobalVault); v != (helmVaultRef{}) {
			op.GlobalVault = &v
		}
		for _, v := range o.EnvVaults {
			op.EnvVaults = append(op.EnvVaults, vault(v))
		}
		for _, c := range o.ClusterTokens {
			op.ClusterTokens = append(op.ClusterTokens, helmClusterToken{c.Cluster, c.ConnectEndpoint})
		}
		vals.Secrets.OnePassword = op
	}
	for _, t := range org.Teams {
		vals.Teams = append(vals.Teams, helmTeam{
			Name: t.Name, DisplayName: t.DisplayName, Members: t.Members,
		})
	}
	for _, rb := range org.RoleBindings {
		vals.RoleBindings = append(vals.RoleBindings, helmRoleBinding{
			Project: rb.Project, Team: rb.Team, Group: rb.Group, Role: string(rb.Role),
		})
	}

	// OIDC SSO config — secret ref only, never the secret value.
	if org.Auth.OIDC != nil {
		c := org.Auth.OIDC.Defaulted()
		vals.Auth = &helmAuth{Configured: true, OIDC: &helmOIDC{
			Enabled:   c.Enabled,
			IssuerURL: c.IssuerURL,
			ClientID:  c.ClientID,
			ClientSecretRef: helmSecretKeyRef{Name: c.ClientSecretRef.Name,
				Key: c.ClientSecretRef.Key},
			RedirectURL:   c.RedirectURL,
			Scopes:        c.Scopes,
			UsernameClaim: c.UsernameClaim,
			GroupsClaim:   c.GroupsClaim,
		}}
	}
	return nil
}

func (h *exportHandler) collectClusters(ctx context.Context, vals *helmValues) error {
	if h.clusterStore == nil {
		return nil
	}
	clusters, err := h.clusterStore.ListClusters(ctx)
	if err != nil {
		return err
	}
	for _, c := range clusters {
		hc := helmCluster{
			Name:            c.Name,
			DisplayName:     c.DisplayName,
			APIServer:       c.APIServer,
			BaseDomain:      c.BaseDomain,
			ESONamespace:    c.ESONamespace,
			RoutingProfiles: c.RoutingProfiles,
		}
		if c.APIServer == "https://kubernetes.default.svc" {
			hc.InCluster = true
		}
		vals.Clusters = append(vals.Clusters, hc)
	}
	if h.kubeClient == nil || len(clusters) == 0 {
		return nil
	}
	// One list avoids an API request per cluster/environment pair. Restrict
	// the snapshot to known variable maps, excluding project and app scopes.
	allowed := make(map[string]bool)
	for _, c := range clusters {
		allowed[envconfig.ClusterEnvConfigMapName(c.Name)] = true
		for _, env := range vals.Environments {
			allowed[envconfig.ClusterEnvScopedConfigMapName(c.Name, env.Name)] = true
		}
	}
	cms, err := h.kubeClient.CoreV1().ConfigMaps(envconfig.SystemNamespace).List(ctx, metav1.ListOptions{LabelSelector: "suparship.io/type=envvars"})
	if err != nil {
		return err
	}
	vals.ClusterVariables = map[string]map[string]string{}
	for _, cm := range cms.Items {
		if allowed[cm.Name] && len(cm.Data) > 0 {
			vals.ClusterVariables[cm.Name] = cm.Data
		}
	}
	return nil
}

func (h *exportHandler) collectGitOps(ctx context.Context, vals *helmValues) error {
	if h.gitopsConfigStore == nil {
		return nil
	}
	cfg, err := h.gitopsConfigStore.Get(ctx)
	if errors.Is(err, gitops.ErrConfigNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	g := &helmGitOps{
		Provider:            cfg.Provider,
		CommitAuthorName:    cfg.CommitAuthorName,
		CommitAuthorEmail:   cfg.CommitAuthorEmail,
		CredentialExpiresAt: cfg.CredentialExpiresAt,
		RepoURL:             cfg.RepoURL,
		Branch:              cfg.Branch,
		SubPath:             cfg.SubPath,
		InitializeRepo:      cfg.InitializeRepo,
		ExistingSecret:      cfg.AuthSecretRef,
		ArgoCDUIURL:         cfg.ArgoCDUIURL,
		ArgoCDRepoURL:       cfg.ArgoCDRepoURL,
		KargoGitRepoURL:     cfg.KargoGitRepoURL,
	}
	if cfg.GitHub != nil && (cfg.GitHub.AppID != "" || cfg.GitHub.InstallationID != "") {
		g.GitHub = &helmGitHub{
			AppID:          cfg.GitHub.AppID,
			InstallationID: cfg.GitHub.InstallationID,
		}
	}
	if cfg.Bitbucket != nil && cfg.Bitbucket.Workspace != "" {
		g.Bitbucket = &helmBitbucket{
			Workspace: cfg.Bitbucket.Workspace,
		}
	}
	vals.GitOps = g
	return nil
}

func (h *exportHandler) collectRegistry(ctx context.Context, vals *helmValues) error {
	if h.registryStore == nil {
		return nil
	}
	entries, err := h.registryStore.List(ctx)
	if errors.Is(err, registry.ErrConfigNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	for i := range entries {
		entries[i].Credentials = nil
	}
	vals.Registries = entries
	cfg := entries[0]
	vals.Registry = &helmRegistry{
		Enabled:             cfg.Enabled,
		URL:                 cfg.URL,
		Username:            cfg.Username,
		ExistingSecret:      cfg.AuthSecretRef,
		CredentialExpiresAt: cfg.CredentialExpiresAt,
		Environments:        cfg.Environments,
	}
	return nil
}

func (h *exportHandler) collectTemplates(ctx context.Context, vals *helmValues) error {
	if h.templateRegistryStore == nil {
		return nil
	}
	reg, err := h.templateRegistryStore.Get(ctx)
	if errors.Is(err, tpl.ErrRegistryNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	t := &helmTemplates{
		BuiltIn: reg.BuiltIn,
	}
	for _, ext := range reg.External {
		t.External = append(t.External, helmExternalTemplateRepo{
			Name:           ext.Name,
			Type:           ext.Type,
			RepoURL:        ext.RepoURL,
			Ref:            ext.Ref,
			Path:           ext.Path,
			Chart:          ext.Chart,
			Version:        ext.Version,
			Provider:       ext.Provider,
			ExistingSecret: ext.ExistingSecret,
			Namespaced:     ext.Namespaced,
		})
	}
	vals.Templates = t
	return nil
}

// Use the JSON field tags for both downloads so their settings cannot drift.
func toYAML(v helmValues) (string, error) {
	raw, err := sigyaml.Marshal(v)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# suparship Helm values exported from live configuration\n")
	if len(v.ExtraObjects) == 0 {
		b.WriteString("# Secret values are NOT included. Reference existing Secrets by name.\n")
	} else {
		b.WriteString("# Review ordinary variables before committing. Restore the sealing key and referenced secret stores on the target cluster.\n")
	}
	for _, name := range v.skippedSecrets {
		fmt.Fprintf(&b, "# Credential not present: %q\n", name)
	}
	b.Write(raw)
	return b.String(), nil
}
