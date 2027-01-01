package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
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
	scopes := map[string]string{}
	if rh.projectStore == nil {
		for _, n := range collectProjects(org.RoleBindings) {
			scopes[n] = ""
		}
	} else {
		list, err := rh.projectStore.List(ctx)
		if err != nil {
			unavailable()
			return nil, false
		}
		for _, p := range list {
			scopes[p.Metadata.Name] = p.Spec.DisplayName
		}
	}
	projects := []catalogProject{}
	for scope, displayName := range scopes {
		var canManage, canDevelop bool
		if tok := tokenFromContext(ctx); tok != nil {
			canDevelop = rbac.RoleLevel(rbac.Role(tok.Role)) >= rbac.RoleLevel(rbac.RoleDeveloper)
			canManage = rbac.RoleLevel(rbac.Role(tok.Role)) >= rbac.RoleLevel(rbac.RoleProjectAdmin)
			if tok.Project != scope || rbac.RoleLevel(rbac.Role(tok.Role)) < rbac.RoleLevel(rbac.RoleViewer) {
				continue
			}
		} else {
			sess := sessionFromContext(ctx)
			identity := rbac.Identity{Username: sess.Username, Groups: sess.Groups}
			ok, err := rh.authorizer().Authorize(ctx, identity, scope, rbac.RoleViewer)
			if err != nil {
				unavailable()
				return nil, false
			}
			if !ok {
				continue
			}
			allowed, err := rh.authorizer().Authorize(ctx, identity, scope, rbac.RoleProjectAdmin)
			if err != nil {
				unavailable()
				return nil, false
			}
			canManage = allowed
			canDevelop = canManage
			if !canManage {
				allowed, err = rh.authorizer().Authorize(ctx, identity, scope, rbac.RoleDeveloper)
				if err != nil {
					unavailable()
					return nil, false
				}
				canDevelop = allowed
			}
		}
		input := product.LegacyImportInput{Organization: org}
		if rh.kubeClient != nil {
			input, err = product.LoadLegacyScopeCatalog(ctx, rh.kubeClient, scope)
		} else {
			input.Apps, err = rh.appHandler.appStore.ListApps(ctx, scope)
			// The local runtime allocates the app bucket on the first write.
			var missing *domain.NotFoundError
			if rh.projectStore != nil && errors.As(err, &missing) {
				err = nil
			}
		}
		if err != nil {
			unavailable()
			return nil, false
		}
		// The import plan projects one catalog entry per app. Keep a stored
		// project discoverable until the first app replaces this empty entry.
		// RBAC bindings alone do not establish a project.
		if rh.projectStore != nil && len(input.Apps) == 0 {
			projects = append(projects, catalogProject{
				CanManage: canManage, CanDevelop: canDevelop,
				ID: product.LegacyProjectID(scope, ""), Name: scope, DisplayName: displayName,
				SourceProject: scope, Services: []product.CatalogService{},
			})
			continue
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
		for _, entry := range product.Catalog(plan) {
			entry.CanManage = canManage
			entry.CanDevelop = canDevelop
			projects = append(projects, entry)
		}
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
			if id := r.PathValue("serviceID"); id != "" {
				service, err := product.FindService(p, id)
				if err != nil || service.ID != id {
					writeJSON(w, 404, errorResponse{Error: "service not found"})
					return
				}
				r.SetPathValue("sourceComponent", service.SourceComponent)
			}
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
