package releaseops

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const sortablePrefix = "release-z"

var promotionsGVR = schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "promotions"}

func operationSuffix(operation string) string {
	hash := sha256.Sum256([]byte(operation))
	return fmt.Sprintf("%x", hash[:12])
}

func sortablePromotionName(sequence uint64, operation string) string {
	return fmt.Sprintf("%s%020d-%s", sortablePrefix, sequence, operationSuffix(operation))
}

func sortableSequence(name string) (uint64, bool) {
	if !strings.HasPrefix(name, sortablePrefix) || len(name) <= len(sortablePrefix)+20+1 || name[len(sortablePrefix)+20] != '-' {
		return 0, false
	}
	sequence, err := strconv.ParseUint(name[len(sortablePrefix):len(sortablePrefix)+20], 10, 64)
	return sequence, err == nil
}

// The old deterministic hash remains valid for pre-upgrade operations. New
// identities include a monotonically increasing stage sequence and the same
// operation's stable hash suffix.
func (a Approval) ownsPromotionName(name string) bool {
	if name == a.binding("").Promotion {
		return true
	}
	_, ok := sortableSequence(name)
	return ok && strings.HasSuffix(name, "-"+operationSuffix(a.Request.Operation))
}

func existingOperationBinding(ctx context.Context, store *kube.KargoStore, project, operation string) (*kube.ProjectReleaseBinding, error) {
	history, err := store.ReleaseOperation(ctx, project, operation)
	if err != nil {
		return nil, err
	}
	var match *kube.ProjectReleaseBinding
	for _, item := range history {
		if item.Binding.OperationID != operation {
			continue
		}
		if match != nil {
			return nil, errors.New("ambiguous persisted operation identity")
		}
		b := item.Binding
		match = &b
	}
	return match, nil
}

func adoptExistingBinding(expected kube.ProjectReleaseBinding, existing *kube.ProjectReleaseBinding) (kube.ProjectReleaseBinding, error) {
	if existing == nil {
		return expected, nil
	}
	expected.Promotion = existing.Promotion
	if !reflect.DeepEqual(expected, *existing) {
		return expected, errors.New("existing operation binding differs from approval")
	}
	return expected, nil
}

func stagePromotionNames(ctx context.Context, client dynamic.Interface, b kube.ProjectReleaseBinding) ([]string, error) {
	ns := gitops.KargoNamespaceForProject(b.Project)
	list, err := client.Resource(promotionsGVR).Namespace(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		stage, _, _ := unstructured.NestedString(item.Object, "spec", "stage")
		if stage == b.Stage {
			names = append(names, item.GetName())
		}
	}
	// Stage status retains the last observed Promotion even after historical
	// Promotion CRs have been garbage-collected.
	stage, err := client.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: "stages"}).Namespace(ns).Get(ctx, b.Stage, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	last, _, _ := unstructured.NestedString(stage.Object, "status", "lastPromotion", "name")
	if last != "" {
		names = append(names, last)
	}
	return names, nil
}

func nextPromotionName(now time.Time, operation string, names []string) (string, error) {
	seq := uint64(now.UnixNano())
	for _, name := range names {
		if prior, ok := sortableSequence(name); ok && prior >= seq {
			if prior == ^uint64(0) {
				return "", errors.New("promotion sequence exhausted")
			}
			seq = prior + 1
		}
	}
	candidate := sortablePromotionName(seq, operation)
	for _, name := range names {
		if candidate <= name {
			return "", errors.New("cannot allocate a promotion name newer than existing stage history")
		}
	}
	return candidate, nil
}

// allocatePromotion reserves a stage before creating the immutable operation
// binding. After a crash between reservation and binding, the Lease holder's
// operation hash recovers the exact allocated identity.
func allocatePromotion(ctx context.Context, client dynamic.Interface, b kube.ProjectReleaseBinding) (kube.ProjectReleaseBinding, error) {
	ns := gitops.KargoNamespaceForProject(b.Project)
	names, err := stagePromotionNames(ctx, client, b)
	if err != nil {
		return b, err
	}
	lease, err := client.Resource(leaseGVR).Namespace(ns).Get(ctx, leaseName(b), metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return b, err
	}
	if err == nil {
		holder, _, _ := unstructured.NestedString(lease.Object, "spec", "holderIdentity")
		if holder != "" {
			names = append(names, holder)
		}
		if _, ok := sortableSequence(holder); ok && strings.HasSuffix(holder, "-"+operationSuffix(b.OperationID)) {
			b.Promotion = holder
			return b, reserve(ctx, client, b)
		}
		// Recover a pre-upgrade Lease that had not yet persisted its binding.
		if holder == b.Promotion {
			return b, reserve(ctx, client, b)
		}
	}
	b.Promotion, err = nextPromotionName(time.Now(), b.OperationID, names)
	if err != nil {
		return b, err
	}
	return b, reserve(ctx, client, b)
}

func requireNewerPromotion(ctx context.Context, client dynamic.Interface, b kube.ProjectReleaseBinding) error {
	names, err := stagePromotionNames(ctx, client, b)
	if err != nil {
		return err
	}
	for _, name := range names {
		if b.Promotion <= name && b.Promotion != name {
			return errors.New("reserved promotion is older than stage history; approve a new operation")
		}
	}
	return nil
}
