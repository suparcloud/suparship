package releaseops

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

var leaseGVR = schema.GroupVersionResource{Group: "coordination.k8s.io", Version: "v1", Resource: "leases"}
var errReserved = errors.New("project release destination reserved by another operation")

func leaseName(b kube.ProjectReleaseBinding) string {
	sum := sha256.Sum256([]byte(b.Stage))
	return fmt.Sprintf("release-%x", sum[:20])
}

// reserve serializes API replicas by Kargo destination. The holder is a
// deterministic Promotion identity, independent of the API pod lifespan.
// Expiry only handles a crash before Promotion creation or garbage collection.
// Never take an expired lease away from a live, nonterminal Promotion.
func reserve(ctx context.Context, client dynamic.Interface, b kube.ProjectReleaseBinding) error {
	ns := gitops.KargoNamespaceForProject(b.Project)
	leases := client.Resource(leaseGVR).Namespace(ns)
	name := leaseName(b)
	current, err := leases.Get(ctx, name, metav1.GetOptions{})
	const duration = 5 * time.Minute
	now := time.Now().UTC()
	spec := map[string]any{"holderIdentity": b.Promotion, "leaseDurationSeconds": int64(duration / time.Second), "acquireTime": now.Format("2006-01-02T15:04:05.000000Z")}
	if apierrors.IsNotFound(err) {
		_, err = leases.Create(ctx, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "coordination.k8s.io/v1", "kind": "Lease", "metadata": map[string]any{"name": name, "namespace": ns}, "spec": spec,
		}}, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			return checkHolder(ctx, client, b)
		}
		return err
	}
	if err != nil {
		return err
	}
	holder, _, _ := unstructured.NestedString(current.Object, "spec", "holderIdentity")
	if holder == b.Promotion {
		return nil
	}
	if holder == "" {
		return errReserved
	}
	// A concurrent newer reservation may have completed between candidate
	// allocation and this read. Never replace it with an older identity.
	if _, ordered := sortableSequence(b.Promotion); ordered && b.Promotion <= holder {
		return errReserved
	}
	prior, err := client.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "promotions"}).Namespace(ns).Get(ctx, holder, metav1.GetOptions{})
	switch {
	case apierrors.IsNotFound(err):
		stamp, _, _ := unstructured.NestedString(current.Object, "spec", "acquireTime")
		since, e := time.Parse(time.RFC3339Nano, stamp)
		if e != nil || now.Sub(since) < duration {
			return errReserved
		}
	case err != nil:
		return err
	default:
		phase, _, _ := unstructured.NestedString(prior.Object, "status", "phase")
		if !terminal(phase) {
			return errReserved
		}
	}
	// The GET resourceVersion makes replacement conditional on the same holder.
	current.Object["spec"] = spec
	_, err = leases.Update(ctx, current, metav1.UpdateOptions{})
	if apierrors.IsConflict(err) {
		return checkHolder(ctx, client, b)
	}
	return err
}

func terminal(phase string) bool {
	switch phase {
	case "Succeeded", "Failed", "Errored", "Aborted":
		return true
	}
	return false
}

func checkHolder(ctx context.Context, client dynamic.Interface, b kube.ProjectReleaseBinding) error {
	ns := gitops.KargoNamespaceForProject(b.Project)
	lease, err := client.Resource(leaseGVR).Namespace(ns).Get(ctx, leaseName(b), metav1.GetOptions{})
	if err != nil {
		return err
	}
	holder, _, _ := unstructured.NestedString(lease.Object, "spec", "holderIdentity")
	if holder != b.Promotion {
		return errReserved
	}
	return nil
}
