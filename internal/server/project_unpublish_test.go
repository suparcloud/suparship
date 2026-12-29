package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
)

// Embedding a nil publisher makes any unintended write fail the test.
type existingProjectPublisher struct{ GitOpsPublisher }

func (*existingProjectPublisher) ProjectExists(context.Context, string) (bool, error) {
	return true, nil
}

func TestProjectDetachAndNameConflict(t *testing.T) {
	store := newMemProjectStore()
	pub := &existingProjectPublisher{}
	apps := newMemAppStore()
	apps.addApp(&domain.App{Name: "api", ProjectName: "myapi"})
	rh := rbacHandler{gitProjects: pub, projectStore: store, orgStore: &staticOrgProvider{org: testRBACOrg()}, appHandler: &appHandler{gitOpsPublisher: pub, appStore: apps}}
	_ = store.Save(context.Background(), svcTestProject())
	req := httptest.NewRequest("DELETE", "/", nil)
	req.SetPathValue("project", "myapi")
	w := httptest.NewRecorder()
	rh.handleDeleteProject(w, req)
	if w.Code != 204 {
		t.Fatalf("delete: %d", w.Code)
	}
	if _, err := apps.GetApp(context.Background(), "myapi", "api"); err == nil {
		t.Fatal("app remains")
	}
	if _, err := store.Get(context.Background(), "myapi"); err == nil {
		t.Fatal("project remains")
	}
	w = httptest.NewRecorder()
	rh.handleCreateProject(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"myapi"}`)))
	if w.Code != 409 {
		t.Fatalf("create: %d", w.Code)
	}
}

func TestExplicitProjectConnection(t *testing.T) {
	store := newMemProjectStore()
	rh := rbacHandler{projectStore: store, argoProjects: &existingProjectPublisher{}}
	for _, want := range []int{201, 409} {
		w := httptest.NewRecorder()
		rh.handleCreateProject(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"myapi","connect":true}`)))
		if w.Code != want {
			t.Fatalf("create: %d %s", w.Code, w.Body)
		}
	}
	saved, err := store.Get(t.Context(), "myapi")
	if err != nil || !saved.Metadata.Connected {
		t.Fatalf("connection not persisted: %v", err)
	}
}

type unavailablePublisher struct{ GitOpsPublisher }

func (*unavailablePublisher) UnpublishApp(context.Context, string, string) error {
	return context.DeadlineExceeded
}

func TestAppCleanupFailurePreservesRecord(t *testing.T) {
	apps := newMemAppStore()
	apps.addApp(&domain.App{Name: "api", ProjectName: "myapi"})
	ah := appHandler{appStore: apps, gitOpsPublisher: &unavailablePublisher{}}
	req := httptest.NewRequest("DELETE", "/", nil)
	req.SetPathValue("project", "myapi")
	req.SetPathValue("app", "api")
	w := httptest.NewRecorder()
	ah.handleDeleteApp(w, req)
	if w.Code != 502 {
		t.Fatalf("unexpected status %d", w.Code)
	}
	if _, err := apps.GetApp(t.Context(), "myapi", "api"); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteLastServiceKeepsStoredProject(t *testing.T) {
	store := newMemProjectStore()
	if err := store.Save(t.Context(), svcTestProject()); err != nil {
		t.Fatal(err)
	}
	apps := newMemAppStore()
	app := pinnedComponentApp("myapi")
	app.Name = "myapi"
	apps.addApp(app)
	ah := appHandler{appStore: apps, projectStore: store}
	remove := func(id string, want int) {
		t.Helper()
		req := httptest.NewRequest("DELETE", "/", nil)
		req.SetPathValue("project", "myapi")
		req.SetPathValue("app", "myapi")
		req.SetPathValue("service", id)
		w := httptest.NewRecorder()
		ah.handleDeleteApp(w, req)
		if w.Code != want {
			t.Fatalf("delete: %d %s", w.Code, w.Body)
		}
	}
	id := domain.StableServiceID("myapi", "myapi", "")
	remove("wrong", 409)
	app.Spec.Components = append(app.Spec.Components, domain.ComponentSpec{Name: "worker"})
	apps.addApp(app)
	remove(id, 409)
	app.Spec.Components = app.Spec.Components[:1]
	apps.addApp(app)
	remove(id, 204)
	if _, err := store.Get(t.Context(), "myapi"); err != nil {
		t.Fatal(err)
	}
	if _, err := apps.GetApp(t.Context(), "myapi", "myapi"); err == nil {
		t.Fatal("service remains")
	}
}
