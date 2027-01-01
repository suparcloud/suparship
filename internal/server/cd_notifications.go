package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
)

// Notification delivery uses a bounded durable outbox. Provider outages never
// change deployment results; observations and delivery progress survive restarts.
type previewPullRequestKey struct{}

type cdNotification struct {
	ObservedAt *time.Time              `json:",omitempty"`
	Timeline   *domain.PreviewTimeline `json:",omitempty"`
	Removal    *previewRemoval         `json:",omitempty"`

	PreviewCreatedAt                *time.Time `json:",omitempty"`
	Kind, Environment, Tag, Message string
	SlackDetail                     string `json:",omitempty"`
	ContextID                       string
	Actor                           string
	SummaryOnly                     bool
	PullRequest                     int
	URLs                            []string
}

type cdNotificationState struct {
	mu     sync.Mutex
	slots  chan struct{}
	pumpMu sync.Mutex
	client *http.Client // injectable transport for tests; production destinations remain fixed
}

func (s *cdNotificationState) httpClient() *http.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		s.client = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return s.client
}

// notifyCD persists the event before handing off to a bounded delivery worker.
func (ah *appHandler) notifyCD(ctx context.Context, app *domain.App, event cdNotification) {
	if app == nil || ah.orgProvider == nil || ah.kubeClient == nil {
		return
	}
	if event.Actor == "" {
		event.Actor = notificationActor(ctx)
	}
	// Persist before acquiring a worker slot; bursts stay in the outbox.
	enqueueCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	err := ah.enqueueCD(enqueueCtx, app, event)
	cancel()
	if err != nil {
		slog.Warn("CD notification could not be queued", "project", app.ProjectName, "app", app.Name)
		return
	}
	s := &ah.cdNotifications
	s.mu.Lock()
	if s.slots == nil {
		s.slots = make(chan struct{}, 1)
	}
	slots := s.slots
	s.mu.Unlock()
	select {
	case slots <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-slots }()
		deliveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 40*time.Second)
		defer cancel()
		ah.flushCDOutbox(deliveryCtx)
	}()
}

func deliverCDProviders(ctx context.Context, client *http.Client, cfg rbac.OrgIntegrations, creds map[string][]byte, app *domain.App, event cdNotification) error {
	app = notificationApp(app, cfg.GitHub.DefaultRepository)
	var failed []error
	if shouldNotifySlack(cfg.Slack, event) {
		channel := app.Spec.SlackChannel
		if channel == "" {
			channel = cfg.Slack.DefaultChannel
		}
		if channel != "" && len(creds["slackBotToken"]) > 0 {
			_, err := sendSlackMessage(ctx, client, string(creds["slackBotToken"]), "chat.postMessage", slackPayload(app, event, channel))
			if err != nil {
				failed = append(failed, err)
			}
		}
	}
	if cfg.GitHub.Enabled && event.PullRequest > 0 {
		repository := app.Spec.GitHubRepository
		if repository != "" && len(creds["githubToken"]) > 0 {
			if validateIntegrationDestinations("", repository) != nil {
				failed = append(failed, fmt.Errorf("invalid GitHub repository"))
			} else {
				if err := upsertPreviewComment(ctx, client, repository, string(creds["githubToken"]), app, event); err != nil {
					failed = append(failed, err)
				}
			}
		}
	}
	if len(failed) > 0 {
		return errors.Join(failed...)
	}
	return nil
}

func shouldNotifySlack(cfg rbac.SlackIntegration, event cdNotification) bool {
	return cfg.Enabled && (event.Kind == "preview-deleted" && event.Removal != nil && cfg.NotifyOnSuccess || event.Kind == "preview-warning" || (event.SummaryOnly && event.Kind == "success") || event.Kind == "configuration-requested" || event.Kind == "failure" || event.Kind == "recovery" || (cfg.NotifyOnSuccess && event.Kind == "success"))
}

func postNotification(ctx context.Context, client *http.Client, endpoint, token string, payload any) ([]byte, error) {
	return notificationRequest(ctx, client, http.MethodPost, endpoint, token, payload)
}

// Retry explicit throttling and transient server errors only. Ambiguous network
// errors are left to the durable outbox, which records each provider separately.
func notificationRequest(ctx context.Context, client *http.Client, method, endpoint, token string, payload any) ([]byte, error) {
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
	}
	if err != nil {
		return nil, fmt.Errorf("encode notification")
	}
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("create notification request")
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		if req.URL.Host == "api.github.com" {
			req.Header.Set("Accept", "application/vnd.github+json")
			req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("notification transport failed")
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			delay := time.Second
			if value := resp.Header.Get("Retry-After"); value != "" {
				if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
					delay = time.Duration(seconds) * time.Second
				} else if until, err := http.ParseTime(value); err == nil {
					delay = time.Until(until)
				}
			}
			if delay > 5*time.Second || attempt > 0 {
				return nil, &notificationRetryError{after: delay}
			}
			if err := waitNotification(ctx, delay); err != nil {
				return nil, err
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("notification HTTP status %d", resp.StatusCode)
		}
		if readErr != nil {
			return nil, fmt.Errorf("read notification response")
		}
		return data, nil
	}
	return nil, fmt.Errorf("notification retries exhausted")
}

type notificationRetryError struct{ after time.Duration }

func (e *notificationRetryError) Error() string { return "notification rate limited" }

func waitNotification(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(max(delay, 0))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// The marker survives server restarts, so updates edit one comment per preview.
// Requests use only fixed GitHub API destinations and validated repository names.
func upsertPreviewComment(ctx context.Context, client *http.Client, repository, token string, app *domain.App, event cdNotification) error {
	marker := fmt.Sprintf("<!-- suparship-preview:%s/%s/%s -->", app.ProjectName, app.Name, event.Environment)
	if created := event.PreviewCreatedAt; created != nil {
		// Recreating a preview on the same PR starts a new timeline entry.
		marker = fmt.Sprintf("<!-- suparship-preview:%s/%s/%s/%s -->", app.ProjectName, app.Name, event.Environment, created.UTC().Format(time.RFC3339Nano))
	} else if event.Kind == "preview-warning" {
		marker = fmt.Sprintf("<!-- suparship-warning:%s/%s/%s/%s -->", app.ProjectName, app.Name, event.Environment, event.ContextID)
	}
	if event.Kind == "preview-deleted" {
		event.URLs = nil
		archived := event
		archived.Removal = nil
		archived.Message = "Preview removed. Links are no longer available."
		if err := writePreviewComment(ctx, client, repository, token, event.PullRequest, marker, githubNotification(app, archived), false); err != nil {
			return err
		}
		marker = strings.Replace(marker, "suparship-preview:", "suparship-removed:", 1)
		event.Timeline = nil
		event.Message = ""
	}
	return writePreviewComment(ctx, client, repository, token, event.PullRequest, marker, githubNotification(app, event), true)
}

func writePreviewComment(ctx context.Context, client *http.Client, repository, token string, pr int, marker, text string, create bool) error {
	body := marker + "\n" + text
	// A public marker alone is not proof of ownership: PR participants can copy
	// it. Only update comments belonging to the configured integration account.
	identityJSON, err := notificationRequest(ctx, client, http.MethodGet, "https://api.github.com/user", token, nil)
	if err != nil {
		return err
	}
	var identity struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal(identityJSON, &identity) != nil || identity.ID <= 0 {
		return fmt.Errorf("invalid GitHub integration identity")
	}
	endpoint := fmt.Sprintf("https://api.github.com/repos/%s/issues/%d/comments", repository, pr)
	for page := 1; page <= 10; page++ {
		data, err := notificationRequest(ctx, client, http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", endpoint, page), token, nil)
		if err != nil {
			return err
		}
		var comments []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
			User struct {
				ID int64 `json:"id"`
			} `json:"user"`
		}
		if err := json.Unmarshal(data, &comments); err != nil {
			return fmt.Errorf("invalid GitHub comment response")
		}
		for _, comment := range comments {
			if comment.User.ID == identity.ID && strings.HasPrefix(comment.Body, marker+"\n") {
				if comment.Body == body {
					return nil
				}
				_, err := notificationRequest(ctx, client, http.MethodPatch, fmt.Sprintf("https://api.github.com/repos/%s/issues/comments/%d", repository, comment.ID), token, map[string]string{"body": body})
				return err
			}
		}
		if len(comments) < 100 {
			if !create {
				return nil
			}
			_, err := postNotification(ctx, client, endpoint, token, map[string]string{"body": body})
			return err
		}
	}
	return fmt.Errorf("GitHub comment lookup limit reached")
}
