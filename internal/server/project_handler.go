package server

// project_handler.go — project CRUD handlers
//
// Endpoints:
//
//	POST /api/v1/projects         — create a new project (org_admin only)
//	DELETE /api/v1/projects/{p}   — delete a project    (org_admin only)
//
// List and detail are served by org.go (handleGetProjects / handleGetProject).

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/suparcloud/suparship/internal/audit"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
)

// projectNameRE allows lowercase letters, digits, and hyphens; must start with
// a letter; max 48 characters (fits safely in Kubernetes label values and
// namespace names after adding environment suffixes).
var projectNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,46}[a-z0-9]$`)

// ── POST /api/v1/projects ─────────────────────────────────────────────────────

type createProjectRequest struct {
	ProvisionDelivery bool   `json:"provisionDelivery,omitempty"`
	Name              string `json:"name"`
	DisplayName       string `json:"displayName,omitempty"`
	Description       string `json:"description,omitempty"`
	Connect           bool   `json:"connect,omitempty"`
}

func (rh *rbacHandler) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	if rh.projectStore == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "project store not configured"})
		return
	}

	var req createProjectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid request body"})
		return
	}

	if req.Name == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "name is required"})
		return
	}
	if !projectNameRE.MatchString(req.Name) {
		writeJSON(w, http.StatusBadRequest, errorResponse{
			Error: "use 2–48 lowercase letters, digits, or hyphens. Start with a letter and end with a letter or digit",
		})
		return
	}

	var missing *domain.NotFoundError
	if _, err := rh.projectStore.Get(r.Context(), req.Name); err == nil {
		writeJSON(w, http.StatusConflict, errorResponse{Error: "project already exists"})
		return
	} else if !errors.As(err, &missing) {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "could not check existing projects"})
		return
	}
	exists := false
	for _, checker := range []ProjectNameChecker{rh.argoProjects, rh.gitProjects} {
		if checker != nil {
			taken, err := checker.ProjectExists(r.Context(), req.Name)
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "could not verify project name in GitOps or Argo CD"})
				return
			}
			exists = exists || taken
		}
	}
	if exists && !req.Connect {
		writeJSON(w, http.StatusConflict, errorResponse{Error: "project name already exists in GitOps or Argo CD"})
		return
	}
	if req.Connect && !exists {
		writeJSON(w, http.StatusConflict, errorResponse{Error: "external project no longer exists. Check the name and try again."})
		return
	}

	p := &project.Project{
		APIVersion: project.CurrentAPIVersion,
		Kind:       project.ProjectKind,
		Metadata:   project.ProjectMeta{Name: req.Name, Connected: req.Connect},
		Spec: project.ProjectSpec{
			DisplayName: req.DisplayName,
			Description: req.Description,
			// Environments intentionally empty — inherited from org defaults.
			Environments: []project.Environment{},
			Services:     []project.Service{},
		},
	}

	if err := rh.projectStore.Create(r.Context(), p); err != nil {
		if apierrors.IsAlreadyExists(err) || errors.Is(err, project.ErrAlreadyExists) {
			writeJSON(w, http.StatusConflict, errorResponse{Error: "project already exists"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to create project: " + err.Error()})
		return
	}

	if req.ProvisionDelivery && !req.Connect && rh.appHandler != nil {
		publisher := rh.appHandler.gitOpsPublisher
		if h, ok := publisher.(*PublisherHolder); ok {
			h.mu.RLock()
			defer h.mu.RUnlock()
			publisher = h.p
		}
		if provisioner, ok := publisher.(interface {
			EnsureDeliveryProject(context.Context, string) error
		}); ok {
			if err := provisioner.EnsureDeliveryProject(r.Context(), req.Name); err != nil {
				slog.Warn("Kargo provisioning deferred until pipeline publish", "project", req.Name, "error", err)
			}
		}
	}
	recordAudit(r.Context(), rh.auditor, "project.create", req.Name, req.Name, audit.ResultSuccess, nil)

	writeJSON(w, http.StatusCreated, ProjectDTO{
		Name:        p.Metadata.Name,
		DisplayName: p.Spec.DisplayName,
		Description: p.Spec.Description,
	})
}

// ── DELETE /api/v1/projects/{project} ────────────────────────────────────────

func (rh *rbacHandler) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if rh.projectStore == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "project store not configured"})
		return
	}

	projectName := r.PathValue("project")

	proj, err := rh.projectStore.Get(r.Context(), projectName)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "project not found"})
		return
	}
	var apps []*domain.App
	var missing *domain.NotFoundError
	ah := rh.appHandler
	if ah != nil && ah.appStore != nil {
		apps, err = ah.appStore.ListApps(r.Context(), projectName)
		if err != nil && !errors.As(err, &missing) {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to list project apps"})
			return
		}
		if rh.kubeClient != nil {
			guard := kube.NewK8sAppStore(rh.kubeClient)
			for _, app := range apps {
				if err := guard.CheckDelete(r.Context(), projectName, app.Name); err != nil {
					writeJSON(w, http.StatusConflict, errorResponse{Error: "Resolve project migrations or publications before deleting this project."})
					return
				}
			}
		}
	}
	var plan gitops.DeletionPlan
	cleaner, _ := rh.gitProjects.(projectCleaner)
	if cleaner != nil && r.URL.Query().Get("detach") != "true" {
		plan, err = cleaner.ProjectCleanup(r.Context(), projectName, "apps", r.URL.Query().Get("revision"))
		if err != nil {
			slog.Warn("project cleanup failed", "project", projectName, "error", err)
			writeJSON(w, http.StatusConflict, errorResponse{Error: "GitOps cleanup failed or the repository changed. Review the deletion again."})
			return
		}
	}
	if ah != nil && ah.appStore != nil {
		for _, app := range apps {
			if app.LegacyService {
				continue
			}
			if err := ah.appStore.DeleteApp(r.Context(), projectName, app.Name); err != nil && !errors.As(err, &missing) {
				writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to remove app from Suparship"})
				return
			}
		}
	}
	if err := rh.projectStore.Delete(r.Context(), projectName); err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to remove project from Suparship"})
		return
	}

	// Also remove any project-scoped role bindings from the org config so the
	// deleted project doesn't linger in the RBAC list.
	org, err := rh.orgStore.GetOrg(r.Context())
	if err == nil {
		bindings := org.RoleBindings[:0]
		for _, rb := range org.RoleBindings {
			if rb.Project != projectName {
				bindings = append(bindings, rb)
			}
		}
		org.RoleBindings = bindings
		_ = rh.orgStore.SaveOrg(r.Context(), org) // best-effort; project is already deleted
	}

	if !proj.Metadata.Connected && plan.AppProject != "" && len(plan.Keep) == 0 {
		if argo, ok := rh.argoProjects.(projectPruneGate); ok {
			go rh.finishProjectCleanup(cleaner, argo, projectName, plan.Revision)
		}
	}
	recordAudit(r.Context(), rh.auditor, "project.delete", projectName, projectName, audit.ResultSuccess, nil)

	w.WriteHeader(http.StatusNoContent)
}

// ── requireOrgAdminForProject ─────────────────────────────────────────────────
// Middleware used by project-create and project-delete which are org-admin ops.

func (rh *rbacHandler) orgAdminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Project-scoped API tokens are never org admins, regardless of who
		// minted them.
		if tokenFromContext(r.Context()) != nil {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "org_admin role required"})
			return
		}
		sess := sessionFromContext(r.Context())
		id := rbac.Identity{Username: sess.Username, Groups: sess.Groups}
		allowed, err := rh.authorizer().Authorize(r.Context(), id, "*", rbac.RoleOrgAdmin)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to load org"})
			return
		}
		if !allowed {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "org_admin role required"})
			return
		}
		next(w, r)
	}
}

func (rh *rbacHandler) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	name, svc := r.PathValue("project"), r.PathValue("service")
	deleteService(w, r, rh.serviceHandler.projectStore, name, svc, rh.auditor)
}

func deleteService(w http.ResponseWriter, r *http.Request, store project.Store, name, svc string, auditor audit.Auditor) {
	err := project.DeleteService(r.Context(), store, name, svc)
	var missing *domain.NotFoundError
	switch {
	case errors.As(err, &missing):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: err.Error()})
	case apierrors.IsConflict(err):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "project changed, retry service deletion"})
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to delete service"})
	default:
		recordAudit(r.Context(), auditor, "service.delete", name, svc, audit.ResultSuccess, nil)
		w.WriteHeader(http.StatusNoContent)
	}
}

type projectPruneGate interface {
	CanRemoveProject(context.Context, string) (bool, error)
}

// Keep the AppProject until Argo has pruned Applications. A new project,
// changed repository or missing live evidence cancels this second phase.
func (rh *rbacHandler) finishProjectCleanup(cleaner projectCleaner, argo projectPruneGate, name, revision string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		ready, err := argo.CanRemoveProject(ctx, name)
		if err != nil {
			return
		}
		if ready {
			var missing *domain.NotFoundError
			if _, err = rh.projectStore.Get(ctx, name); !errors.As(err, &missing) {
				return
			}
			if _, err = cleaner.ProjectCleanup(ctx, name, "infra", revision); err != nil {
				slog.Warn("keeping AppProject after cleanup", "project", name, "error", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (rh *rbacHandler) handleProjectDeletionPlan(w http.ResponseWriter, r *http.Request) {
	if rh.projectStore == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "project store not configured"})
		return
	}
	name := r.PathValue("project")
	proj, err := rh.projectStore.Get(r.Context(), name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "project not found"})
		return
	}
	var plan gitops.DeletionPlan
	if cleaner, ok := rh.gitProjects.(projectCleaner); ok {
		plan, err = cleaner.ProjectCleanup(r.Context(), name, "preview", "")
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "Unable to inspect GitOps files."})
			return
		}
	}
	if _, ok := rh.argoProjects.(projectPruneGate); plan.AppProject != "" && (!ok || proj.Metadata.Connected || len(plan.Keep) > 0) {
		plan.Keep = append(plan.Keep, plan.AppProject)
		plan.AppProject = ""
	}
	writeJSON(w, http.StatusOK, plan)
}
