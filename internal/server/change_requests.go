package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/rbac"
)

type changeRequestHandler struct {
	service *changerequest.Service
	manager *changerequest.Manager
	rbac    *rbacHandler
}

func (h *changeRequestHandler) register(mux *http.ServeMux) {
	base := "/api/v1/projects/{project}/apps/{app}/environments/{environment}/change-requests"
	view := h.rbac.requireRole(rbac.RoleViewer, ProjectFromPathValue("project"))
	edit := h.rbac.requireRole(rbac.RoleProjectAdmin, ProjectFromPathValue("project"))
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" "+base+"/services/{service}/preview", edit(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.servicePreview })))
	}
	mux.HandleFunc("GET "+base, view(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.list })))
	mux.HandleFunc("POST "+base, edit(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.create })))
	mux.HandleFunc("GET "+base+"/{id}", view(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.get })))
	mux.HandleFunc("PATCH "+base+"/{id}", edit(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.edit })))
	mux.HandleFunc("POST "+base+"/apply", edit(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.apply })))
	for _, action := range []string{"reviews", "refresh", "merge", "close", "apply-reviewed"} {
		mux.HandleFunc("POST "+base+"/{id}/"+action, edit(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.action(action) })))
	}
	mux.HandleFunc("POST /api/v1/change-reviews/identity", h.rbac.auth.requireAuth(h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.link })))
	mux.HandleFunc("POST /api/v1/change-reviews/github-webhook", h.dynamic(func(h *changeRequestHandler) http.HandlerFunc { return h.webhook }))
}
func (h *changeRequestHandler) scope(w http.ResponseWriter, r *http.Request) (changerequest.Scope, bool) {
	s, ok := h.service.Config.Scope(r.PathValue("project"), r.PathValue("app"), r.PathValue("environment"))
	if !ok {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "optional reviews are not enabled for this app/environment"})
	}
	return s, ok
}
func reviewDecode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil {
		writeJSON(w, 400, errorResponse{Error: "invalid request body"})
		return false
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		writeJSON(w, 400, errorResponse{Error: "expected one JSON object"})
		return false
	}
	return true
}
func (h *changeRequestHandler) human(w http.ResponseWriter, r *http.Request) bool {
	if tokenFromContext(r.Context()) != nil {
		writeJSON(w, 403, errorResponse{Error: "change reviews require a human session"})
		return false
	}
	return true
}
func (h *changeRequestHandler) locked(w http.ResponseWriter, r *http.Request, fn func(context.Context) error) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	unlock, e := h.service.Store.Lock(ctx, fmt.Sprintf("http-%d", time.Now().UnixNano()))
	if e != nil {
		writeJSON(w, 409, errorResponse{Error: e.Error()})
		return
	}
	defer unlock()
	if h.service.CheckCurrent != nil {
		if e = h.service.CheckCurrent(ctx); e != nil {
			writeJSON(w, 409, errorResponse{Error: e.Error()})
			return
		}
	}
	if e = fn(ctx); e != nil {
		writeJSON(w, 409, errorResponse{Error: e.Error()})
	}
}
func (h *changeRequestHandler) list(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scope(w, r)
	if !ok {
		return
	}
	all, e := h.service.Store.List(r.Context())
	if e != nil {
		writeJSON(w, 500, errorResponse{Error: "cannot read change requests"})
		return
	}
	out := []*changerequest.Request{}
	for _, cr := range all {
		if cr.Scope.Key() == scope.Key() && !(cr.PreviewOnly && (cr.State == "preview" || cr.State == "closed")) {
			out = append(out, cr)
		}
	}
	id, _ := h.service.Identity(r.Context(), sessionFromContext(r.Context()).Username)
	sess := sessionFromContext(r.Context())
	canEdit, _ := h.rbac.authorizer().Authorize(r.Context(), rbac.Identity{Username: sess.Username, Groups: sess.Groups}, scope.Project, rbac.RoleProjectAdmin)
	writeJSON(w, 200, map[string]any{"requireApproval": h.service.Config.RequireApproval, "scope": scope, "identity": id, "requests": out, "canEdit": canEdit && tokenFromContext(r.Context()) == nil})
}
func (h *changeRequestHandler) request(w http.ResponseWriter, r *http.Request) (*changerequest.Request, bool) {
	scope, ok := h.scope(w, r)
	if !ok {
		return nil, false
	}
	cr, e := h.service.Store.Get(r.Context(), r.PathValue("id"))
	if e != nil || cr.Scope.Key() != scope.Key() || (cr.PreviewOnly && cr.State != "merged" && cr.Author.User != sessionFromContext(r.Context()).Username) {
		writeJSON(w, 404, errorResponse{Error: "change request not found"})
		return nil, false
	}
	return cr, true
}
func (h *changeRequestHandler) get(w http.ResponseWriter, r *http.Request) {
	if cr, ok := h.request(w, r); ok {
		writeJSON(w, 200, cr)
	}
}
func (h *changeRequestHandler) compareServices(ctx context.Context, w http.ResponseWriter, target changerequest.Scope, drafts []changerequest.ComponentDraft) {
	result, err := h.service.PreviewComponents(ctx, target, drafts)
	if err != nil {
		writeJSON(w, 409, errorResponse{Error: err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"argoApplication": target.ArgoApplication, "head": result.Head, "checkedAt": result.CheckedAt, "desiredDiff": result.DesiredDiff, "diff": result.Diff})
}

func (h *changeRequestHandler) create(w http.ResponseWriter, r *http.Request) {
	if !h.human(w, r) {
		return
	}
	scope, ok := h.scope(w, r)
	if !ok {
		return
	}
	var body struct {
		Components   []changerequest.ComponentDraft `json:"components"`
		Preview      bool                           `json:"preview"`
		Title        string                         `json:"title"`
		Patch        changerequest.Patch            `json:"patch"`
		Values       *changerequest.Patch           `json:"values"`
		ValuesBefore *map[string]any                `json:"valuesBefore"`
		Component    *string                        `json:"component"`
	}
	if !reviewDecode(w, r, &body) {
		return
	}

	if body.Components != nil {
		if body.Values != nil || body.ValuesBefore != nil || body.Patch != nil || body.Component != nil {
			writeJSON(w, 400, errorResponse{Error: "cannot mix component edits with individual values"})
			return
		}
		if !body.Preview {
			h.locked(w, r, func(ctx context.Context) error {
				cr, err := h.service.CreateComponents(ctx, scope, sessionFromContext(ctx).Username, body.Title, body.Components)
				if err != nil {
					return err
				}
				writeJSON(w, 202, cr)
				return nil
			})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		if len(body.Components) == 0 {
			writeJSON(w, 400, errorResponse{Error: "provide service edits"})
			return
		}
		target, err := h.previewTarget(ctx, scope, body.Components[0].Component)
		if err != nil {
			writeJSON(w, 409, errorResponse{Error: err.Error()})
			return
		}
		h.compareServices(ctx, w, target, body.Components)
		return
	}
	if body.Preview {
		if body.Values == nil || body.ValuesBefore == nil || body.Patch != nil || body.Component == nil || *body.Component != scope.Component {
			writeJSON(w, 400, errorResponse{Error: "preview requires matching component and saved values"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		target, err := h.previewTarget(ctx, scope, scope.Component)
		if err != nil {
			writeJSON(w, 409, errorResponse{Error: err.Error()})
			return
		}
		// A migrated target is valid for comparison only. Use the disposable
		// sibling preview flow instead of recording a new review destination.
		if target != scope {
			h.compareServices(ctx, w, target, []changerequest.ComponentDraft{{Component: scope.Component, Before: *body.ValuesBefore, Values: *body.Values}})
			return
		}
		cr, err := h.service.Preview(ctx, scope, sessionFromContext(ctx).Username, body.Title, *body.Values, *body.ValuesBefore)
		if err != nil {
			writeJSON(w, 409, errorResponse{Error: err.Error()})
			return
		}
		writeJSON(w, 200, cr)
		return
	}
	h.locked(w, r, func(ctx context.Context) error {
		var cr *changerequest.Request
		var e error
		if body.ValuesBefore != nil || body.Component != nil || body.Values != nil {
			if body.ValuesBefore == nil || body.Component == nil || *body.Component != scope.Component {
				return fmt.Errorf("draft component does not match the configured review scope")
			}
			if body.Values != nil {
				if body.Patch != nil {
					return fmt.Errorf("supply values or patch, not both")
				}
				cr, e = h.service.CreateValues(ctx, scope, sessionFromContext(r.Context()).Username, body.Title, *body.Values, *body.ValuesBefore)
			} else {
				cr, e = h.service.CreateFromValues(ctx, scope, sessionFromContext(r.Context()).Username, body.Title, body.Patch, *body.ValuesBefore)
			}
		} else {
			cr, e = h.service.Create(ctx, scope, sessionFromContext(r.Context()).Username, body.Title, body.Patch)
		}
		if e != nil {
			return e
		}
		writeJSON(w, 202, cr)
		return nil
	})
}
func (h *changeRequestHandler) action(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.human(w, r) {
			return
		}
		var body struct {
			Head     string `json:"head"`
			Compared string `json:"compared"`
			Verdict  string `json:"verdict"`
		}
		if !reviewDecode(w, r, &body) {
			return
		}
		h.locked(w, r, func(ctx context.Context) error {
			cr, ok := h.request(w, r)
			if !ok {
				return nil
			}
			var e error
			actor := sessionFromContext(ctx).Username
			if cr.PreviewOnly && (cr.State != "preview" || cr.Author.User != actor || (action != "apply-reviewed" && action != "close")) {
				return fmt.Errorf("preview is private to its author")
			}
			switch action {
			case "apply-reviewed":
				e = h.service.ApplyReviewed(ctx, cr, body.Head, actor, body.Compared)
			case "reviews":
				e = h.service.ReviewAs(ctx, cr, rbac.Identity{Username: sessionFromContext(ctx).Username, Groups: sessionFromContext(ctx).Groups}, body.Head, body.Verdict)
			case "merge":
				e = h.service.Merge(ctx, cr, body.Head)
			case "close":
				e = h.service.Close(ctx, cr)
				if e == nil {
					cr.ClosedBy = actor
					e = h.service.Store.Save(ctx, cr)
				}
			case "refresh":
				e = h.service.Refresh(ctx, cr)
			}
			if e != nil {
				cr.Error = e.Error()
				cr.Ready = false
				_ = h.service.Store.Save(ctx, cr)
				return e
			}
			writeJSON(w, 200, cr)
			return nil
		})
	}
}
func (h *changeRequestHandler) link(w http.ResponseWriter, r *http.Request) {
	if !h.human(w, r) {
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if !reviewDecode(w, r, &body) {
		return
	}
	if len(body.Token) < 10 {
		writeJSON(w, 400, errorResponse{Error: "a GitHub user token is required"})
		return
	}
	id, e := h.service.GitHub.VerifyUser(r.Context(), body.Token)
	if e != nil {
		writeJSON(w, 400, errorResponse{Error: "GitHub account verification failed"})
		return
	}
	id.User = sessionFromContext(r.Context()).Username
	if e = h.service.Store.Link(r.Context(), id); e != nil {
		writeJSON(w, 409, errorResponse{Error: e.Error()})
		return
	}
	writeJSON(w, 200, id)
}
func (h *changeRequestHandler) apply(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.scope(w, r)
	if !ok {
		return
	}
	var body struct {
		Patch changerequest.Patch `json:"patch"`
	}
	if !reviewDecode(w, r, &body) {
		return
	}
	if e := changerequest.ValidatePatch(body.Patch); e != nil {
		writeJSON(w, 400, errorResponse{Error: e.Error()})
		return
	}
	a, e := h.service.Apps.GetApp(r.Context(), scope.Project, scope.App)
	if e != nil {
		writeJSON(w, 404, errorResponse{Error: "app not found"})
		return
	}
	changerequest.Apply(a, scope, body.Patch)
	var req map[string]any
	if changerequest.UsesComponentValues(a, scope) {
		req = map[string]any{"envComponentValues": map[string]any{scope.Environment: a.Spec.EnvironmentDefaults[scope.Environment].ComponentValues}}
	} else {
		req = map[string]any{"envRawValues": map[string]any{scope.Environment: a.Spec.EnvironmentDefaults[scope.Environment].RawValues}}
	}
	b, _ := json.Marshal(req)
	r.Body = io.NopCloser(bytes.NewReader(b))
	h.rbac.appHandler.handleUpdateApp(w, r)
}
func (h *changeRequestHandler) webhook(w http.ResponseWriter, r *http.Request) {
	secret, e := changerequest.Credential(h.service.Config.WebhookSecret, h.service.Config.WebhookSecretFile)
	if e != nil {
		writeJSON(w, 503, errorResponse{Error: "webhook unavailable"})
		return
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if e != nil {
		w.WriteHeader(413)
		return
	}
	sig, e := hex.DecodeString(strings.TrimPrefix(r.Header.Get("X-Hub-Signature-256"), "sha256="))
	mac := hmac.New(sha256.New, bytes.TrimSpace(secret))
	_, _ = mac.Write(body)
	if e != nil || !hmac.Equal(sig, mac.Sum(nil)) {
		w.WriteHeader(401)
		return
	}
	var event struct {
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
		Installation struct {
			ID int64 `json:"id"`
		} `json:"installation"`
	}
	if json.Unmarshal(body, &event) != nil || event.Repository.FullName != h.service.Config.Repository || event.Installation.ID != h.service.Config.InstallationID {
		w.WriteHeader(400)
		return
	}
	// A coalescing wake-up only: the worker fetches authoritative state. Replayed
	// deliveries have no direct mutation or duplicate side effect.
	select {
	case h.rbac.reviewWake <- struct{}{}:
	default:
	}
	w.WriteHeader(202)
}
func (s *Server) StartChangeReviewLoop(ctx context.Context) {
	if s.reviews == nil && s.reviewManager == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			if s.reviewManager != nil {
				s.reviewManager.RunOnce(ctx)
			} else {
				s.reviews.RunOnce(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-s.reviewWake:
			}
		}
	}()
}

func (h *changeRequestHandler) edit(w http.ResponseWriter, r *http.Request) {
	if !h.human(w, r) {
		return
	}
	var body struct {
		Head   string               `json:"head"`
		Title  string               `json:"title"`
		Patch  changerequest.Patch  `json:"patch"`
		Values *changerequest.Patch `json:"values"`
	}
	if !reviewDecode(w, r, &body) {
		return
	}
	h.locked(w, r, func(ctx context.Context) error {
		cr, ok := h.request(w, r)
		if !ok {
			return nil
		}
		var err error
		if body.Values != nil {
			if body.Patch != nil {
				return fmt.Errorf("supply values or patch, not both")
			}
			err = h.service.EditValues(ctx, cr, sessionFromContext(r.Context()).Username, body.Head, body.Title, *body.Values)
		} else {
			err = h.service.Edit(ctx, cr, sessionFromContext(r.Context()).Username, body.Head, body.Title, body.Patch)
		}
		if err != nil {
			return err
		}
		writeJSON(w, 202, cr)
		return nil
	})
}
