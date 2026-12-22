package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	"log/slog"
	"net/http"
)

type layoutPublisher interface {
	ProjectLayout(context.Context, string, string, string, string) (gitops.LayoutPlan, error)
}

func (rh *rbacHandler) migrateProject(w http.ResponseWriter, r *http.Request) {
	var req struct{ Action, Review, Target string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || (req.Action != "plan" && req.Action != "migrate" && req.Action != "rollback") {
		writeJSON(w, 400, map[string]string{"error": "Invalid migration request"})
		return
	}
	fail := func(message string, err error) {
		slog.Warn("project transition", "reason", message, "error", err)
		writeJSON(w, 409, map[string]string{"error": message})
	}
	if rh.appHandler == nil || rh.kubeClient == nil {
		fail("Application storage unavailable", nil)
		return
	}
	publisher := rh.appHandler.gitOpsPublisher
	if h, ok := publisher.(*PublisherHolder); ok {
		h.mu.RLock()
		defer h.mu.RUnlock()
		publisher = h.p
	}
	pub, ok := publisher.(layoutPublisher)
	if !ok {
		fail("Configure GitOps publishing before migration", nil)
		return
	}
	ctx := r.Context()
	scope, name := r.PathValue("project"), r.PathValue("app")
	store := kube.NewK8sAppStore(rh.kubeClient)
	plan, err := store.ReviewTarget(ctx, "server", scope, name, req.Target)
	if err != nil {
		fail("Cannot verify application. Check target name availability and access settings.", err)
		return
	}
	layout, err := pub.ProjectLayout(ctx, scope, name, plan.Target, "")
	if err != nil {
		fail("Cannot prepare GitOps move. Check deployed service values, project name conflicts and branch access.", err)
		return
	}
	review := fmt.Sprintf("%x", sha256.Sum256([]byte(plan.Review+layout.Revision)))
	state := plan.State
	if req.Action == "plan" {
		writeJSON(w, 200, map[string]any{"review": review, "state": state, "inventory": plan.Inventory, "blockers": plan.Blockers, "layout": layout})
		return
	}
	forward := req.Action == "migrate"
	if req.Review != review || (forward && len(plan.Blockers) > 0) || (!forward && state.Owner == "classic") || (forward && state.Owner == "services" && layout.Native) {
		fail("Application or GitOps state changed. Review again.", nil)
		return
	}
	ctx, cancel := kube.LayoutTransfer(kube.WithTargetProject(ctx, plan.Target))
	defer cancel()
	action := "freeze"
	if state.Owner == "classic" {
		action = "stage"
	}
	state, err = store.Transition(ctx, scope, name, action, state.Revision, plan.Dependencies)
	if err != nil {
		fail("Could not pause writes. Wait up to two minutes for any previous transfer to finish and review again.", err)
		return
	}
	if forward != layout.Native {
		app, err := store.GetApp(ctx, scope, name)
		if err != nil {
			fail("Cannot read staged application. Review again.", err)
			return
		}
		if _, err = pub.ProjectLayout(ctx, scope, name, plan.Target, layout.Revision); err != nil {
			fail("GitOps move interrupted. Writes paused. Review again to retry or roll back.", err)
			return
		}
		if refresher, ok := publisher.(interface {
			RefreshValidation(context.Context, *domain.App, *domain.AppEnvironment)
		}); ok {
			for _, env := range plan.Inventory.Environments {
				refresher.RefreshValidation(ctx, app, &domain.AppEnvironment{EnvName: env.Name})
			}
		}
	}
	action = "rollback"
	if forward {
		action = "activate"
	}
	current, err := store.ReviewTransition(ctx, "server", scope, name)
	if err != nil || current.State.Revision != state.Revision || (forward && len(current.Blockers) > 0) {
		fail("Ownership changed or dependencies drifted. Review again.", err)
		return
	}
	state, err = store.Transition(ctx, scope, name, action, state.Revision, current.Dependencies)
	if err != nil {
		fail("Ownership transfer interrupted. Review again.", err)
		return
	}
	writeJSON(w, 200, state)
}
