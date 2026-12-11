package server

import (
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDisabledReviewAPIWithFrontendReturnsJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html>Suparship</html>"), 0600); err != nil {
		t.Fatal(err)
	}
	srv := New(Config{UIDir: dir, Logger: slog.Default()})
	defer srv.bgCancel()
	for _, method := range []string{"GET", "POST"} {
		rec := httptest.NewRecorder()
		srv.httpServer.Handler.ServeHTTP(rec, httptest.NewRequest(method, "/api/v1/projects/demo/apps/api/environments/staging/change-requests", nil))
		if rec.Code != 404 || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || strings.Contains(rec.Body.String(), "doctype") {
			t.Fatalf("%s: %d %s", method, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	srv.httpServer.Handler.ServeHTTP(rec, httptest.NewRequest("GET", "/projects/demo/apps/api", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Suparship") {
		t.Fatal("SPA deep links no longer work")
	}
}
