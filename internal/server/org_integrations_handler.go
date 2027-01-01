package server

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"unicode"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
	"k8s.io/apimachinery/pkg/util/uuid"
)

// DTOs deliberately do not embed stored configuration: clients must never
// choose backend credential references or alter migration state.
type SlackIntegrationDTO struct {
	DeploymentAlertDelayMinutes *int    `json:"deploymentAlertDelayMinutes,omitempty"`
	Enabled                     bool    `json:"enabled"`
	DefaultChannel              string  `json:"defaultChannel"`
	NotifyOnSuccess             bool    `json:"notifyOnSuccess"`
	BotToken                    *string `json:"botToken,omitempty"`
	TokenConfigured             bool    `json:"tokenConfigured"`
}
type GitHubIntegrationDTO struct {
	Enabled           bool    `json:"enabled"`
	DefaultRepository string  `json:"defaultRepository"`
	Token             *string `json:"token,omitempty"`
	TokenConfigured   bool    `json:"tokenConfigured"`
}
type OrgIntegrationsDTO struct {
	PreviewPolicy rbac.PreviewPolicy   `json:"previewPolicy"`
	Slack         SlackIntegrationDTO  `json:"slack"`
	GitHub        GitHubIntegrationDTO `json:"github"`
}
type putOrgIntegrationsRequest struct {
	PreviewPolicy *rbac.PreviewPolicy   `json:"previewPolicy"`
	Slack         *SlackIntegrationDTO  `json:"slack"`
	GitHub        *GitHubIntegrationDTO `json:"github"`
}

func integrationDTO(cfg rbac.OrgIntegrations, legacy map[string][]byte) OrgIntegrationsDTO {
	delay := int(deploymentAlertDelay(nil, cfg.Slack).Minutes())
	return OrgIntegrationsDTO{
		PreviewPolicy: cfg.PreviewPolicy.Defaults(),
		Slack:         SlackIntegrationDTO{DeploymentAlertDelayMinutes: &delay, Enabled: cfg.Slack.Enabled, DefaultChannel: cfg.Slack.DefaultChannel, NotifyOnSuccess: cfg.Slack.NotifyOnSuccess, TokenConfigured: cfg.Slack.CredentialRef != "" || (!cfg.CredentialsMigrated && len(legacy["slackBotToken"]) > 0)},
		GitHub:        GitHubIntegrationDTO{Enabled: cfg.GitHub.Enabled, DefaultRepository: cfg.GitHub.DefaultRepository, TokenConfigured: cfg.GitHub.CredentialRef != "" || (!cfg.CredentialsMigrated && len(legacy["githubToken"]) > 0)},
	}
}

func (rh *rbacHandler) handleGetOrgIntegrations(w http.ResponseWriter, r *http.Request) {
	org, err := rh.orgStore.GetOrg(r.Context())
	if err != nil {
		writeJSON(w, 500, errorResponse{Error: "failed to load org"})
		return
	}
	var legacy map[string][]byte
	if !org.Integrations.CredentialsMigrated {
		secret, err := loadLegacyIntegrationSecret(r.Context(), rh.kubeClient)
		if err != nil {
			writeJSON(w, 503, errorResponse{Error: "failed to load integration credential status"})
			return
		}
		if secret != nil {
			legacy = secret.Data
		}
	}
	writeJSON(w, 200, integrationDTO(org.Integrations, legacy))
}

func (rh *rbacHandler) handlePutOrgIntegrations(w http.ResponseWriter, r *http.Request) {
	var req putOrgIntegrationsRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeJSON(w, 400, errorResponse{Error: "invalid request body"})
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, 400, errorResponse{Error: "invalid request body"})
		return
	}
	org, err := rh.orgStore.GetOrg(r.Context())
	if err != nil {
		writeJSON(w, 500, errorResponse{Error: "failed to load org"})
		return
	}
	var initialBackend secrets.BackendConfig
	// Freeze nested provider pointers as well as the backend type.
	backendSnapshot, snapshotErr := json.Marshal(org.SecretBackend)
	if snapshotErr != nil || json.Unmarshal(backendSnapshot, &initialBackend) != nil {
		writeJSON(w, 500, errorResponse{Error: "failed to load secret backend configuration"})
		return
	}
	cfg := org.Integrations
	if req.PreviewPolicy != nil && !req.PreviewPolicy.Valid() {
		writeJSON(w, 422, errorResponse{Error: "Preview hours must satisfy 1 ≤ default ≤ maximum ≤ 8760"})
		return
	}
	var slackToken, githubToken *string
	if req.Slack != nil {
		cfg.Slack.Enabled = req.Slack.Enabled
		cfg.Slack.DefaultChannel = req.Slack.DefaultChannel
		cfg.Slack.NotifyOnSuccess = req.Slack.NotifyOnSuccess
		if req.Slack.DeploymentAlertDelayMinutes != nil {
			cfg.Slack.DeploymentAlertDelayMinutes = *req.Slack.DeploymentAlertDelayMinutes
		}
		slackToken = req.Slack.BotToken
	}
	if req.GitHub != nil {
		cfg.GitHub.Enabled = req.GitHub.Enabled
		cfg.GitHub.DefaultRepository = req.GitHub.DefaultRepository
		githubToken = req.GitHub.Token
	}
	if err := validateIntegrationDestinations(cfg.Slack.DefaultChannel, cfg.GitHub.DefaultRepository); err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return
	}
	if err := validateDeploymentAlertDelay(cfg.Slack.DeploymentAlertDelayMinutes); err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return
	}
	for _, token := range []*string{slackToken, githubToken} {
		if token != nil && (strings.IndexFunc(*token, unicode.IsSpace) >= 0 || len(*token) > 4096) {
			writeJSON(w, 422, errorResponse{Error: "invalid integration token"})
			return
		}
	}
	// Read the legacy Secret once for migration and keep its version for a safe
	// conditional delete. A stored backend reference always takes precedence.
	legacy, err := loadLegacyIntegrationSecret(r.Context(), rh.kubeClient)
	if err != nil && !cfg.CredentialsMigrated {
		writeJSON(w, 503, errorResponse{Error: "failed to load legacy integration credentials"})
		return
	}
	if !cfg.CredentialsMigrated && legacy != nil {
		if cfg.Slack.CredentialRef == "" && slackToken == nil && len(legacy.Data["slackBotToken"]) > 0 {
			v := string(legacy.Data["slackBotToken"])
			slackToken = &v
		}
		if cfg.GitHub.CredentialRef == "" && githubToken == nil && len(legacy.Data["githubToken"]) > 0 {
			v := string(legacy.Data["githubToken"])
			githubToken = &v
		}
	}
	hasToken := func(ref string, token *string) bool {
		if token != nil {
			return *token != ""
		}
		return ref != ""
	}
	if cfg.Slack.Enabled && (cfg.Slack.DefaultChannel == "" || !hasToken(cfg.Slack.CredentialRef, slackToken)) {
		writeJSON(w, 422, errorResponse{Error: "enabled Slack requires a default channel and bot token"})
		return
	}
	if cfg.GitHub.Enabled && !hasToken(cfg.GitHub.CredentialRef, githubToken) {
		writeJSON(w, 422, errorResponse{Error: "enabled GitHub requires a token"})
		return
	}
	saveToken := func(provider string, token *string, ref *string) error {
		if token == nil {
			return nil
		}
		if *token == "" {
			*ref = ""
			return nil
		}
		if rh.platformCredentials == nil {
			return fmt.Errorf("integration credential storage unavailable")
		}
		nextRef := "integration-" + provider + "-" + string(uuid.NewUUID())
		if err := rh.platformCredentials.SavePlatformCredentials(r.Context(), nextRef, map[string][]byte{"token": []byte(*token)}); err != nil {
			return fmt.Errorf("failed to save integration credentials")
		}
		*ref = nextRef
		return nil
	}
	if err := saveToken("slack", slackToken, &cfg.Slack.CredentialRef); err != nil {
		writeJSON(w, 503, errorResponse{Error: "failed to save integration credentials"})
		return
	}
	if err := saveToken("github", githubToken, &cfg.GitHub.CredentialRef); err != nil {
		writeJSON(w, 503, errorResponse{Error: "failed to save integration credentials"})
		return
	}
	wroteCredentials := (slackToken != nil && *slackToken != "") || (githubToken != nil && *githubToken != "")
	err = rbac.MutateOrg(r.Context(), integrationOrgStore{rh.orgStore}, func(fresh *rbac.Org) error {
		if wroteCredentials && !reflect.DeepEqual(fresh.SecretBackend, initialBackend) {
			return fmt.Errorf("secret backend changed during credential update")
		}
		next := fresh.Integrations
		if req.PreviewPolicy != nil {
			next.PreviewPolicy = *req.PreviewPolicy
		}
		if req.Slack != nil {
			next.Slack.Enabled = req.Slack.Enabled
			next.Slack.DefaultChannel = req.Slack.DefaultChannel
			next.Slack.NotifyOnSuccess = req.Slack.NotifyOnSuccess
			if req.Slack.DeploymentAlertDelayMinutes != nil {
				next.Slack.DeploymentAlertDelayMinutes = *req.Slack.DeploymentAlertDelayMinutes
			}
			if req.Slack.BotToken != nil {
				next.Slack.CredentialRef = cfg.Slack.CredentialRef
			}
		}
		if req.GitHub != nil {
			next.GitHub.Enabled = req.GitHub.Enabled
			next.GitHub.DefaultRepository = req.GitHub.DefaultRepository
			if req.GitHub.Token != nil {
				next.GitHub.CredentialRef = cfg.GitHub.CredentialRef
			}
		}
		// A concurrent token rotation/clear wins over our legacy migration.
		if !fresh.Integrations.CredentialsMigrated {
			if next.Slack.CredentialRef == "" && (req.Slack == nil || req.Slack.BotToken == nil) {
				next.Slack.CredentialRef = cfg.Slack.CredentialRef
			}
			if next.GitHub.CredentialRef == "" && (req.GitHub == nil || req.GitHub.Token == nil) {
				next.GitHub.CredentialRef = cfg.GitHub.CredentialRef
			}
		}
		if next.Slack.Enabled && (next.Slack.DefaultChannel == "" || next.Slack.CredentialRef == "") {
			return fmt.Errorf("integration settings changed; reload and retry")
		}
		if next.GitHub.Enabled && next.GitHub.CredentialRef == "" {
			return fmt.Errorf("integration settings changed; reload and retry")
		}
		next.CredentialsMigrated = true
		fresh.Integrations = next
		cfg = next
		return nil
	})
	if err != nil {
		writeJSON(w, 500, errorResponse{Error: "failed to save org integrations"})
		return
	}
	// Only remove the legacy plaintext Secret after both providers' references
	// have been durably saved. A concurrent mutation prevents this deletion.
	if legacy != nil {
		if err := deleteLegacyIntegrationSecret(r.Context(), rh.kubeClient, legacy); err != nil {
			slog.Warn("legacy integration credential cleanup pending")
		}
	}
	writeJSON(w, 200, integrationDTO(cfg, nil))
}

var slackChannelPattern = regexp.MustCompile(`^[CG][A-Z0-9]{2,}$`)
var githubRepositoryPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+$`)

func validateIntegrationDestinations(channel, repository string) error {
	if channel != "" && (len(channel) > 128 || !slackChannelPattern.MatchString(channel)) {
		return fmt.Errorf("Slack channel must be a channel ID (for example C0123456789)")
	}
	if repository != "" && (len(repository) > 200 || !githubRepositoryPattern.MatchString(repository) || strings.HasSuffix(repository, "/.") || strings.HasSuffix(repository, "/..")) {
		return fmt.Errorf("GitHub repository must be owner/repository")
	}
	return nil
}

// Integration-only changes bypass GitOps and chart validation; they never affect deployments.
func (ah *appHandler) updateAppIntegrations(w http.ResponseWriter, r *http.Request, app *domain.App, req updateAppRequest) bool {
	channel, repo := app.Spec.SlackChannel, app.Spec.GitHubRepository
	if req.SlackChannel != nil {
		channel = *req.SlackChannel
	}
	if req.GitHubRepository != nil {
		repo = *req.GitHubRepository
	}
	if err := validateIntegrationDestinations(channel, repo); err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return true
	}
	if req.DeploymentAlertDelayMinutes != nil {
		if err := validateDeploymentAlertDelay(*req.DeploymentAlertDelayMinutes); err != nil {
			writeJSON(w, 422, errorResponse{Error: err.Error()})
			return true
		}
		app.Spec.DeploymentAlertDelayMinutes = *req.DeploymentAlertDelayMinutes
	}
	app.Spec.SlackChannel, app.Spec.GitHubRepository = channel, repo
	if req.SlackChannel == nil && req.GitHubRepository == nil && req.DeploymentAlertDelayMinutes == nil {
		return false
	}
	req.SlackChannel, req.GitHubRepository = nil, nil
	req.DeploymentAlertDelayMinutes = nil
	if !reflect.DeepEqual(req, updateAppRequest{}) {
		return false
	}
	if err := ah.appStore.SaveApp(r.Context(), app.ProjectName, app); err != nil {
		writeJSON(w, 500, errorResponse{Error: "failed to save app integrations"})
		return true
	}
	envs, err := ah.appStore.ListAppEnvironments(r.Context(), app.ProjectName, app.Name)
	if err != nil {
		writeJSON(w, 500, errorResponse{Error: "failed to list app environments"})
		return true
	}
	writeJSON(w, 200, updateAppResponse{App: appToDetailDTO(app, envs)})
	return true
}

// Zero restores inheritance; configured delays use whole minutes up to one day.
func validateDeploymentAlertDelay(minutes int) error {
	if minutes < 0 || minutes > 1440 {
		return fmt.Errorf("deployment alert delay must be 1–1440 minutes, or 0 to use the default")
	}
	return nil
}
