package server

import (
	"context"
	"errors"
	"github.com/suparcloud/suparship/internal/token"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type buildNotifier struct {
	selectedReleasePromoter
	matched bool
	err     error
	calls   int
}

func (n *buildNotifier) NotifyImageBuild(_ context.Context, project, app, repository, tag string) (bool, error) {
	n.calls++
	return n.matched, n.err
}

func TestImageBuildRoute(t *testing.T) {
	for _, tc := range []struct {
		name, body, role  string
		matched, disabled bool
		err               error
		want, calls       int
	}{
		{name: "accepted", body: `{"repository":"ghcr.io/acme/app","tag":"abc1234"}`, role: "org_admin", matched: true, want: 202, calls: 1},
		{name: "unmatched", body: `{"repository":"ghcr.io/acme/app","tag":"latest"}`, role: "org_admin", want: 200, calls: 1},
		{name: "disabled", body: `{"repository":"ghcr.io/acme/app","tag":"latest"}`, role: "org_admin", disabled: true, want: 200},
		{name: "anonymous", body: `{}`, want: 401},
		{name: "viewer", body: `{}`, role: "org_viewer", want: 403},
		{name: "invalid tag", body: `{"repository":"repo","tag":"bad/tag"}`, role: "org_admin", want: 400},
		{name: "missing repo", body: `{"tag":"latest"}`, role: "org_admin", want: 400},
		{name: "multiple objects", body: `{} {}`, role: "org_admin", want: 400},
		{name: "unknown field", body: `{"repository":"repo","tag":"latest","url":"https://example.com"}`, role: "org_admin", want: 400},
		{name: "retryable failure", body: `{"repository":"repo","tag":"latest"}`, role: "org_admin", err: errors.New("unavailable"), want: 503, calls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notifier := &buildNotifier{matched: tc.matched, err: tc.err}
			mux, auth, store := newTestAppPromoteMuxWithGate(testProject, &recordingPublisher{}, notifier, &fakeArgoAppGate{exists: true})
			app := promoteTestApp(testProject)
			app.Spec.CD.Managed = !tc.disabled
			store.addApp(app)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/"+testProject+"/apps/my-app/builds", strings.NewReader(tc.body))
			if tc.role != "" {
				username := "alice"
				if tc.role == "org_viewer" {
					username = "carol"
				}
				req.AddCookie(sessionCookieFor(auth, username, tc.role))
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if notifier.calls != tc.calls {
				t.Fatalf("calls=%d want=%d", notifier.calls, tc.calls)
			}
		})
	}
}

func TestImageBuildTokenScope(t *testing.T) {
	for _, tc := range []struct {
		project, role string
		want          int
	}{{"api", "project_admin", 202}, {"other", "project_admin", 403}, {"api", "developer", 403}, {"api", "viewer", 403}} {
		t.Run(tc.project+tc.role, func(t *testing.T) {
			notifier := &buildNotifier{matched: true}
			mux, auth, store := newTestAppPromoteMuxWithGate("api", &recordingPublisher{}, notifier, &fakeArgoAppGate{exists: true})
			tokStore := token.NewMemStore()
			auth.tokenStore = tokStore
			raw, _, err := tokStore.Issue(context.Background(), token.Metadata{Name: "ci", Project: tc.project, Role: tc.role, CreatedBy: "alice"})
			if err != nil {
				t.Fatal(err)
			}
			app := promoteTestApp("api")
			app.Spec.CD.Managed = true
			store.addApp(app)
			req := httptest.NewRequest("POST", "/api/v1/projects/api/apps/my-app/builds", strings.NewReader(`{"repository":"repo","tag":"abc1234"}`))
			req.Header.Set("Authorization", "Bearer "+raw)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d want=%d body=%s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want != 202 && notifier.calls != 0 {
				t.Fatal("unauthorized request reached Kargo")
			}
		})
	}
}
