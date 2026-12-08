package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecretRevealAuthorizationAndScope(t *testing.T) {
	mux, ah := newSecretsMux()
	paths := []string{
		"/api/v1/projects/api/apps/backend/secrets/global",
		"/api/v1/projects/api/apps/backend/secrets/env/staging",
		"/api/v1/projects/api/apps/backend/secrets/env/staging/cluster/east",
		"/api/v1/projects/api/apps/backend/secrets/env/staging/preview",
	}
	for i, path := range paths {
		value := "private-value-" + string(rune('a'+i))
		if rec := do(t, mux, ah, "POST", path, "alice", "org_admin", map[string]any{"entries": map[string]string{"TOKEN": value, "OTHER": "never-return-this"}}); rec.Code != 200 {
			t.Fatal(rec.Body.String())
		}
		for _, user := range []struct {
			name, role string
			status     int
		}{
			{"alice", "org_admin", 200}, {"dave", "project_admin", 200},
			{"bob", "developer", 403}, {"carol", "viewer", 403},
			{"erin", "project_admin", 403}, {"outsider", "org_admin", 403},
		} {
			t.Run(path+"/"+user.name, func(t *testing.T) {
				rec := do(t, mux, ah, "POST", path+"/reveal", user.name, user.role, map[string]string{"key": "TOKEN"})
				if rec.Code != user.status {
					t.Fatalf("got %d want %d: %s", rec.Code, user.status, rec.Body.String())
				}
				if user.status == 200 {
					if rec.Header().Get("Cache-Control") != "no-store" {
						t.Fatal("plaintext must not be cached")
					}
					var body map[string]string
					if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
						t.Fatal(err)
					}
					if len(body) != 1 || body["value"] != value {
						t.Fatal("reveal returned wrong scope or extra data")
					}
				} else if strings.Contains(rec.Body.String(), value) {
					t.Fatal("unauthorized plaintext response")
				}
			})
		}
		rec := do(t, mux, ah, "GET", path, "bob", "developer", nil)
		if strings.Contains(rec.Body.String(), value) || strings.Contains(rec.Body.String(), "never-return-this") {
			t.Fatal("list leaked a value")
		}
		var listing SecretKeysResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &listing); err != nil {
			t.Fatal(err)
		}
		if listing.CanReveal {
			t.Fatal("developer received reveal capability")
		}
		rec = do(t, mux, ah, "GET", path, "dave", "project_admin", nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &listing); err != nil {
			t.Fatal(err)
		}
		if !listing.CanReveal {
			t.Fatal("maintainer missing reveal capability")
		}
		req := httptest.NewRequest(http.MethodPost, path+"/reveal", strings.NewReader(`{"key":"TOKEN"}`))
		anon := httptest.NewRecorder()
		mux.ServeHTTP(anon, req)
		if anon.Code != 401 {
			t.Fatalf("anonymous reveal status %d", anon.Code)
		}
		missing := do(t, mux, ah, "POST", path+"/reveal", "alice", "org_admin", map[string]string{"key": "MISSING"})
		if missing.Code != 404 {
			t.Fatalf("missing key status %d", missing.Code)
		}
	}
	// Same app name in another project cannot read this project's item.
	foreign := do(t, mux, ah, "POST", "/api/v1/projects/other/apps/backend/secrets/global/reveal", "alice", "org_admin", map[string]string{"key": "TOKEN"})
	if foreign.Code != 404 {
		t.Fatalf("cross-project secret isolation: %d", foreign.Code)
	}
}
