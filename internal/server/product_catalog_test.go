package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/product"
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
}
