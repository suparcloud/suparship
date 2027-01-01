package server

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	"k8s.io/client-go/kubernetes/fake"
)

func TestProjectPreviewLeaseAPI(t *testing.T) {
	mux, auth, store := newTestAppPreviewMux(testProject)
	a := previewTestAppForProject(testProject)
	store.addApp(a)
	cookie := sessionCookieFor(auth, "bob", "developer")
	post := func(payload string, want int) AppPreviewSummaryDTO {
		t.Helper()
		res := postAppPreviewJSON(mux, cookie, testProject, a.Name, json.RawMessage(payload))
		if res.Code != want {
			t.Fatalf("status %d, want %d: %s", res.Code, want, res.Body.String())
		}
		var dto AppPreviewSummaryDTO
		if err := json.Unmarshal(res.Body.Bytes(), &dto); err != nil {
			t.Fatal(err)
		}
		return dto
	}
	for _, body := range []string{`{"name":"pr-1","duration":"169h"}`, `{"name":"pr-1","duration":"-1h"}`, `{"name":"pr-1","services":[]}`, `{"name":"pr-1","services":["web","web"]}`, `{"name":"pr-1","services":["missing"]}`} {
		post(body, 422)
	}
	start := time.Now()
	first := post(`{"name":"pr-1","services":["worker"],"duration":"96h"}`, 201)
	if first.Lease == nil || first.Lease.Owner != "bob" || !slices.Equal(first.Lease.Services, []string{"worker"}) || first.Lease.ExpiresAt.Before(start.Add(96*time.Hour)) {
		t.Fatalf("lease %+v", first.Lease)
	}
	next := post(`{"name":"pr-1","imageTag":"new"}`, 200)
	if next.Lease.Timeline == nil || first.Lease.Timeline == nil || !next.Lease.Timeline.RequestedAt.After(first.Lease.Timeline.RequestedAt) || !next.Lease.CreatedAt.Equal(*first.Lease.CreatedAt) {
		t.Fatal("redeploy should restart the deployment clock only")
	}
	if !next.Lease.ExpiresAt.Equal(first.Lease.ExpiresAt) || !slices.Equal(next.Lease.Services, first.Lease.Services) {
		t.Fatal("redeploy changed lease")
	}
	post(`{"name":"pr-1","services":["web"]}`, 422)
	all := post(`{"name":"pr-2"}`, 201)
	if !slices.Equal(all.Lease.Services, []string{"web", "worker"}) || all.Lease.ExpiresAt.Before(start.Add(8*time.Hour)) || all.Lease.ExpiresAt.After(time.Now().Add(8*time.Hour)) {
		t.Fatalf("defaults %+v", all.Lease)
	}
	extend := func(user, role, duration string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/projects/"+testProject+"/apps/"+a.Name+"/previews/pr-1/extend", strings.NewReader(`{"duration":"`+duration+`"}`))
		req.AddCookie(sessionCookieFor(auth, user, role))
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("extension %d want %d: %s", res.Code, want, res.Body.String())
		}
	}
	extend("viewer", "viewer", "1h", 403)
	extend("bob", "developer", "96h", 409)
	extend("bob", "developer", "24h", 200)
	saved, err := store.GetAppEnvironment(t.Context(), testProject, a.Name, "pr-1")
	if err != nil || !saved.PreviewLease.ExpiresAt.Equal(first.Lease.ExpiresAt.Add(24*time.Hour)) || saved.Release.Tag != "new" {
		t.Fatalf("renewal %v %+v", err, saved)
	}
}

func TestPreviewLeaseReconciliation(t *testing.T) {
	ctx := t.Context()
	store := newMemAppStore()
	a := previewTestAppForProject(testProject)
	store.addApp(a)
	org := testRBACOrg()
	org.Integrations.GitHub.Enabled = true
	org.Integrations.PreviewPolicy = rbac.PreviewPolicy{DefaultHours: 4, MaxHours: 12}
	pub := &previewDeleterPublisher{}
	ah := &appHandler{appStore: store, orgProvider: &staticOrgProvider{org: org}, kubeClient: fake.NewSimpleClientset(), gitOpsPublisher: pub}
	target, l, err := ah.planPreview(ctx, a, "pr-42", CreateAppPreviewRequest{Services: []string{"web"}})
	if err != nil || len(target.Spec.PreviewComponents()) != 1 || target.Spec.PreviewComponents()[0].Name != "web" || a.Spec.Components[1].PreviewEnabled != nil || time.Until(l.ExpiresAt) > 4*time.Hour {
		t.Fatalf("selection %v %+v", err, l)
	}
	env := &domain.AppEnvironment{ProjectName: testProject, AppName: a.Name, EnvName: "pr-42", BaseEnv: "staging", EnvType: domain.AppEnvPreview, PullRequest: 42, PreviewLease: l}
	store.addEnv(env)
	run := func(at time.Time) {
		t.Helper()
		if err := ah.reconcilePreview(ctx, a, env.EnvName, at); err != nil {
			t.Fatal(err)
		}
	}
	pending := func() string {
		t.Helper()
		out, err := loadCDOutbox(ctx, ah.kubeClient)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range out.Pending {
			if e.Event.Kind == "preview-warning" {
				return e.ID
			}
		}
		return ""
	}
	run(l.ExpiresAt.Add(-61 * time.Minute))
	if pending() != "" {
		t.Fatal("early warning")
	}
	run(l.ExpiresAt.Add(-time.Hour))
	id := pending()
	run(l.ExpiresAt.Add(-time.Minute))
	if id == "" || pending() != id {
		t.Fatal("missing or repeated reminder")
	}
	pub.deleteErr = errTestGitops
	if ah.reconcilePreview(ctx, a, env.EnvName, l.ExpiresAt) == nil {
		t.Fatal("cleanup failure lost")
	}
	if _, err := store.GetAppEnvironment(ctx, testProject, a.Name, env.EnvName); err != nil {
		t.Fatal(err)
	}
	pub.deleteErr = nil
	org.Integrations.GitHub.Enabled = false
	run(l.ExpiresAt)
	if _, err := store.GetAppEnvironment(ctx, testProject, a.Name, env.EnvName); err == nil || len(pub.deleted) != 1 {
		t.Fatal("expired preview not removed")
	}
	env.PreviewLease = nil
	store.addEnv(env)
	run(l.ExpiresAt.Add(time.Hour))
	if len(pub.deleted) != 1 {
		t.Fatal("legacy preview removed")
	}
}

func TestPreviewLockAcrossReplicas(t *testing.T) {
	client := fake.NewSimpleClientset()
	first, second := &appHandler{kubeClient: client}, &appHandler{kubeClient: client}
	_, unlock, err := first.lockPreview(t.Context(), "p", "a", "pr-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = second.lockPreview(t.Context(), "p", "a", "pr-1"); err == nil {
		t.Fatal("concurrent lock")
	}
	unlock()
	_, unlock, err = second.lockPreview(t.Context(), "p", "a", "pr-1")
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestPreviewOverrides(t *testing.T) {
	mux, auth, store := newTestAppPreviewMux(testProject)
	a := previewTestAppForProject(testProject)
	store.addApp(a)
	admin := sessionCookieFor(auth, "alice", "admin")
	dev := sessionCookieFor(auth, "bob", "developer")
	patch := func(raw string, want int) {
		t.Helper()
		res := patchAppJSON(mux, admin, testProject, a.Name, json.RawMessage(raw))
		if res.Code != want {
			t.Fatalf("patch %d %s", res.Code, res.Body.String())
		}
	}
	patch(`{"previewOverride":{"service":"web","baseEnv":"no-such-env","override":{}}}`, 422)
	patch(`{"previewOverride":{"service":"web","baseEnv":"staging","override":{"vars":{"BAD NAME":"1"}}}}`, 422)
	patch(`{"previewOverride":{"service":"web","baseEnv":"staging","override":{"vars":{"LOG_LEVEL":"debug"},"values":{"albIngress":{"enabled":false}}}}}`, 200)
	saved, err := store.GetApp(t.Context(), testProject, a.Name)
	if err != nil || saved.Spec.Components[0].PreviewOverrides["staging"].Vars["LOG_LEVEL"] != "debug" {
		t.Fatalf("missing default %v", err)
	}
	body := json.RawMessage(`{"name":"pr-2","services":["web"],"overrides":{"web":{"vars":{"LOG_LEVEL":"trace"},"values":{"replicaCount":2}}}}`)
	if res := postAppPreviewJSON(mux, dev, testProject, a.Name, body); res.Code != 403 {
		t.Fatal(res.Code)
	}
	if res := postAppPreviewJSON(mux, admin, testProject, a.Name, body); res.Code != 201 {
		t.Fatal(res.Code, res.Body.String())
	}
	res := postAppPreviewJSON(mux, dev, testProject, a.Name, json.RawMessage(`{"name":"pr-2","imageTag":"next"}`))
	var dto AppPreviewSummaryDTO
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &dto) != nil || dto.Lease == nil || dto.Lease.Overrides["web"].Vars["LOG_LEVEL"] != "trace" {
		t.Fatal(res.Body.String())
	}
	res = postAppPreviewJSON(mux, admin, testProject, a.Name, json.RawMessage(`{"name":"pr-2","overrides":{}}`))
	if res.Code != 200 || strings.Contains(res.Body.String(), "trace") {
		t.Fatal(res.Body.String())
	}
	patch(`{"previewOverride":{"service":"web","baseEnv":"staging","override":{}}}`, 200)
}

func TestServicePreviewPatchScope(t *testing.T) {
	patch := &previewOverridePatch{BaseEnv: "staging", Service: "web"}
	for _, tc := range []struct {
		kind          domain.AppEnvironmentType
		base, service string
		want          bool
	}{
		{domain.AppEnvPreview, "staging", "web", true},
		{domain.AppEnvStaging, "staging", "web", false},
		{domain.AppEnvPreview, "prod", "web", false},
		{domain.AppEnvPreview, "staging", "worker", false},
	} {
		env := &domain.AppEnvironment{EnvType: tc.kind, BaseEnv: tc.base, PreviewLease: &domain.PreviewLease{Services: []string{tc.service}, ExpiresAt: time.Now().Add(time.Hour)}}
		if patch.appliesTo(env) != tc.want {
			t.Errorf("wrong publication scope for %+v", tc)
		}
	}
}
