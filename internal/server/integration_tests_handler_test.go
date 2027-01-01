package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/secrets"
	"github.com/suparcloud/suparship/internal/session"
)

func TestIntegrationTestEndpoints(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, user, override, response string
		status, calls                              int
	}{
		{"organization Slack", "/org/integrations/test", `{"provider":"slack"}`, "alice", "", `{"ok":true}`, 200, 1},
		{"app Slack inherited", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"slack"}`, "alice", "", `{"ok":true}`, 200, 1},
		{"app Slack override", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"slack"}`, "alice", "COVERRIDE", `{"ok":true}`, 200, 1},
		{"Slack rejected", "/org/integrations/test", `{"provider":"slack"}`, "alice", "", `{"ok":false,"error":"not_in_channel"}`, 502, 1},
		{"Slack malformed response", "/org/integrations/test", `{"provider":"slack"}`, "alice", "", `private-token`, 502, 1},
		{"GitHub write", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"github","pullRequest":23}`, "alice", "", `{}`, 200, 2},
		{"GitHub override", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"github","pullRequest":23}`, "alice", "override/repo", `{}`, 200, 2},
		{"GitHub denied", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"github","pullRequest":23}`, "alice", "", `denied`, 502, 2},
		{"PR inaccessible", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"github","pullRequest":23}`, "alice", "", `missing-pr`, 502, 1},
		{"missing token", "/org/integrations/test", `{"provider":"slack"}`, "alice", "", ``, 422, 0},
		{"missing destination", "/org/integrations/test", `{"provider":"slack"}`, "alice", "", ``, 422, 0},
		{"backend unavailable", "/org/integrations/test", `{"provider":"slack"}`, "alice", "", ``, 503, 0},
		{"missing PR", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"github"}`, "alice", "", ``, 422, 0},
		{"org GitHub rejected", "/org/integrations/test", `{"provider":"github","pullRequest":23}`, "alice", "", ``, 422, 0},
		{"destination injection", "/org/integrations/test", `{"provider":"slack","channel":"COTHER"}`, "alice", "", ``, 400, 0},
		{"trailing JSON", "/org/integrations/test", `{"provider":"slack"}{}`, "alice", "", ``, 400, 0},
		{"org anonymous", "/org/integrations/test", `{"provider":"slack"}`, "", "", ``, 401, 0},
		{"org developer", "/org/integrations/test", `{"provider":"slack"}`, "bob", "", ``, 403, 0},
		{"app anonymous", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"slack"}`, "", "", ``, 401, 0},
		{"app developer", "/projects/my-project/apps/my-app/integrations/test", `{"provider":"slack"}`, "bob", "", ``, 403, 0},
		{"missing app", "/projects/my-project/apps/missing/integrations/test", `{"provider":"slack"}`, "alice", "", ``, 404, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			org := testRBACOrg()
			org.Integrations.Slack.DefaultChannel = "CDEFAULT"
			org.Integrations.Slack.CredentialRef = "slack"
			org.Integrations.GitHub.DefaultRepository = "default/repo"
			org.Integrations.GitHub.CredentialRef = "github"
			if tc.name == "missing token" {
				org.Integrations.Slack.CredentialRef = ""
				org.Integrations.CredentialsMigrated = true
			}
			if tc.name == "missing destination" {
				org.Integrations.Slack.DefaultChannel = ""
			}
			if tc.name == "backend unavailable" {
				org.Integrations.Slack.CredentialRef = "not-stored"
			}
			credentials := secrets.NewPlatformCredentialStore(secrets.NewMemVaultStore())
			for _, ref := range []string{"slack", "github"} {
				if err := credentials.SavePlatformCredentials(context.Background(), ref, map[string][]byte{"token": []byte("private-token")}); err != nil {
					t.Fatal(err)
				}
			}
			store := newMemAppStore()
			store.apps["my-project"] = make(map[string]*domain.App)
			app := pinnedComponentApp("my-project")
			if strings.Contains(tc.override, "/") {
				app.Spec.GitHubRepository = tc.override
			} else {
				app.Spec.SlackChannel = tc.override
			}
			if err := store.SaveApp(context.Background(), "my-project", app); err != nil {
				t.Fatal(err)
			}
			auth := &authHandler{sessions: session.NewStore(time.Hour)}
			rh := &rbacHandler{auth: auth, orgStore: &staticOrgProvider{org: org}, platformCredentials: credentials, appHandler: newAppHandler(store, nil, nil, nil)}
			calls := 0
			rh.integrationTests.client = &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Header.Get("Authorization") != "Bearer private-token" {
					t.Fatal("missing credential")
				}
				if r.URL.Host == "slack.com" {
					var payload map[string]any
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Fatal(err)
					}
					want := "CDEFAULT"
					if tc.override != "" {
						want = tc.override
					}
					if payload["channel"] != want || payload["mrkdwn"] != false {
						t.Fatalf("payload = %v", payload)
					}
					return notificationResponse(200, tc.response), nil
				}
				repo := "default/repo"
				if tc.override != "" {
					repo = tc.override
				}
				if calls == 1 {
					if r.Method != "GET" || r.URL.String() != "https://api.github.com/repos/"+repo+"/pulls/23" {
						t.Fatalf("wrong PR lookup: %s", r.URL)
					}
					if tc.response == "missing-pr" {
						return notificationResponse(404, "private-token"), nil
					}
					return notificationResponse(200, `{}`), nil
				}
				if r.Method != "POST" || r.URL.String() != "https://api.github.com/repos/"+repo+"/issues/23/comments" {
					t.Fatalf("wrong comment request: %s", r.URL)
				}
				if tc.response == "denied" {
					return notificationResponse(403, "private-token"), nil
				}
				return notificationResponse(201, `{}`), nil
			})}
			mux := http.NewServeMux()
			rh.registerRoutes(mux)
			req := httptest.NewRequest("POST", "/api/v1"+tc.path, strings.NewReader(tc.body))
			if tc.user != "" {
				role := "developer"
				if tc.user == "alice" {
					role = "org_admin"
				}
				req.AddCookie(sessionCookieFor(auth, tc.user, role))
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.status || calls != tc.calls {
				t.Fatalf("status=%d calls=%d body=%s", rec.Code, calls, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "private-token") {
				t.Fatal("credential exposed")
			}
		})
	}
}
