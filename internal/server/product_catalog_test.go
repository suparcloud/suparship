package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/product"
	"github.com/suparcloud/suparship/internal/token"
)

func TestProductCatalog(t *testing.T) {
	mux, auth, store, _ := newTestAppCreateMux()
	store.addApp(&domain.App{Name: "notes", ProjectName: "api", Spec: domain.AppSpec{Components: []domain.ComponentSpec{{Name: "web", Enabled: true, Type: domain.ComponentWeb}, {Name: "worker", Enabled: true, Type: domain.ComponentWorker, Values: map[string]any{"password": "secret-value"}}}}})
	store.addApp(&domain.App{Name: "standalone", ProjectName: "api"})
	call := func(user, path string, status int) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v2/projects"+path, nil)
		if user != "" {
			req.AddCookie(sessionCookieFor(auth, user, ""))
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != status || strings.Contains(rec.Body.String(), "secret-value") {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	call("", "", 401)
	call("stranger", "/notes", 404)
	var result struct{ Projects []catalogProject }
	if json.Unmarshal([]byte(call("bob", "", 200)), &result) != nil || len(result.Projects) != 2 || len(result.Projects[1].Services) != 1 {
		t.Fatal(result)
	}
	for user, allowed := range map[string]bool{"alice": true, "bob": false, "carol": false} {
		var inventory struct{ Projects []catalogProject }
		if err := json.Unmarshal([]byte(call(user, "", 200)), &inventory); err != nil || len(inventory.Projects) == 0 {
			t.Fatalf("catalog for %s: %v", user, err)
		}
		for _, p := range inventory.Projects {
			if p.CanDevelop != (user != "carol") {
				t.Errorf("unexpected developer access for %s", user)
			}
			if p.CanManage != allowed {
				t.Errorf("%s canManage=%v for %s", user, p.CanManage, p.Name)
			}
		}
	}
	id := product.LegacyServiceID("api", "notes", "worker")
	if !strings.Contains(call("bob", "/notes/services/worker", 200), id) {
		t.Fatal("missing stable identity")
	}
	call("bob", "/"+product.LegacyProjectID("api", "notes")+"/services/"+id, 200)
	call("bob", "/notes/services/missing", 404)
	var services struct{ Services []product.CatalogService }
	if err := json.Unmarshal([]byte(call("bob", "/notes/services", 200)), &services); err != nil || len(services.Services) != 2 {
		t.Fatalf("service collection: %+v, %v", services, err)
	}
	auth.tokenStore = token.NewMemStore()
	for _, test := range []struct {
		scope  string
		status int
	}{{"api", 200}, {"other", 404}} {
		bearer, _, err := auth.tokenStore.Issue(context.Background(), token.Metadata{Project: test.scope, Role: "viewer"})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "/api/v2/projects/notes/services/worker", nil)
		req.Header.Set("Authorization", "Bearer "+bearer)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != test.status {
			t.Fatalf("token for %s: %d %s", test.scope, rec.Code, rec.Body.String())
		}
	}

}

func TestProjectPreviewLifecycle(t *testing.T) {
	var wg sync.WaitGroup
	defer wg.Wait()
	mux, auth, store := newTestAppPreviewMux(testProject, newAsyncRunner(t.Context(), &wg))
	store.addApp(previewTestAppForProject(testProject))
	auth.tokenStore = token.NewMemStore()
	issue := func(scope, role string) string {
		t.Helper()
		bearer, _, err := auth.tokenStore.Issue(t.Context(), token.Metadata{Project: scope, Role: role, CreatedBy: "ci-owner"})
		if err != nil {
			t.Fatal(err)
		}
		return bearer
	}
	dev, viewer, other := issue(testProject, "developer"), issue(testProject, "viewer"), issue("other", "developer")
	path := "/api/v2/projects/" + product.LegacyProjectID(testProject, "my-app") + "/previews"
	call := func(method, url, bearer string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, url, strings.NewReader(`{"name":"pr-42","pullRequest":42,"imageTag":"test"}`))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: want %d, got %d %s", method, url, status, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	call("POST", path, "", 401)
	call("POST", path, other, 404)
	call("POST", path, viewer, 403)
	call("POST", "/api/v2/projects/my-app/previews", dev, 404)
	call("POST", path, dev, 201)
	call("POST", path, dev, 200)
	call("DELETE", path+"/pr-42", viewer, 403)
	if !strings.Contains(call("GET", path, viewer, 200), `"name":"pr-42"`) {
		t.Fatal("missing preview")
	}
	call("DELETE", path+"/pr-42", dev, 204)
	if !strings.Contains(call("GET", path, dev, 200), `"previews":[]`) {
		t.Fatal("preview still present")
	}
	for _, tc := range []struct {
		method, url string
		status      int
	}{{"POST", path, 201}, {"POST", path, 200}, {"DELETE", path + "/pr-42", 204}} {
		var ack acceptedResponse
		if err := json.Unmarshal([]byte(call(tc.method, tc.url+"?async=1", dev, 202)), &ack); err != nil || ack.StatusURL != taskStatusURL(testProject, ack.TaskID) {
			t.Fatal(err, ack)
		}
		wg.Wait()
		var task asyncTask
		body := call("GET", ack.StatusURL, dev, 200)
		if err := json.Unmarshal([]byte(body), &task); err != nil || task.State != asyncSucceeded || task.Status != tc.status {
			t.Fatal(err, body)
		}
		if tc.status == 201 && !strings.Contains(call("GET", path, dev, 200), "ci-owner") {
			t.Fatal("missing async preview owner")
		}
	}

}

func TestCatalogShowsStoredProjectUntilFirstApp(t *testing.T) {
	_, auth, apps, projects := newTestAppCreateMux()
	rh := rbacHandler{auth: auth, projectStore: projects, orgStore: &staticOrgProvider{org: testRBACOrg()}, appHandler: &appHandler{appStore: apps}}
	mux := http.NewServeMux()
	rh.registerRoutes(mux)
	request := func(user, method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(sessionCookieFor(auth, user, ""))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	request("alice", "POST", "/api/v1/projects", `{"name":"api","displayName":"API team"}`, 201)
	apps.apps["api"] = map[string]*domain.App{}
	id := product.LegacyProjectID("api", "")
	const base = "/api/v2/projects"
	list := request("bob", "GET", base, "", 200)
	if !strings.Contains(list, id) || !strings.Contains(list, `"displayName":"API team"`) || !strings.Contains(list, `"services":[]`) {
		t.Fatal(list)
	}
	request("bob", "GET", base+"/"+id+"/services", "", 200)
	request("stranger", "GET", base+"/"+id, "", 404)
	apps.addApp(&domain.App{Name: "web", ProjectName: "api"})
	list = request("bob", "GET", base, "", 200)
	if strings.Contains(list, id) || !strings.Contains(list, product.LegacyProjectID("api", "web")) {
		t.Fatal(list)
	}
}
