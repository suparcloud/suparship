package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/suparcloud/suparship/internal/product"
	"github.com/suparcloud/suparship/internal/rbac"
)

type catalogProject = product.CatalogProject

func (rh *rbacHandler) handleProductCatalog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	unavailable := func() { writeJSON(w, 503, errorResponse{Error: "project inventory unavailable"}) }
	w.Header().Set("Cache-Control", "private, no-store")
	org, err := rh.orgStore.GetOrg(ctx)
	if err != nil || org == nil {
		unavailable()
		return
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
			return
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
				return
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
			return
		}
		for _, a := range input.Apps {
			if a == nil || a.ProjectName != scope {
				unavailable()
				return
			}
		}
		plan, err := product.PlanLegacyImport(input)
		if err != nil {
			unavailable()
			return
		}
		projects = append(projects, product.Catalog(plan)...)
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
