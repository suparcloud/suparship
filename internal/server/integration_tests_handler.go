package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Tests use saved destinations and credentials, never client-supplied tokens or URLs.
// They run synchronously, separately from deployment notifications and the outbox.
func (rh *rbacHandler) handleTestIntegration(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider    string `json:"provider"`
		PullRequest int    `json:"pullRequest,omitempty"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeJSON(w, 400, errorResponse{Error: "invalid request body"})
		return
	}
	appName, project := r.PathValue("app"), r.PathValue("project")
	if req.Provider != "slack" && req.Provider != "github" || req.Provider == "github" && (appName == "" || req.PullRequest <= 0) {
		writeJSON(w, 422, errorResponse{Error: "choose Slack, or GitHub with an app and a positive pull request number"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	org, err := rh.orgStore.GetOrg(ctx)
	if err != nil || org == nil {
		writeJSON(w, 503, errorResponse{Error: "failed to load organization integrations"})
		return
	}
	cfg := org.Integrations
	channel, repository := cfg.Slack.DefaultChannel, cfg.GitHub.DefaultRepository
	label := "organization"
	if appName != "" {
		app, err := rh.appHandler.appStore.GetApp(ctx, project, appName)
		if err != nil {
			writeJSON(w, 404, errorResponse{Error: "app not found"})
			return
		}
		if app.Spec.SlackChannel != "" {
			channel = app.Spec.SlackChannel
		}
		if app.Spec.GitHubRepository != "" {
			repository = app.Spec.GitHubRepository
		}
		label = notificationAppLabel(app)
	}
	key, destination := "slackBotToken", channel
	if req.Provider == "github" {
		key, destination = "githubToken", repository
	}
	if destination == "" {
		writeJSON(w, 422, errorResponse{Error: "save a destination for this integration before testing"})
		return
	}
	if req.Provider == "slack" {
		err = validateIntegrationDestinations(channel, "")
	} else {
		err = validateIntegrationDestinations("", repository)
	}
	if err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return
	}
	token, err := loadIntegrationCredential(ctx, rh.kubeClient, rh.platformCredentials, cfg, key)
	if err != nil {
		writeJSON(w, 503, errorResponse{Error: "integration credentials unavailable; check the organization secrets backend"})
		return
	}
	if len(token) == 0 {
		writeJSON(w, 422, errorResponse{Error: "save an organization integration token before testing"})
		return
	}
	client := rh.integrationTests.httpClient()
	message := ""
	if req.Provider == "slack" {
		body, sendErr := postNotification(ctx, client, "https://slack.com/api/chat.postMessage", string(token), map[string]any{
			"channel": channel, "text": "Suparship integration test: " + label + ". Slack communication is working.",
			"mrkdwn": false, "parse": "none", "unfurl_links": false, "unfurl_media": false,
		})
		var reply struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if sendErr != nil || json.Unmarshal(body, &reply) != nil || !reply.OK {
			detail := "Slack test failed. Check the saved token, chat:write permission, and bot membership in the channel."
			// Only expose known codes, never arbitrary provider response text.
			switch reply.Error {
			case "channel_not_found", "not_in_channel", "missing_scope", "invalid_auth", "token_revoked", "is_archived", "ratelimited":
				detail += " Slack error: " + reply.Error + "."
			}
			writeJSON(w, 502, errorResponse{Error: detail})
			return
		}
		message = "Test message sent to Slack channel " + channel + "."
	} else {
		// Require an actual PR; issue comments share the same GitHub write endpoint.
		endpoint := fmt.Sprintf("https://api.github.com/repos/%s/pulls/%d", repository, req.PullRequest)
		if _, err := notificationRequest(ctx, client, http.MethodGet, endpoint, string(token), nil); err != nil {
			writeJSON(w, 502, errorResponse{Error: "Cannot access this pull request. Check its number, the saved repository, and token repository access."})
			return
		}
		endpoint = fmt.Sprintf("https://api.github.com/repos/%s/issues/%d/comments", repository, req.PullRequest)
		_, err := postNotification(ctx, client, endpoint, string(token), map[string]string{"body": "Suparship PR comment permission test: write access confirmed."})
		if err != nil {
			writeJSON(w, 502, errorResponse{Error: "GitHub comment test failed. Grant the token Pull requests: write access to this repository and check that the PR conversation is unlocked."})
			return
		}
		message = fmt.Sprintf("Test comment posted to %s#%d. PR comment write access confirmed.", repository, req.PullRequest)
	}
	writeJSON(w, 200, map[string]string{"message": message})
}
