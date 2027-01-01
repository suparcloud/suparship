package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

var errPreviewStorage = errors.New("preview storage")

// Only managers configure mounts. A PR token cannot choose another claim,
// request writable access or change the storage class at deployment time.
func (ah *appHandler) handlePreviewStorage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ApproveWrites bool                  `json:"approveWrites"`
		Service       string                `json:"service"`
		Mounts        []domain.PreviewMount `json:"mounts"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Mounts == nil || req.Service == "" {
		writeJSON(w, 400, errorResponse{Error: "service and mounts are required"})
		return
	}
	p := r.PathValue("project")
	app, err := ah.appStore.GetApp(r.Context(), p, r.PathValue("app"))
	if err != nil {
		writeJSON(w, 404, errorResponse{Error: "project unavailable"})
		return
	}
	isPVC := slices.ContainsFunc(app.Spec.Components, func(c domain.ComponentSpec) bool { return c.Name == req.Service && c.IsPVC() })
	if !isPVC || len(req.Mounts) > 1 {
		writeJSON(w, 422, errorResponse{Error: "choose a PVC service and at most one storage strategy"})
		return
	}
	for i, m := range req.Mounts {
		if m.SourceEnv != "" {
			if !m.Shared() || m.Mode == domain.PreviewSharedRW && !req.ApproveWrites || m.Name != "" || m.MountPath != "" || m.Resource != "" || m.SourceClaim != "" || m.Size != "" || m.StorageClass != "" {
				writeJSON(w, 422, errorResponse{Error: "Select shared storage and explicitly approve any writes"})
				return
			}
			info, err := ah.sharedStorage(r.Context(), app, req.Service, m.SourceEnv, m.Mode, true)
			if err != nil {
				writeJSON(w, 422, errorResponse{Error: err.Error()})
				return
			}
			m.Namespace, m.Claim = info.Namespace, info.Claim
			req.Mounts[i] = m
		}
		if m.Name != "" || m.MountPath != "" || m.Resource != "" || m.SourceClaim != "" || m.ValidatePolicy() != nil {
			writeJSON(w, 422, errorResponse{Error: "invalid PVC preview policy. Check the storage class and capacity or shared claim and namespace."})
			return
		}
	}
	next := *app
	next.Spec.PreviewStorage = maps.Clone(app.Spec.PreviewStorage)
	if next.Spec.PreviewStorage == nil {
		next.Spec.PreviewStorage = map[string][]domain.PreviewMount{}
	}
	if len(req.Mounts) == 0 {
		delete(next.Spec.PreviewStorage, req.Service)
	} else {
		next.Spec.PreviewStorage[req.Service] = req.Mounts
	}
	if err := ah.appStore.SaveApp(r.Context(), p, &next); err != nil {
		writeJSON(w, 409, errorResponse{Error: "could not save storage settings, reload the project"})
		return
	}
	writeJSON(w, 200, req)
}

// Directory isolation is implemented by a dedicated CSI-provisioned claim.
// Do not give preview containers a mount of the parent filesystem.
func isolatedClass(sc *storagev1.StorageClass) bool {
	params := sc.Parameters
	switch sc.Provisioner {
	case "efs.csi.aws.com":
		return params["provisioningMode"] == "efs-ap" && (params["ensureUniqueDirectory"] == "" || params["ensureUniqueDirectory"] == "true") && (params["reuseAccessPoint"] == "" || params["reuseAccessPoint"] == "false")
	case "nfs.csi.k8s.io":
		return params["subDir"] == "" || params["subDir"] == "${pv.metadata.name}"
	}
	return false
}

func (ah *appHandler) checkPreviewStorage(ctx context.Context, a *domain.App, base, ns string) error {
	lease := a.RenderingPreview
	if lease == nil || len(lease.Storage) == 0 {
		return nil
	}
	client, _, err := ah.storageClient(ctx, a, base)
	if err != nil {
		return err
	}
	for service, mounts := range lease.Storage {
		if err := domain.ValidatePreviewMounts(mounts); err != nil {
			return fmt.Errorf("%w: %v", errPreviewStorage, err)
		}
		for _, m := range mounts {
			if !m.Shared() {
				sc, err := client.StorageV1().StorageClasses().Get(ctx, m.StorageClass, metav1.GetOptions{})
				if err != nil || sc.Provisioner == "kubernetes.io/no-provisioner" || sc.ReclaimPolicy == nil || *sc.ReclaimPolicy != corev1.PersistentVolumeReclaimDelete {
					return fmt.Errorf("%w: %s needs a dynamic class with Delete reclaim policy", errPreviewStorage, m.Name)
				}
				if m.Mode == domain.PreviewDirectory && !isolatedClass(sc) {
					return fmt.Errorf("%w: %s requires unique EFS access points or NFS directories", errPreviewStorage, m.Name)
				}
				continue
			}
			if m.SourceEnv != "" && m.SourceEnv != base {
				return fmt.Errorf("%w: select %s as the base environment for %s", errPreviewStorage, m.SourceEnv, m.Resource)
			}
			if ns != m.Namespace {
				return fmt.Errorf("%w: %s requires namespace %s", errPreviewStorage, service, m.Namespace)
			}
			var claim *corev1.PersistentVolumeClaim
			if m.SourceEnv != "" {
				err = wait.PollUntilContextTimeout(ctx, time.Second, 10*time.Second, true, func(ctx context.Context) (bool, error) {
					var getErr error
					claim, getErr = client.CoreV1().PersistentVolumeClaims(ns).Get(ctx, m.Claim, metav1.GetOptions{})
					if apierrors.IsNotFound(getErr) {
						return false, nil
					}
					if getErr != nil {
						return false, getErr
					}
					if claim.Spec.VolumeName != m.Claim || claim.DeletionTimestamp != nil || claim.Status.Phase == corev1.ClaimLost {
						return false, fmt.Errorf("invalid destination binding")
					}
					return claim.Status.Phase == corev1.ClaimBound, nil
				})
				if errors.Is(err, context.DeadlineExceeded) {
					return fmt.Errorf("%w: waiting for GitOps binding %s/%s. Check Argo CD and retry once Bound", errPreviewStorage, ns, m.Claim)
				}
				if err != nil {
					return fmt.Errorf("%w: cannot verify %s/%s: %v", errPreviewStorage, ns, m.Claim, err)
				}
			} else {
				claim, err = client.CoreV1().PersistentVolumeClaims(ns).Get(ctx, m.Claim, metav1.GetOptions{})
			}
			if err != nil || claim.DeletionTimestamp != nil || claim.Status.Phase != corev1.ClaimBound || !slices.Contains(claim.Status.AccessModes, corev1.ReadWriteMany) || claim.Spec.VolumeMode != nil && *claim.Spec.VolumeMode == corev1.PersistentVolumeBlock {
				return fmt.Errorf("%w: %s must be a bound ReadWriteMany filesystem claim", errPreviewStorage, m.Claim)
			}
			access := claim.Annotations["suparship.io/preview-access"]
			if claim.Annotations["suparship.io/preview-owner"] != strings.Join([]string{a.ProjectName, a.Name}, "/") || !(access == "rw" || access == "ro" && m.Mode == domain.PreviewSharedRO) {
				return fmt.Errorf("%w: claim %s lacks approval for this project and access mode", errPreviewStorage, m.Claim)
			}
		}
	}
	return nil
}

func (ah *appHandler) storageClient(ctx context.Context, a *domain.App, base string) (kubernetes.Interface, string, error) {
	if ah.orgProvider == nil && ah.kubeClient != nil {
		return ah.kubeClient, "", nil
	}
	if ah.orgProvider == nil || ah.clusterPool == nil {
		return nil, "", fmt.Errorf("%w: workload cluster unavailable", errPreviewStorage)
	}
	org, err := ah.orgProvider.GetOrg(ctx)
	if err != nil || org == nil {
		return nil, "", fmt.Errorf("%w: cannot resolve cluster", errPreviewStorage)
	}
	ref, err := org.PreviewTarget(a, base)
	if err != nil || ref == "" {
		return nil, "", fmt.Errorf("%w: cannot resolve preview target for %s", errPreviewStorage, base)
	}
	client, err := ah.clusterPool.Get(ctx, ref)
	if err != nil || client == nil {
		return nil, "", fmt.Errorf("%w: cluster %s unavailable", errPreviewStorage, ref)
	}
	return client, ref, nil
}
