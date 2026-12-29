package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || (req.Action != "delivery" && req.Action != "plan" && req.Action != "migrate" && req.Action != "rollback" && req.Action != "combine" && req.Action != "dedicate" && req.Action != "restoreIdentity") {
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
		switch {
		case errors.Is(err, gitops.ErrMigrationLink):
			fail("A symbolic link blocks migration. Ask the GitOps administrator to check the project transition log for its path and replace the link with a regular file or directory, then retry.", err)
		case errors.Is(err, gitops.ErrMigrationTarget):
			fail("The destination is already in use. Check the existing service files or choose another target project name.", err)
		default:
			fail("Check deployed service values, target name and GitOps branch access. Ask an administrator to check the project transition log for details.", err)
		}
		return
	}
	review := fmt.Sprintf("%x", sha256.Sum256([]byte(plan.Review+layout.Revision)))
	state := plan.State
	if req.Action == "plan" {
		writeJSON(w, 200, map[string]any{"review": review, "state": state, "inventory": plan.Inventory, "blockers": plan.Blockers, "layout": layout})
		return
	}
	deliveryOnly := req.Action == "delivery"
	if deliveryOnly && (!layout.Dedicated || layout.Delivery == "" || (layout.Delivery != scope && !layout.DeliveryPending) || state.Owner == "classic") {
		fail("Review delivery ownership again.", nil)
		return
	}
	if layout.DeliveryPending && !(deliveryOnly && !layout.DeliveryReverse || req.Action == "restoreIdentity" && layout.DeliveryReverse) {
		fail("Resume the pending delivery transfer first.", nil)
		return
	}
	identity := req.Action == "dedicate" || req.Action == "restoreIdentity"
	if identity {
		desired := req.Action == "dedicate"
		if (desired && (layout.Target == scope || layout.Target == "default")) || !layout.Isolated || layout.Dedicated == desired || state.Owner == "classic" {
			fail("Review project identity again.", nil)
			return
		}
		ctx = gitops.WithProjectIdentity(ctx, desired)
	} else if layout.Dedicated && !deliveryOnly && !(state.Owner == "staged" && req.Action == "migrate") {
		fail("Restore the original Argo CD identity first.", nil)
		return
	}
	combine := req.Action == "combine"
	forward := req.Action != "rollback"
	if combine {
		if layout.Workspace || !layout.Isolated || state.Owner == "classic" {
			fail("Review the project again.", nil)
			return
		}
		ctx = gitops.CombineLayout(ctx)
	}
	transfer := identity || combine || (forward != layout.Native && !layout.CreatedNative) || forward && layout.CanUpgrade
	if layout.Paused && !transfer {
		fail("Argo handoff paused. Retry the original transfer before changing ownership.", nil)
		return
	}
	if req.Review != review || (forward && len(plan.Blockers) > 0) || (!forward && state.Owner == "classic") || (!deliveryOnly && !identity && !combine && forward && state.Owner == "services" && layout.Native && !layout.CanUpgrade) {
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
	if forward && layout.CanUpgrade {
		ctx = gitops.UpgradeLayout(ctx)
	}
	delivery, hasDelivery := publisher.(interface {
		TransferDelivery(context.Context, string, string, string, bool, string) error
	})
	if req.Action == "restoreIdentity" && (layout.Delivery == plan.Target || layout.DeliveryPending) {
		if !hasDelivery {
			fail("Delivery publisher unavailable.", nil)
			return
		}
		if err = delivery.TransferDelivery(ctx, scope, name, plan.Target, true, layout.Head); err != nil {
			fail("Delivery restore paused. Review again to resume.", err)
			return
		}
		layout, err = pub.ProjectLayout(ctx, scope, name, plan.Target, "")
		if err != nil {
			fail("Review restored delivery again.", err)
			return
		}
	}
	if transfer {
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
	if forward && layout.Delivery != "" && (deliveryOnly || transfer && req.Action != "restoreIdentity" && !combine) {
		head := layout.Head
		if !deliveryOnly {
			updated, e := pub.ProjectLayout(ctx, scope, name, plan.Target, "")
			if e != nil {
				fail("Review Kargo ownership again.", e)
				return
			}
			head = updated.Head
			layout = updated
		}
		if layout.Dedicated {
			if !hasDelivery {
				fail("Delivery publisher unavailable.", nil)
				return
			}
			if err = delivery.TransferDelivery(ctx, scope, name, plan.Target, false, head); err != nil {
				fail("Kargo transfer paused. Review again to resume delivery.", err)
				return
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
