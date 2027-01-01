package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
)

type notificationTransport func(*http.Request) (*http.Response, error)

func (f notificationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func notificationResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestSlackNotificationDestinationsAndFailures(t *testing.T) {
	for _, tc := range []struct {
		name, override, body string
		wantErr              bool
	}{{"default", "", `{"ok":true}`, false}, {"override", "COTHER", `{"ok":true}`, false}, {"API rejection", "", `{"ok":false,"error":"secret-provider-body"}`, true}, {"invalid JSON", "", `secret-provider-body`, true}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := rbac.OrgIntegrations{Slack: rbac.SlackIntegration{Enabled: true, DefaultChannel: "CDEFAULT"}}
			app := &domain.App{ProjectName: "p", Name: "a", Spec: domain.AppSpec{SlackChannel: tc.override}}
			calls := 0
			client := &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != "https://slack.com/api/chat.postMessage" || req.Header.Get("Authorization") != "Bearer private-token" {
					t.Fatal("wrong provider request")
				}
				var body map[string]any
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				want := "CDEFAULT"
				if tc.override != "" {
					want = tc.override
				}
				if body["channel"] != want || body["mrkdwn"] != false || body["parse"] != "none" {
					t.Fatalf("unsafe or wrong payload: %v", body)
				}
				return notificationResponse(200, tc.body), nil
			})}
			err := deliverCDProviders(context.Background(), client, cfg, map[string][]byte{"slackBotToken": []byte("private-token")}, app, cdNotification{Kind: "failure", Message: "needs attention"})
			if (err != nil) != tc.wantErr || calls != 1 {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
			if err != nil && (strings.Contains(err.Error(), "private-token") || strings.Contains(err.Error(), "secret-provider-body")) {
				t.Fatal("secret leaked in error")
			}
		})
	}
}

func TestSlackNotificationPolicy(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		for _, success := range []bool{false, true} {
			for _, kind := range []string{"configuration-requested", "failure", "recovery", "success", "promotion", "image-build", "preview-published", "preview-deleted"} {
				want := enabled && (kind == "preview-deleted" || kind == "configuration-requested" || kind == "failure" || kind == "recovery" || (success && kind == "success"))
				if got := shouldNotifySlack(rbac.SlackIntegration{Enabled: enabled, NotifyOnSuccess: success}, cdNotification{Kind: kind, Removal: &previewRemoval{}}); got != want {
					t.Fatalf("enabled=%v success=%v kind=%s", enabled, success, kind)
				}
			}
		}
	}
}

func TestNotificationRetryAfterPreserved(t *testing.T) {
	for _, tc := range []struct {
		name     string
		headers  []string
		statuses []int
		delay    time.Duration
	}{{"first response", []string{"120"}, []int{429}, 120 * time.Second}, {"final retry", []string{"0", "90"}, []int{429, 429}, 90 * time.Second}, {"server retry", []string{"0", "30"}, []int{503, 503}, 30 * time.Second}} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: notificationTransport(func(*http.Request) (*http.Response, error) {
				index := calls
				calls++
				if index >= len(tc.headers) {
					t.Fatal("extra retry")
				}
				resp := notificationResponse(tc.statuses[index], "private-provider-response")
				resp.Header.Set("Retry-After", tc.headers[index])
				return resp, nil
			})}
			err := deliverCDProviders(context.Background(), client, rbac.OrgIntegrations{Slack: rbac.SlackIntegration{Enabled: true, DefaultChannel: "CDEFAULT"}}, map[string][]byte{"slackBotToken": []byte("private-token")}, &domain.App{}, cdNotification{Kind: "failure"})
			var retry *notificationRetryError
			if !errors.As(err, &retry) || retry.after != tc.delay || calls != len(tc.headers) {
				t.Fatalf("err=%v retry=%v calls=%d", err, retry, calls)
			}
		})
	}
}

func TestNotificationRedirectDoesNotLeakCredentials(t *testing.T) {
	state := &cdNotificationState{}
	client := state.httpClient()
	calls := 0
	client.Transport = notificationTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "slack.com" {
			t.Fatal("followed credential-bearing redirect")
		}
		resp := notificationResponse(http.StatusTemporaryRedirect, "")
		resp.Header.Set("Location", "https://slack.com/attacker")
		return resp, nil
	})
	_, err := postNotification(context.Background(), client, "https://slack.com/api/chat.postMessage", "private-token", map[string]string{"text": "test"})
	if err == nil || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestGitHubPreviewCommentOwnershipAndUpsert(t *testing.T) {
	marker := "<!-- suparship-preview:p/a/pr-1 -->"
	wantBody := marker + "\n### 🔄 Deployment update\n\n**Suparship** · `p/a` · `pr-1`\n\n`current`"
	for _, tc := range []struct{ name, comments, wantMethod, wantPath string }{
		{"create", "[]", "POST", "/repos/org/repo/issues/7/comments"},
		{"update owned", `[{"id":10,"body":"` + marker + `\nold","user":{"id":42}}]`, "PATCH", "/repos/org/repo/issues/comments/10"},
		{"ignore forged", `[{"id":20,"body":"` + marker + `\nold","user":{"id":99}}]`, "POST", "/repos/org/repo/issues/7/comments"},
		{"forged before owned", `[{"id":20,"body":"` + marker + `\nold","user":{"id":99}},{"id":10,"body":"` + marker + `\nold","user":{"id":42}}]`, "PATCH", "/repos/org/repo/issues/comments/10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			client := &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "api.github.com" || req.Header.Get("Authorization") != "Bearer private-token" {
					t.Fatal("wrong GitHub request")
				}
				if req.URL.Path == "/user" {
					return notificationResponse(200, `{"id":42}`), nil
				}
				if req.Method == "GET" {
					return notificationResponse(200, tc.comments), nil
				}
				writes++
				if req.Method != tc.wantMethod || req.URL.Path != tc.wantPath {
					t.Fatalf("wrong mutation: %s %s", req.Method, req.URL.Path)
				}
				var body map[string]string
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if body["body"] != wantBody {
					t.Fatalf("body=%s", body["body"])
				}
				return notificationResponse(200, `{}`), nil
			})}
			err := upsertPreviewComment(context.Background(), client, "org/repo", "private-token", &domain.App{ProjectName: "p", Name: "a"}, cdNotification{Environment: "pr-1", PullRequest: 7, Message: "current"})
			if err != nil || writes != 1 {
				t.Fatalf("err=%v writes=%d", err, writes)
			}
		})
	}
	t.Run("unchanged owned comment", func(t *testing.T) {
		comments, _ := json.Marshal([]any{map[string]any{"id": 10, "body": wantBody, "user": map[string]int{"id": 42}}})
		client := &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
			if req.Method != "GET" {
				t.Fatal("unchanged comment was written")
			}
			if req.URL.Path == "/user" {
				return notificationResponse(200, `{"id":42}`), nil
			}
			return notificationResponse(200, string(comments)), nil
		})}
		if err := upsertPreviewComment(context.Background(), client, "org/repo", "token", &domain.App{ProjectName: "p", Name: "a"}, cdNotification{Environment: "pr-1", PullRequest: 7, Message: "current"}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestGitHubNotificationRepositoryInheritance(t *testing.T) {
	for _, override := range []string{"", "custom/repository"} {
		t.Run(override, func(t *testing.T) {
			want := "default/repository"
			if override != "" {
				want = override
			}
			writes := 0
			client := &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/user" {
					return notificationResponse(200, `{"id":42}`), nil
				}
				if req.URL.Path != "/repos/"+want+"/issues/7/comments" {
					t.Fatalf("wrong repository destination: %s", req.URL.Path)
				}
				if req.Method == http.MethodGet {
					return notificationResponse(200, `[]`), nil
				}
				writes++
				return notificationResponse(201, `{}`), nil
			})}
			cfg := rbac.OrgIntegrations{GitHub: rbac.GitHubIntegration{Enabled: true, DefaultRepository: "default/repository"}}
			app := &domain.App{ProjectName: "p", Name: "a", Spec: domain.AppSpec{GitHubRepository: override}}
			event := cdNotification{Kind: "preview-status", Environment: "pr-1", PullRequest: 7}
			if err := deliverCDProviders(context.Background(), client, cfg, map[string][]byte{"githubToken": []byte("token")}, app, event); err != nil {
				t.Fatal(err)
			}
			if writes != 1 {
				t.Fatalf("writes=%d", writes)
			}
		})
	}
}

func TestSlackTargetProject(t *testing.T) {
	app := &domain.App{ProjectName: "voiceai", Name: "old"}
	if notificationAppLabel(app) != "voiceai/old" {
		t.Fatal("classic label changed")
	}
	app.TargetProject = "telephony"
	raw, err := json.Marshal(slackPayload(app, cdNotification{Environment: "staging"}, "channel"))
	if err != nil || strings.Contains(string(raw), "voiceai/old") || !strings.Contains(string(raw), "telephony") {
		t.Fatalf("payload %s, %v", raw, err)
	}
}

func TestRecreatedPreviewComment(t *testing.T) {
	app := &domain.App{ProjectName: "p", Name: "a"}
	first := time.Unix(100, 0).UTC()
	second := first.Add(time.Hour)
	event := cdNotification{Environment: "pr-1", PullRequest: 7, Kind: "preview-published", PreviewCreatedAt: &first}
	key := notificationKey(app, event)
	comments := "[]"
	var writes []string
	client := &http.Client{Transport: notificationTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/user" {
			return notificationResponse(200, `{"id":42}`), nil
		}
		if req.Method == "GET" {
			return notificationResponse(200, comments), nil
		}
		writes = append(writes, req.Method)
		var body map[string]string
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(body["body"], "Preview created "+event.PreviewCreatedAt.Format(time.RFC1123)) {
			t.Fatal(body)
		}
		data, _ := json.Marshal(body["body"])
		comments = `[{"id":1,"user":{"id":42},"body":` + string(data) + `}]`
		return notificationResponse(200, "{}"), nil
	})}
	for i, kind := range []string{"preview-published", "preview-warning", "preview-extended", "preview-published", "preview-status"} {
		event.Kind = kind
		if i == 3 {
			event.PreviewCreatedAt = &second
			if key == notificationKey(app, event) {
				t.Fatal("reused lease key")
			}
		}
		if err := upsertPreviewComment(context.Background(), client, "org/repo", "token", app, event); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(writes, ",") != "POST,PATCH,PATCH,POST,PATCH" {
		t.Fatal(writes)
	}
}

func TestRichPreviewNotifications(t *testing.T) {
	const endpoint = "https://pr-6269-crm-v2-web.preview.example.org"
	app := notificationApp(&domain.App{TargetProject: "crm-v2"}, "org/crm")
	e := cdNotification{Kind: "preview-status", PullRequest: 6269, Environment: "pr-6269", Message: "Deployment is healthy.\nServices: web, worker\nExpires: tomorrow\n@everyone ` [spoof](javascript:bad)", URLs: []string{endpoint, endpoint, "javascript:bad", "https://user:secret@example.org", "https://example.org/>[spoof]"}}
	body := githubNotification(app, e)
	for _, want := range []string{"### ✅ Preview ready", "**Services** `web, worker`", "**Expires**", "[Open preview · pr-6269-crm-v2-web.preview.example.org](<" + endpoint + ">)", "`@everyone ' [spoof](javascript:bad)`"} {
		if !strings.Contains(body, want) {
			t.Fatal(body)
		}
	}
	if strings.Count(body, "🔗") != 1 || strings.Contains(body, "secret") {
		t.Fatal(body)
	}
	payload := slackPayload(app, e, "C1")
	blocks, _ := json.Marshal(payload["blocks"])
	for _, want := range []string{"✅ Preview ready", "https://github.com/org/crm/pull/6269", "Open preview", endpoint} {
		if !strings.Contains(string(blocks), want) {
			t.Fatal(string(blocks))
		}
	}
	if strings.Contains(string(blocks), "secret") || len(notificationLinks(e)) != 1 {
		t.Fatal(string(blocks))
	}
}
