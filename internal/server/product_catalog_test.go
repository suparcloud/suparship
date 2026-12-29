package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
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
