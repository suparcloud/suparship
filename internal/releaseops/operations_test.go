package releaseops

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/projectrelease"
)

func TestApprovalRevocation(t *testing.T) {
	dir := t.TempDir()
	a := Approval{Request: projectrelease.Request{Operation: "one", Project: "demo"}, Environment: "prod", Generation: "migration", Stage: "prod", SourceStage: "validation", Warehouse: "releases", Destination: projectrelease.Destination{Repo: "repo"}, Expires: time.Now().Add(time.Hour)}
	write := func(file string) {
		t.Helper()
		data, _ := json.Marshal(a)
		if err := os.WriteFile(filepath.Join(dir, file), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("one.json")
	if _, err := lookup(dir, "demo", "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := lookup(dir, "other", "one"); err == nil {
		t.Fatal("cross-project approval")
	}
	before := a.binding("fr")
	a.Hold = true
	write("one.json")
	if _, err := lookup(dir, "demo", "one"); err == nil {
		t.Fatal("hold ignored")
	}
	a.Hold = false
	a.Expires = time.Now().Add(-time.Hour)
	write("one.json")
	if _, err := lookup(dir, "demo", "one"); err == nil {
		t.Fatal("expiry ignored")
	}
	a.Expires = time.Now().Add(time.Hour)
	a.Request.Base = "new"
	if string(a.binding("fr").Payload) == string(before.Payload) {
		t.Fatal("binding does not include approval")
	}
	write("one.json")
	a.Request.Operation = "two"
	write("two.json")
	if _, err := List(dir, "demo"); err == nil {
		t.Fatal("conflicting operations")
	}
}

func TestRejectUnauthenticatedCallback(t *testing.T) {
	w := httptest.NewRecorder()
	Handler(nil, "", "").ServeHTTP(w, httptest.NewRequest("POST", "/publish", nil))
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}
