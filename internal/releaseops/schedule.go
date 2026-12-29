package releaseops

import (
	"context"
	"encoding/json"
	"errors"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"log/slog"
	"time"

	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// RunApproved reconciles the durable, operator-managed approval directory.
// A missing prerequisite can become available between passes. Existing
// Promotions (including failed ones) are never replaced by this loop.
func RunApproved(ctx context.Context, client dynamic.Interface, dir string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := reconcileApproved(ctx, client, dir); err != nil {
				slog.Warn("unable to read automatic release approvals", "error", err)
			}
		}
	}
}

func reconcileApproved(ctx context.Context, client dynamic.Interface, dir string) error {
	approvals, err := activeApprovals(dir, "")
	if err != nil {
		return err
	}
	for _, a := range approvals {
		if !a.AutoSubmit {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b := a.binding("")
		c, cancel := context.WithTimeout(ctx, 25*time.Second)
		existing, err := existingOperationBinding(c, kube.NewKargoStore(client), b.Project, b.OperationID)
		if err != nil {
			cancel()
			continue
		}
		if existing != nil {
			b.Promotion = existing.Promotion
		}
		promotions := client.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "promotions"}).Namespace(gitops.KargoNamespaceForProject(b.Project))
		promotion, err := promotions.Get(c, b.Promotion, metav1.GetOptions{})
		if err == nil && existing != nil {
			phase, _, _ := u.NestedString(promotion.Object, "status", "phase")
			if phase == "Succeeded" {
				err = refreshRelease(c, client, b, false)
			}
		}
		if apierrors.IsNotFound(err) {
			var submitted string
			submitted, err = submit(c, client, dir, b.Project, b.OperationID, &a)
			if errors.Is(err, kube.ErrProjectReleaseFreightAbsent) {
				err = refreshRelease(c, client, b, true)
			} else if err == nil {
				slog.Info("submitted automatic project release", "project", b.Project, "operation", b.OperationID, "promotion", submitted)
			}
		}
		cancel()
		if err != nil {
			slog.Warn("automatic project release waiting for eligibility", "error", err, "project", b.Project, "operation", b.OperationID)
		}
	}
	return nil
}

// Nudge discovery once per release commit. After promotion, let Kargo
// reconcile the current Stage again after Argo's post-sync cooldown.
// Only request reconciliation, never alter controller-owned status.
func refreshRelease(ctx context.Context, client dynamic.Interface, b kube.ProjectReleaseBinding, discovery bool) error {
	kind, name, id := "stages", b.Stage, b.Promotion
	if discovery {
		kind, name, id = "warehouses", b.Warehouse, b.ReleaseCommit
	}
	resource := client.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: kind}).Namespace(gitops.KargoNamespaceForProject(b.Project))
	obj, err := resource.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	const key = "suparship.io/release-refresh"
	if id == "" || obj.GetAnnotations()[key] == id {
		return nil
	}
	now := time.Now().UTC()
	if !discovery {
		last, _, _ := u.NestedString(obj.Object, "status", "lastPromotion", "name")
		finished, _, _ := u.NestedString(obj.Object, "status", "lastPromotion", "status", "finishedAt")
		when, e := time.Parse(time.RFC3339Nano, finished)
		if last != id || e != nil || now.Sub(when) < 15*time.Second {
			return nil
		}
	}
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": obj.GetResourceVersion(), "annotations": map[string]string{key: id, "kargo.akuity.io/refresh": now.Format(time.RFC3339Nano)}}})
	_, err = resource.Patch(ctx, name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}
