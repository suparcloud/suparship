package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/product"
)

func TestServicePreviewSettings(t *testing.T) {
	mux, auth, store := newTestAppPreviewMux(testProject)
	app := previewTestAppForProject(testProject)
	app.Spec.BackfillComponentTemplates()
	app.Spec.PreviewsEnabled = false
	store.addApp(app)
	path := "/api/v2/projects/" + product.LegacyProjectID(testProject, app.Name) + "/services/"
	web := product.LegacyServiceID(testProject, app.Name, "web")
	admin := sessionCookieFor(auth, "alice", "org_admin")
	dev := sessionCookieFor(auth, "bob", "developer")
	post := func(id, body string, manager bool, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", path+id+"/preview-settings", strings.NewReader(body))
		if manager {
			req.AddCookie(admin)
		} else {
			req.AddCookie(dev)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("want %d, got %d %s", want, rec.Code, rec.Body.String())
		}
	}
	const enable = `{"enabled":true}`
	post(web, enable, false, 403)
	post("unknown", enable, true, 404)
	post(web, "{}", true, 400)
	post(web, enable, true, 200)
	saved, err := store.GetApp(t.Context(), testProject, app.Name)
	if err != nil || !saved.Spec.CanPreview() || !saved.Spec.Components[0].EnabledInPreview() || saved.Spec.Components[1].EnabledInPreview() {
		t.Fatalf("expected only web eligible: %v %v", saved, err)
	}
	create := func(name string, want int) {
		t.Helper()
		rec := postAppPreviewJSON(mux, dev, testProject, app.Name, CreateAppPreviewRequest{Name: name})
		if rec.Code != want {
			t.Fatalf("want %d, got %d %s", want, rec.Code, rec.Body.String())
		}
	}
	create("pr-42", 201)
	post(web, `{"enabled":false}`, true, 200)
	create("pr-43", 422)
}
