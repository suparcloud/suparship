package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/suparcloud/suparship/internal/gitops"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/session"
	"k8s.io/client-go/kubernetes/fake"
)

func reviewHandler(t *testing.T) (*http.ServeMux, *authHandler, *changeRequestHandler) {
	t.Helper()
	ah := &authHandler{sessions: session.NewStore(time.Hour)}
	org := &staticOrgProvider{org: testRBACOrg()}
	apps := newMemAppStore()
	apps.addApp(&domain.App{Name: "api", ProjectName: "demo"})
	scope := changerequest.Scope{Project: "demo", App: "api", Environment: "prod", ValuesPath: "gitops-output/envs/prod/demo/api/values.yaml", ArgoApplication: "api-prod"}
	s := changerequest.New(changerequest.Config{Repository: "org/gitops", InstallationID: 2, Scopes: []changerequest.Scope{scope}}, &changerequest.Store{Client: fake.NewSimpleClientset()}, apps, rbac.NewOrgAuthorizer(org))
	rh := &rbacHandler{auth: ah, orgStore: org, appHandler: newAppHandler(apps, nil, nil, nil), reviewWake: make(chan struct{}, 1)}
	h := &changeRequestHandler{service: s, rbac: rh}
	mux := http.NewServeMux()
	h.register(mux)
	return mux, ah, h
}
func TestChangeReviewRoutesAuthorizeBeforeMutation(t *testing.T) {
	mux, auth, h := reviewHandler(t)
	h.service.Config.RequireApproval = true
	base := "/api/v1/projects/demo/apps/api/environments/prod/change-requests"
	for _, tc := range []struct {
		user, method, path, body string
		want                     int
	}{{"", "GET", base, "", 401}, {"carol", "GET", base, "", 200}, {"carol", "POST", base, `{"title":"scale","patch":{"replicaCount":3}}`, 403}, {"bob", "POST", base, `{"title":"scale","patch":{"replicaCount":3}}`, 403}, {"alice", "POST", base, `{"title":"scale","patch":{"image":{"tag":"x"}}}`, 409}, {"alice", "GET", "/api/v1/projects/demo/apps/api/environments/staging/change-requests", "", 404}} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		if tc.user != "" {
			req.AddCookie(sessionCookieFor(auth, tc.user, ""))
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("%s %s: %d %s", tc.user, tc.method, rec.Code, rec.Body.String())
		}
	}
	list, _ := h.service.Store.List(context.Background())
	if len(list) != 0 {
		t.Fatal("unauthorized request persisted")
	}
}
func TestReviewRequestCannotCrossAppScope(t *testing.T) {
	mux, auth, h := reviewHandler(t)
	r := &changerequest.Request{ID: "test", Scope: changerequest.Scope{Project: "demo", App: "another", Environment: "prod"}, State: "open"}
	if e := h.service.Store.Save(context.Background(), r); e != nil {
		t.Fatal(e)
	}
	req := httptest.NewRequest("GET", "/api/v1/projects/demo/apps/api/environments/prod/change-requests/test", nil)
	req.AddCookie(sessionCookieFor(auth, "alice", ""))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatal(rec.Code)
	}
}
func TestReviewWebhookAuthenticatesAndCoalesces(t *testing.T) {
	mux, _, h := reviewHandler(t)
	file := filepath.Join(t.TempDir(), "secret")
	if e := os.WriteFile(file, []byte("webhook-key"), 0600); e != nil {
		t.Fatal(e)
	}
	h.service.Config.WebhookSecretFile = file
	payload := []byte(`{"repository":{"full_name":"org/gitops"},"installation":{"id":2}}`)
	mac := hmac.New(sha256.New, []byte("webhook-key"))
	_, _ = mac.Write(payload)
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	for _, sig := range []string{"invalid", signature, signature} {
		req := httptest.NewRequest("POST", "/api/v1/change-reviews/github-webhook", bytes.NewReader(payload))
		req.Header.Set("X-Hub-Signature-256", sig)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		want := 202
		if sig == "invalid" {
			want = 401
		}
		if rec.Code != want {
			t.Fatal(rec.Code)
		}
	}
	if len(h.rbac.reviewWake) != 1 {
		t.Fatal("webhooks not coalesced")
	}
}

func TestReviewGitOpsGuardRejectsBeforeSavingCredentials(t *testing.T) {
	client := fake.NewSimpleClientset()
	handler := &gitopsHandler{store: gitops.NewConfigStore(client), validate: func(*gitops.RepoConfig) error { return fmt.Errorf("drain review scopes before changing repository") }}
	req := httptest.NewRequest("PUT", "/api/v1/gitops/config", bytes.NewBufferString(`{"provider":"github","repoURL":"https://github.com/other/repo","credentials":{"token":"must-not-be-saved"}}`))
	rec := httptest.NewRecorder()
	handler.handleUpdateConfig(rec, req)
	if rec.Code != 409 {
		t.Fatal(rec.Code)
	}
	if len(client.Actions()) != 0 {
		t.Fatal("integration guard ran after writes")
	}
}

func TestValuesReviewCreationValidatesScopeAndBaseline(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"wrong component", `{"title":"Scale","patch":{"replicaCount":3},"valuesBefore":{},"component":"worker"}`, 409},
		{"missing component", `{"title":"Scale","patch":{"replicaCount":3},"valuesBefore":{}}`, 409},
		{"stale baseline", `{"title":"Scale","patch":{"replicaCount":3},"valuesBefore":{"replicaCount":1},"component":""}`, 409},
		{"valid", `{"title":"Scale","patch":{"replicaCount":3},"valuesBefore":{},"component":""}`, 202},
		{"full values", `{"title":"Any values","values":{"image":{"tag":"v2"},"args":["a",{"enabled":true}],"nullable":null},"valuesBefore":{},"component":""}`, 202},
		{"missing full baseline", `{"title":"Any values","values":{"args":[]},"component":""}`, 409},
		{"ambiguous payload", `{"title":"Any values","values":{"args":[]},"patch":{"replicaCount":1},"valuesBefore":{},"component":""}`, 409},
		{"stale full baseline", `{"title":"Any values","values":{},"valuesBefore":{"args":["old"]},"component":""}`, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux, auth, h := reviewHandler(t)
			if err := h.service.Store.Link(context.Background(), changerequest.Identity{User: "alice", GitHubID: 1, Login: "alice"}); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", "/api/v1/projects/demo/apps/api/environments/prod/change-requests", bytes.NewBufferString(tc.body))
			req.AddCookie(sessionCookieFor(auth, "alice", ""))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			app, _ := h.service.Apps.GetApp(context.Background(), "demo", "api")
			if len(changerequest.Values(app, h.service.Config.Scopes[0])) != 0 {
				t.Fatal("proposal applied active values")
			}
			requests, _ := h.service.Store.List(context.Background())
			if tc.want == 409 && len(requests) != 0 {
				t.Fatal("invalid draft persisted")
			}
		})
	}
}

func TestOptionalReviewWithSessionOnly(t *testing.T) {
	mux, auth, h := reviewHandler(t)
	req := httptest.NewRequest("POST", "/api/v1/projects/demo/apps/api/environments/prod/change-requests", bytes.NewBufferString(`{"title":"scale","valuesBefore":{},"values":{"replicaCount":2},"component":""}`))
	req.AddCookie(sessionCookieFor(auth, "alice", ""))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	list, err := h.service.Store.List(context.Background())
	if err != nil || rec.Code != 202 || len(list) != 1 || list[0].Author.User != "alice" || list[0].Author.GitHubID != 0 {
		t.Fatalf("unlinked editor: %d %s %v", rec.Code, rec.Body.String(), err)
	}
}
