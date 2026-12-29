package server

import (
	"context"
	"net/http"
	"time"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/rbac"
)

func (h *changeRequestHandler) registerSettings(mux *http.ServeMux) {
	org := h.rbac.auth.requireAuth
	mux.HandleFunc("GET /api/v1/org/change-reviews", org(h.rbac.requireOrgAdmin(h.organizationSettings)))
	mux.HandleFunc("PUT /api/v1/org/change-reviews", org(h.rbac.requireOrgAdmin(h.organizationSettings)))
	path := "/api/v1/projects/{project}/apps/{app}/environments/{environment}/change-review-settings"
	mux.HandleFunc("GET "+path, h.rbac.requireRole(rbac.RoleViewer, ProjectFromPathValue("project"))(h.scopeSettings))
	mux.HandleFunc("PUT "+path, h.rbac.requireRole(rbac.RoleProjectAdmin, ProjectFromPathValue("project"))(h.scopeSettings))
}
func (h *changeRequestHandler) organizationSettings(w http.ResponseWriter, r *http.Request) {
	if !h.human(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if r.Method == "PUT" {
		if h.manager.Connections != nil {
			var in struct {
				ArgoAPI   *changerequest.ArgoAPIReference `json:"argoAPI"`
				Version   string                          `json:"version"`
				PublicURL string                          `json:"publicURL"`
			}
			if !reviewDecode(w, r, &in) {
				return
			}
			if e := h.manager.VerifyWithArgo(ctx, in.Version, in.PublicURL, in.ArgoAPI); e != nil {
				writeJSON(w, 409, errorResponse{Error: e.Error()})
				return
			}
		} else {
			var in changerequest.OrganizationUpdate
			if !reviewDecode(w, r, &in) {
				return
			}
			if e := h.manager.SaveOrganization(ctx, in); e != nil {
				writeJSON(w, 409, errorResponse{Error: e.Error()})
				return
			}
		}
	}
	out, e := h.manager.Organization(ctx)
	if e != nil {
		writeJSON(w, 503, errorResponse{Error: e.Error()})
		return
	}
	writeJSON(w, 200, out)
}
func (h *changeRequestHandler) scopeSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	if r.Method == "PUT" {
		if !h.human(w, r) {
			return
		}
		var in changerequest.ScopeSettings
		if !reviewDecode(w, r, &in) {
			return
		}
		// The authorization target always comes from the URL, never the payload.
		in.Scope.Project = r.PathValue("project")
		in.Scope.App = r.PathValue("app")
		in.Scope.Environment = r.PathValue("environment")
		if e := h.manager.SaveScope(ctx, in); e != nil {
			writeJSON(w, 409, errorResponse{Error: e.Error()})
			return
		}
	}
	out, e := h.manager.Scope(ctx, r.PathValue("project"), r.PathValue("app"), r.PathValue("environment"))
	if e != nil {
		writeJSON(w, 503, errorResponse{Error: e.Error()})
		return
	}
	sess := sessionFromContext(r.Context())
	out.CanEdit, _ = h.rbac.authorizer().Authorize(ctx, rbac.Identity{Username: sess.Username, Groups: sess.Groups}, r.PathValue("project"), rbac.RoleProjectAdmin)
	out.CanEdit = out.CanEdit && tokenFromContext(r.Context()) == nil
	writeJSON(w, 200, out)
}

// Resolve a fresh immutable service for each HTTP request. A second version
// check under the mutation lease prevents an in-flight request using old setup.
func (h *changeRequestHandler) dynamic(fn func(*changeRequestHandler) http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.manager == nil {
			fn(h)(w, r)
			return
		}
		s, e := h.manager.Service(r.Context())
		if e != nil {
			writeJSON(w, 503, errorResponse{Error: "cannot load review settings"})
			return
		}
		if s == nil {
			writeJSON(w, 404, errorResponse{Error: "optional reviews are not configured for this organization"})
			return
		}
		snapshot := *h
		snapshot.service = s
		fn(&snapshot)(w, r)
	}
}
