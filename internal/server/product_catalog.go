package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/product"
	"github.com/suparcloud/suparship/internal/rbac"
)

type catalogProject = product.CatalogProject

func (rh *rbacHandler) visibleProjects(w http.ResponseWriter, r *http.Request) ([]catalogProject, bool) {
	ctx := r.Context()
	unavailable := func() { writeJSON(w, 503, errorResponse{Error: "project inventory unavailable"}) }
	w.Header().Set("Cache-Control", "private, no-store")
	org, err := rh.orgStore.GetOrg(ctx)
	if err != nil || org == nil {
		unavailable()
		return nil, false
	}
	scopes := map[string]bool{}
	if rh.projectStore == nil {
		for _, n := range collectProjects(org.RoleBindings) {
			scopes[n] = true
		}
	} else {
		list, err := rh.projectStore.List(ctx)
		if err != nil {
			unavailable()
			return nil, false
		}
		for _, p := range list {
			scopes[p.Metadata.Name] = true
		}
	}
	projects := []catalogProject{}
	for scope := range scopes {
		if tok := tokenFromContext(ctx); tok != nil {
			if tok.Project != scope || rbac.RoleLevel(rbac.Role(tok.Role)) < rbac.RoleLevel(rbac.RoleViewer) {
				continue
			}
		} else {
			sess := sessionFromContext(ctx)
			ok, err := rh.authorizer().Authorize(ctx, rbac.Identity{Username: sess.Username, Groups: sess.Groups}, scope, rbac.RoleViewer)
			if err != nil {
				unavailable()
				return nil, false
			}
			if !ok {
				continue
			}
		}
		input := product.LegacyImportInput{Organization: org}
		if rh.kubeClient != nil {
			input, err = product.LoadLegacyScopeCatalog(ctx, rh.kubeClient, scope)
		} else {
			input.Apps, err = rh.appHandler.appStore.ListApps(ctx, scope)
		}
		if err != nil {
			unavailable()
			return nil, false
		}
		for _, a := range input.Apps {
			if a == nil || a.ProjectName != scope {
				unavailable()
				return nil, false
			}
		}
		plan, err := product.PlanLegacyImport(input)
		if err != nil {
			unavailable()
			return nil, false
		}
		projects = append(projects, product.Catalog(plan)...)
	}
	return projects, true
}

// Resolve the stable ID only within the caller's visible inventory. The
// source scope remains the authorization boundary for project tokens.
func (rh *rbacHandler) projectPreviews(role rbac.Role, next http.HandlerFunc) http.HandlerFunc {
	return rh.auth.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		projects, ok := rh.visibleProjects(w, r)
		if !ok {
			return
		}
		id := r.PathValue("projectID")
		for _, p := range projects {
			if p.ID != id || p.SourceProject == "" || p.SourceApp == "" {
				continue
			}
			r.SetPathValue("project", p.SourceProject)
			r.SetPathValue("app", p.SourceApp)
			rh.authorizeProject(role, p.SourceProject, next, w, r.WithContext(kube.WorkspaceWrite(r.Context())))
			return
		}
		writeJSON(w, 404, errorResponse{Error: "project not found"})
	})
}

func (rh *rbacHandler) handleProductCatalog(w http.ResponseWriter, r *http.Request) {
	projects, ok := rh.visibleProjects(w, r)
	if !ok {
		return
	}
	product.SortCatalog(projects)
	key := r.PathValue("project")
	if key == "" {
		writeJSON(w, 200, map[string]any{"projects": projects})
		return
	}
	p, err := product.FindProject(projects, key)
	if errors.Is(err, product.ErrAmbiguous) {
		writeJSON(w, 409, errorResponse{Error: err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, 404, errorResponse{Error: "project not found"})
		return
	}
	service := r.PathValue("service")
	if service == "" {
		if strings.HasSuffix(r.URL.Path, "/services") {
			writeJSON(w, 200, map[string]any{"services": p.Services})
			return
		}
		writeJSON(w, 200, p)
		return
	}
	match, err := product.FindService(p, service)
	if errors.Is(err, product.ErrAmbiguous) {
		writeJSON(w, 409, errorResponse{Error: err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, 404, errorResponse{Error: "service not found"})
		return
	}
	writeJSON(w, 200, match)
}
