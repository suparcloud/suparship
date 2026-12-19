package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/assistant"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/session"
	"k8s.io/client-go/kubernetes/fake"
)

type assistantTransport func(*http.Request) (*http.Response, error)

func (f assistantTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func assistantHarness(t *testing.T) (*assistantHandler, *authHandler, *fake.Clientset, *int) {
	t.Helper()
	mux := http.NewServeMux()
	ah := &authHandler{sessions: session.NewStore(time.Hour)}
	templates := testTemplates()
	templates[0].Spec.DefaultValues = map[string]any{"replicaCount": 2, "password": "DO-NOT-SEND"}
	th := newTemplateHandler(ah, templates, nil, nil)
	client := fake.NewSimpleClientset()
	th.kubeClient = client
	th.registerRoutes(mux)
	calls := new(int)
	cfg := assistant.Config{Providers: []assistant.Provider{{Name: "openai", Model: "m", Key: "key"}}, Client: &http.Client{Transport: assistantTransport(func(r *http.Request) (*http.Response, error) {
		*calls++
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "DO-NOT-SEND") {
			t.Error("configuration value leaked")
		}
		result, _ := json.Marshal(assistant.Result{Message: "Proposed replicas field", FieldsJSON: `[{"path":"replicaCount","type":"number","title":"Replicas"}]`})
		text, _ := json.Marshal(string(result))
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"content":[{"type":"output_text","text":` + string(text) + `}]}]}`))}, nil
	})}}
	h := &assistantHandler{config: cfg, mux: mux, templates: th}
	rh := &rbacHandler{auth: ah, orgStore: &staticOrgProvider{org: testRBACOrg()}}
	h.register(ah, rh)
	mux.HandleFunc("GET /api/v1/projects/{project}/apps/{app}", rh.requireRole(rbac.RoleViewer, ProjectFromPathValue("project"))(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"app": map[string]any{"name": "api", "values": map[string]string{"password": "DO-NOT-SEND"}}})
	}))
	return h, ah, client, calls
}
func assistantCall(h *assistantHandler, ah *authHandler, user, path string, body any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(body)
	method := "POST"
	if body == nil {
		method = "GET"
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	if user != "" {
		r.AddCookie(sessionCookieFor(ah, user, "org_admin"))
	}
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	return w
}
func TestAssistantAuthAndContext(t *testing.T) {
	for _, test := range []struct {
		name, user string
		scope      assistantContext
		want       int
	}{{"unauthenticated", "", assistantContext{Template: "api-service"}, 401}, {"denied project", "bob", assistantContext{Project: "private", App: "api"}, 403}, {"traversal", "alice", assistantContext{Template: "../org/auth"}, 403}, {"allowed template", "alice", assistantContext{Template: "api-service"}, 200}} {
		t.Run(test.name, func(t *testing.T) {
			h, ah, _, calls := assistantHarness(t)
			w := assistantCall(h, ah, test.user, "/api/v1/assistant/chat", map[string]any{"provider": "openai", "messages": []assistant.Message{{Role: "user", Content: "Expose replicas"}}, "context": test.scope})
			if w.Code != test.want {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if test.want != 200 && *calls != 0 {
				t.Fatal("provider called before authorization")
			}
		})
	}
}
func TestAssistantProposalSaveAndIdempotency(t *testing.T) {
	h, ah, client, _ := assistantHarness(t)
	w := assistantCall(h, ah, "alice", "/api/v1/assistant/chat", map[string]any{"provider": "openai", "messages": []assistant.Message{{Role: "user", Content: "Expose replicas"}}, "context": assistantContext{Template: "api-service"}})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var response struct {
		Proposal assistantProposal `json:"proposal"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	p := response.Proposal
	if len(p.Fields) != 1 {
		t.Fatalf("missing proposal: %s", w.Body.String())
	}
	payload := map[string]any{"template": p.Template, "revision": p.Revision, "overrideRevision": p.OverrideRevision, "fields": p.Fields}
	denied := assistantCall(h, ah, "bob", "/api/v1/assistant/template-form", payload)
	if denied.Code != 403 {
		t.Fatal("developer wrote form", denied.Code)
	}
	for i := 0; i < 2; i++ {
		saved := assistantCall(h, ah, "alice", "/api/v1/assistant/template-form", payload)
		if saved.Code != 200 {
			t.Fatalf("save %d: %d %s", i, saved.Code, saved.Body.String())
		}
	}
	ov, err := kube.LoadTemplateOverride(context.Background(), client, p.Template)
	if err != nil || len(ov.DeveloperValues) != 1 {
		t.Fatalf("not persisted: %+v %v", ov, err)
	}
}
func TestAssistantRejectsStaleProposal(t *testing.T) {
	h, ah, client, _ := assistantHarness(t)
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(sessionCookieFor(ah, "alice", "org_admin"))
	_, proposal, _, err := h.loadContext(r, assistantContext{Template: "api-service"})
	if err != nil {
		t.Fatal(err)
	}
	if err := kube.SaveTemplateOverride(context.Background(), client, "api-service", &domain.TemplateOverride{DefaultValues: map[string]any{"replicaCount": 5}}); err != nil {
		t.Fatal(err)
	}
	proposal.Fields = []ValueFieldDTO{{Path: "replicaCount", Type: "number"}}
	w := assistantCall(h, ah, "alice", "/api/v1/assistant/template-form", map[string]any{"template": proposal.Template, "revision": proposal.Revision, "overrideRevision": proposal.OverrideRevision, "fields": proposal.Fields})
	if w.Code != 409 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}
func TestAssistantFieldValidation(t *testing.T) {
	paths := map[string]string{"replicas": "number", "service.port": "number"}
	cases := [][]ValueFieldDTO{{}, {{Path: "invented", Type: "number"}}, {{Path: "__proto__.polluted"}}, {{Path: "replicas", Type: "string"}}, {{Path: "replicas", Type: "number", Default: 3}}, {{Path: "replicas", Mirrors: []string{"replicas"}}}}
	for _, fields := range cases {
		if validateAssistantFields(fields, nil, paths) == nil {
			t.Errorf("accepted %+v", fields)
		}
	}
	if err := validateAssistantFields([]ValueFieldDTO{{Path: "replicas", Type: "number", Mirrors: []string{"service.port"}}}, nil, paths); err != nil {
		t.Fatal(err)
	}
}
func TestAssistantMetadataExcludesValues(t *testing.T) {
	input := map[string]any{"app": map[string]any{"name": "hello", "values": map[string]any{"password": "secret"}, "secretRefs": []any{"secret"}, "components": []any{map[string]any{"name": "web", "envVars": []any{"secret"}}}}}
	out, _ := json.Marshal(assistantMetadata(input))
	if strings.Contains(string(out), "secret") || !strings.Contains(string(out), "hello") {
		t.Fatal(string(out))
	}
}

func TestAssistantAppCatalog(t *testing.T) {
	mux := http.NewServeMux()
	h := assistantHandler{mux: mux}
	mux.HandleFunc("/api/v1/templates", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"templates":[{"name":"worker","version":"2.0"},{"name":"old","version":"1","disabled":true}]}`)
	})
	mux.HandleFunc("/api/v1/projects/crm/apps", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"apps":[{"name":"crm","components":[{"name":"web","values":{"password":"PRIVATE"}}],"environments":[{"envName":"staging-eks-01"},{"envName":"pr-1","envType":"preview"}]}]}`)
	})
	resource := map[string]any{"projects": assistantMetadata(map[string]any{"projects": []any{map[string]any{"name": "crm"}}})}
	req := httptest.NewRequest("GET", "/", nil)
	cat := h.appCatalog(req, assistantContext{}, []assistant.Message{{Role: "user", Content: "crm"}, {Role: "user", Content: "generic worker"}}, resource)
	b, _ := json.Marshal(resource)
	if strings.Contains(string(b), "PRIVATE") || strings.Contains(string(b), "pr-1") {
		t.Fatal(string(b))
	}
	raw := `{"project":"crm","app":"crm","component":"worker","template":"worker","version":"fake","environment":"staging-eks-01"}`
	if d, ok := cat.validate(raw, assistantContext{}); !ok || d.Version != "2.0" {
		t.Fatal(d)
	}
	for _, change := range [][2]string{{"worker", "web"}, {"staging-eks-01", "pr-1"}, {"crm", "other"}, {`"template":"worker"`, `"template":"old"`}} {
		if _, ok := cat.validate(strings.Replace(raw, change[0], change[1], 1), assistantContext{}); ok {
			t.Fatal(change)
		}
	}
	if _, ok := cat.validate(`{"project":"crm","template":"worker"}`, assistantContext{}); !ok {
		t.Fatal("new app")
	}
	denied := h.appCatalog(req, assistantContext{Project: "other"}, nil, map[string]any{})
	if _, ok := denied.validate(`{"project":"other","template":"worker"}`, assistantContext{}); ok {
		t.Fatal("unavailable project")
	}
}
