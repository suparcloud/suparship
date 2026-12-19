package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/suparcloud/suparship/internal/assistant"
	"github.com/suparcloud/suparship/internal/audit"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
	"github.com/suparcloud/suparship/internal/tpl"
)

type assistantContext struct {
	Page         string `json:"page"`
	Project      string `json:"project,omitempty"`
	App          string `json:"app,omitempty"`
	Template     string `json:"template,omitempty"`
	Environment  string `json:"environment,omitempty"`
	IncludeUsage bool   `json:"includeUsage,omitempty"`
}
type assistantProposal struct {
	Template         string          `json:"template"`
	Revision         string          `json:"revision"`
	OverrideRevision string          `json:"overrideRevision"`
	Before           []ValueFieldDTO `json:"before"`
	Fields           []ValueFieldDTO `json:"fields"`
}
type assistantHandler struct {
	org         rbac.OrgProvider
	credentials secrets.PlatformCredentialStore
	config      assistant.Config
	mux         *http.ServeMux
	templates   *templateHandler
	auditor     audit.Auditor
	mu          sync.Mutex
	active      map[string]bool
	last        map[string]time.Time
}

var assistantID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,252}$`)

func (h *assistantHandler) register(ah *authHandler, rh *rbacHandler) {
	h.active = map[string]bool{}
	h.last = map[string]time.Time{}
	h.mux.HandleFunc("GET /api/v1/assistant/status", ah.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"providers": h.activeConfig(r.Context()).Providers})
	}))
	h.mux.HandleFunc("POST /api/v1/assistant/chat", ah.requireAuth(h.chat))
	h.mux.HandleFunc("POST /api/v1/assistant/template-form", ah.requireAuth(rh.requireOrgAdmin(h.saveForm)))
}
func decodeAssistant(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		writeJSON(w, 400, errorResponse{Error: "invalid assistant request"})
		return false
	}
	if d.Decode(&struct{}{}) != io.EOF {
		writeJSON(w, 400, errorResponse{Error: "expected one JSON object"})
		return false
	}
	return true
}
func (h *assistantHandler) chat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string              `json:"provider"`
		Messages []assistant.Message `json:"messages"`
		Context  assistantContext    `json:"context"`
	}
	if !decodeAssistant(w, r, &req) {
		return
	}
	if len(req.Messages) == 0 || len(req.Messages) > 30 || req.Messages[len(req.Messages)-1].Role != "user" {
		writeJSON(w, 400, errorResponse{Error: "send 1–30 messages ending with a user message"})
		return
	}
	total := 0
	for _, m := range req.Messages {
		total += len(m.Content)
		if (m.Role != "user" && m.Role != "assistant") || strings.TrimSpace(m.Content) == "" || len(m.Content) > 12000 {
			writeJSON(w, 400, errorResponse{Error: "invalid chat message"})
			return
		}
	}
	if total > 48000 {
		writeJSON(w, 400, errorResponse{Error: "conversation is too long; start a new chat"})
		return
	}
	configured := false
	cfg := h.activeConfig(r.Context())
	for _, p := range cfg.Providers {
		if p.Name == req.Provider {
			configured = true
		}
	}
	if !configured {
		writeJSON(w, 503, errorResponse{Error: "selected assistant provider is not configured"})
		return
	}
	actor := sessionFromContext(r.Context()).Username
	h.mu.Lock()
	now := time.Now()
	busy := h.active[actor] || now.Sub(h.last[actor]) < 2*time.Second || len(h.active) >= 8
	if !busy {
		h.active[actor] = true
		h.last[actor] = now
		for k, t := range h.last {
			if now.Sub(t) > time.Minute {
				delete(h.last, k)
			}
		}
	}
	h.mu.Unlock()
	if busy {
		writeJSON(w, 429, errorResponse{Error: "assistant is busy; wait briefly and retry"})
		return
	}
	defer func() { h.mu.Lock(); delete(h.active, actor); h.mu.Unlock() }()
	ctx, cancel := context.WithTimeout(r.Context(), 65*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	resource, proposal, paths, err := h.loadContext(r, req.Context)
	if err != nil {
		writeJSON(w, 403, errorResponse{Error: "context is unavailable or you do not have access; select another resource"})
		return
	}
	catalog := h.appCatalog(r, req.Context, req.Messages, resource)
	result, err := cfg.Generate(ctx, req.Provider, req.Messages, resource)
	if err != nil {
		recordAudit(ctx, h.auditor, "assistant.chat", req.Context.Project, req.Context.Page, audit.ResultError, nil)
		writeJSON(w, 502, errorResponse{Error: err.Error()})
		return
	}
	response := map[string]any{"message": result.Message}
	if result.DraftJSON != "" {
		if d, ok := catalog.validate(result.DraftJSON, req.Context); ok {
			response["draft"] = d
		} else {
			response["proposalError"] = "Could not verify the requested app, environment or template. Check the target and try again."
		}
	}
	if result.FieldsJSON != "" {
		if proposal == nil {
			response["proposalError"] = "Select a template before requesting form changes."
		} else {
			var fields []ValueFieldDTO
			d := json.NewDecoder(strings.NewReader(result.FieldsJSON))
			d.DisallowUnknownFields()
			err = d.Decode(&fields)
			if err == nil && d.Decode(&struct{}{}) != io.EOF {
				err = errors.New("invalid field JSON")
			}
			if err == nil {
				err = validateAssistantFields(fields, proposal.Before, paths)
			}
			if err != nil {
				response["proposalError"] = "The proposed form failed validation: " + err.Error()
			} else {
				proposal.Fields = fields
				response["proposal"] = proposal
			}
		}
	}
	recordAudit(ctx, h.auditor, "assistant.chat", req.Context.Project, req.Context.Page, audit.ResultSuccess, map[string]string{"provider": req.Provider})
	writeJSON(w, 200, response)
}

// Internal reads go through the same authenticated routes as the UI. The model
// cannot choose URLs, HTTP methods, headers, or arbitrary tools.
type assistantCapture struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (c *assistantCapture) Header() http.Header { return c.header }
func (c *assistantCapture) WriteHeader(n int) {
	if c.status == 0 {
		c.status = n
	}
}
func (c *assistantCapture) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = 200
	}
	if c.body.Len()+len(b) > 2<<20 {
		return 0, errors.New("context too large")
	}
	return c.body.Write(b)
}
func (h *assistantHandler) read(r *http.Request, path string, out any) error {
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, path, nil)
	req.Header = r.Header.Clone()
	req.Header.Del("Content-Type")
	capture := &assistantCapture{header: http.Header{}}
	h.mux.ServeHTTP(capture, req)
	if capture.status != 200 {
		return errors.New("resource unavailable")
	}
	return json.Unmarshal(capture.body.Bytes(), out)
}
func validAssistantContext(c assistantContext) bool {
	if len(c.Page) > 80 {
		return false
	}
	for _, s := range []string{c.Project, c.App, c.Template, c.Environment} {
		if s != "" && !assistantID.MatchString(s) {
			return false
		}
	}
	return (c.App == "" || c.Project != "") && (c.Environment == "" || c.App != "") && !(c.Template != "" && c.App != "")
}
func (h *assistantHandler) loadContext(r *http.Request, c assistantContext) (map[string]any, *assistantProposal, map[string]string, error) {
	if !validAssistantContext(c) {
		return nil, nil, nil, errors.New("invalid context")
	}
	resource := map[string]any{"selection": c, "scope": "metadata only; no configuration values or credentials"}
	if c.Template != "" {
		var detail TemplateDetailDTO
		base := "/api/v1/templates/" + url.PathEscape(c.Template)
		if err := h.read(r, base, &detail); err != nil {
			return nil, nil, nil, err
		}
		var effective EffectiveValuesDTO
		if err := h.read(r, base+"/effective-values", &effective); err != nil {
			return nil, nil, nil, err
		}
		paths := map[string]string{}
		valuePaths(effective.Values, "", paths, 0)
		before := detail.DeveloperValues
		if before == nil {
			before = []ValueFieldDTO{}
		}
		safe := append([]ValueFieldDTO{}, before...)
		for i := range safe {
			safe[i].Default = nil
		}
		for _, f := range before {
			if _, ok := paths[f.Path]; !ok {
				paths[f.Path] = f.Type
			}
			for _, m := range f.Mirrors {
				if _, ok := paths[m]; !ok {
					paths[m] = f.Type
				}
			}
		}
		revision := ""
		if h.templates.kubeClient != nil {
			_, v, err := kube.LoadTemplateOverrideRevision(r.Context(), h.templates.kubeClient, c.Template)
			if err != nil {
				return nil, nil, nil, err
			}
			revision = v
		}
		if c.IncludeUsage {
			var projects ProjectsResponse
			if err := h.read(r, "/api/v1/projects", &projects); err != nil {
				return nil, nil, nil, err
			}
			usage := []map[string]string{}
			complete := len(projects.Projects) <= 20
			for i, p := range projects.Projects {
				if i >= 20 {
					break
				}
				var apps AppListResponse
				if err := h.read(r, "/api/v1/projects/"+url.PathEscape(p.Name)+"/apps", &apps); err != nil {
					complete = false
					continue
				}
				for j, a := range apps.Apps {
					if j >= 100 {
						complete = false
						break
					}
					if a.Template.Name == c.Template {
						usage = append(usage, map[string]string{"project": p.Name, "app": a.Name, "version": a.Template.Version})
					}
					for _, component := range a.Components {
						if component.Template == c.Template {
							usage = append(usage, map[string]string{"project": p.Name, "app": a.Name, "component": component.Name, "version": component.TemplateVersion})
						}
					}
				}
			}
			resource["usage"] = map[string]any{"references": usage, "complete": complete, "scope": "accessible app and component chart references only; environment-specific version pins and inherited value impacts are not included"}
		}
		resource["template"] = map[string]any{"name": detail.Name, "version": detail.Version, "category": detail.Category, "developerValues": safe, "valuePaths": paths, "chartDefaultsAvailable": effective.ChartDefaultsAvailable}
		proposal := &assistantProposal{Template: c.Template, Revision: assistantDigest(map[string]any{"template": detail, "effective": effective}), OverrideRevision: revision, Before: before}
		return resource, proposal, paths, nil
	}
	if c.Project != "" {
		endpoint := "/api/v1/projects/" + url.PathEscape(c.Project)
		if c.App != "" {
			endpoint += "/apps/" + url.PathEscape(c.App)
		}
		var data map[string]any
		if err := h.read(r, endpoint, &data); err != nil {
			return nil, nil, nil, err
		}
		resource["resource"] = assistantMetadata(data)
		if c.Environment != "" {
			var env map[string]any
			if err := h.read(r, endpoint+"/environments/"+url.PathEscape(c.Environment), &env); err != nil {
				return nil, nil, nil, err
			}
			resource["environment"] = assistantMetadata(env)
		}
	} else if c.Page == "templates" || c.Page == "template-sources" || c.Page == "template-import" {
		var data TemplatesResponse
		if err := h.read(r, "/api/v1/templates", &data); err != nil {
			return nil, nil, nil, err
		}
		list := []map[string]string{}
		for i, t := range data.Templates {
			if i >= 100 {
				break
			}
			list = append(list, map[string]string{"name": t.Name, "version": t.Version, "category": t.Category})
		}
		resource["templates"] = list
	} else if strings.HasPrefix(c.Page, "settings/") {
		// Checking this admin-only read also enforces current org permissions.
		var authConfig map[string]any
		if err := h.read(r, "/api/v1/org/auth", &authConfig); err != nil {
			return nil, nil, nil, err
		}
		var setup OnboardingStatusResponse
		if err := h.read(r, "/api/v1/onboarding/status", &setup); err != nil {
			return nil, nil, nil, err
		}
		gates := []map[string]string{}
		for _, g := range setup.Gates {
			gates = append(gates, map[string]string{"key": g.Key, "status": g.Status})
		}
		resource["setup"] = map[string]any{"ready": setup.PlatformReady, "gates": gates}
	} else {
		var data map[string]any
		if err := h.read(r, "/api/v1/projects", &data); err != nil {
			return nil, nil, nil, err
		}
		resource["projects"] = assistantMetadata(data)
	}
	return resource, nil, nil, nil
}
func assistantDigest(v any) string {
	b, _ := json.Marshal(v)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Explicit metadata allowlist. Never recurse into arbitrary app values, config,
// envVars, secret references, credentials, repository URLs, or annotations.
func assistantMetadata(v any) any {
	switch x := v.(type) {
	case []any:
		out := []any{}
		for i, item := range x {
			if i >= 100 {
				break
			}
			out = append(out, assistantMetadata(item))
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for _, key := range []string{"name", "app", "environment", "project", "envName", "version", "type", "category", "deliveryMode", "template", "components", "environments", "projects", "apps", "enabled", "stateful", "previewEnabled"} {
			if value, ok := x[key]; ok {
				out[key] = assistantMetadata(value)
			}
		}
		return out
	case string:
		if len(x) > 256 {
			return x[:256]
		}
		return x
	case bool, float64:
		return x
	default:
		return nil
	}
}
func valuePaths(values map[string]any, prefix string, out map[string]string, depth int) {
	if depth > 12 {
		return
	}
	for key, value := range values {
		if len(out) >= 1000 {
			return
		}
		if strings.Contains(key, ".") || key == "__proto__" || key == "constructor" || key == "prototype" {
			continue
		}
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		switch v := value.(type) {
		case map[string]any:
			out[path] = "object"
			valuePaths(v, path, out, depth+1)
		case []any:
			out[path] = "array"
		case bool:
			out[path] = "boolean"
		case float64, int, int64:
			out[path] = "number"
		case string:
			out[path] = "string"
		default:
			out[path] = "unknown"
		}
	}
}
func validateAssistantFields(fields, before []ValueFieldDTO, paths map[string]string) error {
	if len(fields) == 0 || len(fields) > 100 {
		return errors.New("provide 1–100 fields; clearing the entire form must use the existing editor")
	}
	old := map[string]ValueFieldDTO{}
	for _, f := range before {
		old[f.Path] = f
	}
	for i := range fields {
		f := &fields[i]
		if len(f.Title) > 200 || len(f.Description) > 2000 || len(f.Pattern) > 256 || len(f.Options) > 100 || len(f.Mirrors) > 20 {
			return errors.New("field metadata exceeds limits")
		}
		if f.Default != nil {
			return errors.New("assistant proposals cannot set defaults")
		}
		if prior, ok := old[f.Path]; ok {
			f.Default = prior.Default
		}
		for _, p := range append([]string{f.Path}, f.Mirrors...) {
			if p == "" || len(p) > 250 {
				return errors.New("invalid field path")
			}
			for _, seg := range strings.Split(p, ".") {
				if seg == "" || seg == "__proto__" || seg == "constructor" || seg == "prototype" {
					return errors.New("invalid field path")
				}
			}
			if _, ok := paths[p]; !ok {
				return fmt.Errorf("unknown value path %q", p)
			}
		}
		kind := paths[f.Path]
		if kind == "number" && f.Type != "number" && f.Type != "" {
			return fmt.Errorf("%s must use number type", f.Path)
		}
		if kind == "boolean" && f.Type != "boolean" && f.Type != "" {
			return fmt.Errorf("%s must use boolean type", f.Path)
		}
	}
	return tpl.ValidateDeveloperValues(developerValuesFromDTO(fields))
}
func (h *assistantHandler) saveForm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Template         string          `json:"template"`
		Revision         string          `json:"revision"`
		OverrideRevision string          `json:"overrideRevision"`
		Fields           []ValueFieldDTO `json:"fields"`
	}
	if !decodeAssistant(w, r, &req) {
		return
	}
	if h.templates.kubeClient == nil {
		writeJSON(w, 503, errorResponse{Error: "template persistence is not configured"})
		return
	}
	_, fresh, paths, err := h.loadContext(r, assistantContext{Page: "templates", Template: req.Template})
	if err != nil || fresh == nil {
		writeJSON(w, 404, errorResponse{Error: "template is unavailable"})
		return
	}
	// The proposal is not a capability: authorization above is checked anew and
	// all fields are validated again, regardless of what the browser sends.
	for i := range req.Fields {
		req.Fields[i].Default = nil
	}
	if err = validateAssistantFields(req.Fields, fresh.Before, paths); err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return
	}
	if assistantDigest(req.Fields) == assistantDigest(fresh.Before) {
		writeJSON(w, 200, map[string]bool{"saved": true})
		return
	}
	if req.Revision != fresh.Revision || req.OverrideRevision != fresh.OverrideRevision {
		writeJSON(w, 409, errorResponse{Error: "template changed since this proposal; request and review a fresh proposal"})
		return
	}
	if err = kube.SaveTemplateForm(r.Context(), h.templates.kubeClient, req.Template, req.OverrideRevision, developerValuesToOverride(req.Fields)); err != nil {
		writeJSON(w, 409, errorResponse{Error: "form could not be saved; refresh and review a fresh proposal"})
		return
	}
	mirrorTemplateConfig(r.Context(), h.templates.mirror, h.templates.logger, "assistant template form "+req.Template)
	recordAudit(r.Context(), h.auditor, "assistant.template_form.save", "", req.Template, audit.ResultSuccess, nil)
	writeJSON(w, 200, map[string]bool{"saved": true})
}

// Explicit org settings supersede environment credentials. Never fall back
// to an unrelated key if the selected backend is unavailable.
func (h *assistantHandler) activeConfig(ctx context.Context) assistant.Config {
	if h.org == nil {
		return h.config
	}
	org, err := h.org.GetOrg(ctx)
	if err != nil || org == nil {
		return assistant.Config{}
	}
	if org.AI == nil {
		return h.config
	}
	ai := org.AI
	if h.credentials == nil || ai.Model == "" || (ai.Provider != "openai" && ai.Provider != "claude") || ai.CredentialRef != "ai-"+ai.Provider {
		return assistant.Config{}
	}
	data, err := h.credentials.LoadPlatformCredentials(ctx, ai.CredentialRef)
	if err != nil || len(data["apiKey"]) == 0 {
		return assistant.Config{}
	}
	cfg := h.config
	cfg.Providers = []assistant.Provider{{Name: ai.Provider, Model: ai.Model, Key: string(data["apiKey"])}}
	return cfg
}
