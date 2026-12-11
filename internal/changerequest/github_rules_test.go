package changerequest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRulesetProtection(t *testing.T) {
	for _, tc := range []struct {
		name, rules string
		classic     int
		want        string
	}{
		{"PAT rules", `[{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":true,"required_status_checks":[{"context":"suparship/validation"},{"context":"suparship/deployment-diff"},{"context":"suparship/approval"}]}}]`, 404, ""},
		{"peer approval alone", `[{"type":"pull_request","parameters":{"required_approving_review_count":1}}]`, 404, "up-to-date"},
		{"missing approval status", `[{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":true,"required_status_checks":[{"context":"suparship/validation"},{"context":"suparship/deployment-diff"}]}}]`, 404, "suparship/approval"},
		{"wrong publisher", `[{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":true,"required_status_checks":[{"context":"suparship/validation","integration_id":42}]}}]`, 404, "suparship/validation"},
		{"denied classic protection", `[]`, 403, "Administration read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rulesRead := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/org/gitops/branches/main/protection":
					w.WriteHeader(tc.classic)
				case "/repos/org/gitops/rules/branches/main":
					rulesRead = true
					fmt.Fprint(w, tc.rules)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(500)
				}
			}))
			defer srv.Close()
			g := &GitHub{Config: Config{UseExistingConnections: true, GitHubToken: "pat", Repository: "org/gitops", Branch: "main"}, API: srv.URL}
			err := g.Protection(context.Background())
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %s", err, tc.want)
			}
			if tc.classic == 403 && rulesRead {
				t.Fatal("permission denial bypassed through fallback")
			}
		})
	}
}
