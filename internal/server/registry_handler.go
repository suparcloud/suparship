package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/registry"
)

// registryHandler serves the container registry configuration API.
type registryHandler struct {
	orgProvider rbac.OrgProvider
	store       *registry.Store
	auth        *authHandler
	logger      *slog.Logger
	// projectStore, when set, lets a registry-config save refresh the Kargo
	// image-credential Secret in every project's kargo-{project} namespace.
	projectStore project.Store
}

func (h *registryHandler) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/registries", h.requireOrgAdmin(h.handleList))
	mux.HandleFunc("PUT /api/v1/registries", h.requireOrgAdmin(h.handleUpdateList))
	mux.HandleFunc("GET /api/v1/registry/config", h.requireOrgAdmin(h.handleGetConfig))
	mux.HandleFunc("PUT /api/v1/registry/config", h.requireOrgAdmin(h.handleUpdateConfig))
}

func (h *registryHandler) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.store.Get(r.Context())
	if err != nil {
		if errors.Is(err, registry.ErrConfigNotFound) {
			writeJSON(w, http.StatusOK, registryConfigResponse{
				Configured: false,
				Config:     &registry.Config{Enabled: false},
			})
			return
		}
		h.logger.Error("get registry config", "error", err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to read registry configuration"})
		return
	}

	writeJSON(w, http.StatusOK, registryConfigResponse{Configured: true, Config: cfg})
}

func (h *registryHandler) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var cfg registry.Config
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&cfg); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid JSON body"})
		return
	}

	if err := registry.ValidateList([]registry.Config{cfg}); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}

	if err := h.store.Save(r.Context(), &cfg); err != nil {
		h.logger.Error("save registry config", "error", err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to save registry configuration"})
		return
	}

	// Refresh the Kargo image-credential Secret in every Kargo Project namespace
	// so Warehouses can authenticate after a credential change. Best-effort.
	warnings := h.reconcileKargoCreds(r.Context())

	writeJSON(w, http.StatusOK, registryConfigResponse{Configured: true, Config: &cfg, Warnings: warnings})
}

// reconcileKargoCreds (re)provisions the Kargo image-credential Secret in the
// kargo-{project} namespace of every project, from the current registry config.
// Best-effort: per-project failures are logged and returned as save warnings.
func (h *registryHandler) reconcileKargoCreds(ctx context.Context) []string {
	var warnings []string
	if h.projectStore == nil {
		return nil
	}
	projects, err := h.projectStore.List(ctx)
	if err != nil {
		h.logger.Warn("reconcile kargo creds: list projects failed", "error", err)
		return []string{"Registries saved; could not list Kargo projects. Reconciliation will retry automatically."}
	}
	for _, p := range projects {
		ns := gitops.KargoNamespaceForProject(p.Metadata.Name)
		if err := h.store.EnsureKargoCred(ctx, ns); err != nil {
			warnings = append(warnings, "Registries saved; credentials could not be reconciled for project "+p.Metadata.Name+". Check server logs and cloud permissions; reconciliation will retry automatically.")
			h.logger.Warn("reconcile kargo cred", "project", p.Metadata.Name, "namespace", ns, "error", err)
		}
	}
	return warnings
}

type registryConfigResponse struct {
	Warnings   []string         `json:"warnings,omitempty"`
	Configured bool             `json:"configured"`
	Config     *registry.Config `json:"config"`
}

// The collection endpoint replaces the ordered list; the legacy endpoint only
// updates its first entry so older clients cannot erase additional registries.
func (h *registryHandler) handleList(w http.ResponseWriter, r *http.Request) {
	entries, err := h.store.List(r.Context())
	if errors.Is(err, registry.ErrConfigNotFound) {
		entries, err = []registry.Config{}, nil
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to read registries"})
		return
	}
	writeJSON(w, http.StatusOK, registryListResponse{Registries: entries})
}

type registryListResponse struct {
	Warnings   []string          `json:"warnings,omitempty"`
	Registries []registry.Config `json:"registries"`
}

func (h *registryHandler) handleUpdateList(w http.ResponseWriter, r *http.Request) {
	var req registryListResponse
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req.Registries == nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "expected a registries array"})
		return
	}
	if err := registry.ValidateList(req.Registries); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: err.Error()})
		return
	}
	if err := h.store.SaveAll(r.Context(), req.Registries); err != nil {
		h.logger.Error("save registries", "error", err)
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to save registries"})
		return
	}
	req.Warnings = h.reconcileKargoCreds(r.Context())
	writeJSON(w, http.StatusOK, req)
}

func (h *registryHandler) requireOrgAdmin(next http.HandlerFunc) http.HandlerFunc {
	return h.auth.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if tokenFromContext(r.Context()) != nil {
			writeJSON(w, http.StatusForbidden, errorResponse{Error: "org_admin role required"})
			return
		}
		if h.orgProvider != nil {
			org, err := h.orgProvider.GetOrg(r.Context())
			if err != nil || org == nil {
				writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to load org config"})
				return
			}
			sess := sessionFromContext(r.Context())
			if !org.HasPermissionForIdentity(sess.Username, sess.Groups, "*", rbac.RoleOrgAdmin) {
				writeJSON(w, http.StatusForbidden, errorResponse{Error: "org_admin role required"})
				return
			}
		}
		next(w, r)
	})
}
