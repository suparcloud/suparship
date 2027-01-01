package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/rbac"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

type bindingInfo struct {
	ApprovalID string `json:"approvalID,omitempty"`
	CanApprove bool   `json:"canApprove,omitempty"`
	Volume     string `json:"volume,omitempty"`
	Cluster    string `json:"cluster,omitempty"`
	version    string
	client     kubernetes.Interface
	Namespace  string `json:"namespace"`
	Claim      string `json:"claim"`
	Source     string `json:"source"`
	Driver     string `json:"driver"`
	Capacity   string `json:"capacity"`
	Status     string `json:"status"`
}

func (rh *rbacHandler) discoverSharedStorage(w http.ResponseWriter, r *http.Request) {
	ah := rh.appHandler
	app, err := ah.appStore.GetApp(r.Context(), r.PathValue("project"), r.PathValue("app"))
	if err != nil {
		writeJSON(w, 404, errorResponse{Error: "Project unavailable"})
		return
	}
	q := r.URL.Query()
	info, err := ah.sharedStorage(r.Context(), app, q.Get("service"), q.Get("sourceEnv"), q.Get("mode"), false)
	if err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return
	}
	if info.ApprovalID != "" && tokenFromContext(r.Context()) == nil {
		sess := sessionFromContext(r.Context())
		allowed, err := rh.authorizer().Authorize(r.Context(), rbac.Identity{Username: sess.Username, Groups: sess.Groups}, "*", rbac.RoleOrgAdmin)
		info.CanApprove = err == nil && allowed
	}
	writeJSON(w, 200, info)
}

func (ah *appHandler) sharedStorage(ctx context.Context, a *domain.App, service, base, mode string, publish bool) (*bindingInfo, error) {
	if mode != domain.PreviewSharedRO && mode != domain.PreviewSharedRW {
		return nil, fmt.Errorf("choose a shared access mode")
	}
	pattern := ah.previewNamespacePattern(ctx, a.ProjectName)
	if pattern == "" {
		pattern = "{app}-previews"
	}
	ns := domain.GeneratePreviewNamespaceFromPattern(a.Name, "", a.ProjectName, pattern)
	if strings.Contains(pattern, "{name}") || len(validation.IsDNS1123Label(ns)) > 0 || ns == "default" || ns == "argocd" || strings.HasPrefix(ns, "kube-") {
		return nil, fmt.Errorf("set a dedicated preview namespace pattern such as {app}-previews in project settings")
	}
	envs, err := ah.appStore.ListAppEnvironments(ctx, a.ProjectName, a.Name)
	if err != nil {
		return nil, fmt.Errorf("cannot list source environments")
	}
	source := ""
	for _, e := range envs {
		if e.EnvType == domain.AppEnvPreview {
			continue
		}
		if e.Namespace == ns {
			return nil, fmt.Errorf("preview namespace overlaps a stable environment")
		}
		if e.EnvName == base && e.EnvType == domain.AppEnvStaging {
			source = e.Namespace
		}
	}
	if source == "" {
		return nil, fmt.Errorf("select a deployed non-production environment")
	}
	claim := ""
	for _, d := range a.Spec.PreviewDependencies(base) {
		if d.Resource != service || service == "" || service == domain.AmbiguousPVC {
			continue
		}
		if claim != "" && claim != d.Claim {
			return nil, fmt.Errorf("multiple source claims for %s", service)
		}
		claim = d.Claim
	}
	if len(validation.IsDNS1123Subdomain(claim)) != 0 {
		return nil, fmt.Errorf("no matching workload claim for %s", service)
	}
	client, ref, err := ah.storageClient(ctx, a, base)
	if err != nil {
		return nil, err
	}
	info, pv, pvc, err := inspectBinding(ctx, client, a.ProjectName+"/"+a.Name, service, source, claim, ns, mode)
	if err != nil {
		return nil, err
	}
	info.Cluster = ref
	if info.ApprovalID != "" {
		if publish {
			return nil, fmt.Errorf("an organization administrator must approve source PV %s for %s", info.Volume, mode)
		}
		info.client = client
	}
	if publish {
		pub, ok := ah.gitOpsPublisher.(sharedPublisher)
		if !ok {
			return nil, fmt.Errorf("GitOps publisher unavailable")
		}
		if err := pub.PublishSharedBinding(ctx, ref, pv, pvc); err != nil {
			return nil, fmt.Errorf("could not publish shared binding: %w", err)
		}
	}
	return info, nil
}

// Avoid exposing transport credentials or API response bodies to the drawer.
func storageLookupError(err error, kind, name string) error {
	switch {
	case apierrors.IsForbidden(err):
		return fmt.Errorf("SuparShip lacks permission to get %s %s on the source cluster. Check the registered cluster credential's RBAC", kind, name)
	case apierrors.IsUnauthorized(err):
		return fmt.Errorf("source cluster rejected SuparShip credentials while reading %s %s. Refresh the registered cluster credentials", kind, name)
	case apierrors.IsNotFound(err):
		return fmt.Errorf("%s %s was not found on the source cluster. Check the environment and resource name", kind, name)
	default:
		return fmt.Errorf("could not read %s %s. Check source cluster connectivity and API availability", kind, name)
	}
}

func inspectBinding(ctx context.Context, k kubernetes.Interface, owner, service, source, claim, ns, mode string) (*bindingInfo, *core.PersistentVolume, *core.PersistentVolumeClaim, error) {
	api := k.CoreV1()
	c, err := api.PersistentVolumeClaims(source).Get(ctx, claim, metav1.GetOptions{})
	id := source + "/" + claim
	if err != nil {
		return nil, nil, nil, storageLookupError(err, "persistentvolumeclaims", id)
	}
	if c.UID == "" || c.DeletionTimestamp != nil {
		return nil, nil, nil, fmt.Errorf("source claim %s is incomplete or being deleted", id)
	}
	if c.Status.Phase != core.ClaimBound {
		return nil, nil, nil, fmt.Errorf("source claim %s has phase %q. Wait for Bound", id, c.Status.Phase)
	}
	if !slices.Contains(c.Status.AccessModes, core.ReadWriteMany) {
		return nil, nil, nil, fmt.Errorf("source claim %s reports access modes %v. Shared previews require ReadWriteMany", id, c.Status.AccessModes)
	}
	if c.Spec.VolumeMode != nil && *c.Spec.VolumeMode == core.PersistentVolumeBlock {
		return nil, nil, nil, fmt.Errorf("source claim %s uses a block volume. Shared previews require a filesystem", id)
	}
	v, err := api.PersistentVolumes().Get(ctx, c.Spec.VolumeName, metav1.GetOptions{})
	if err != nil {
		return nil, nil, nil, storageLookupError(err, "persistentvolumes", c.Spec.VolumeName)
	}
	if v.DeletionTimestamp != nil || v.Status.Phase != core.VolumeBound || v.Spec.ClaimRef == nil || v.Spec.ClaimRef.UID != c.UID || v.Spec.ClaimRef.Namespace != source || v.Spec.ClaimRef.Name != claim {
		return nil, nil, nil, fmt.Errorf("cannot verify source volume binding")
	}
	ro := mode == domain.PreviewSharedRO
	access := "rw"
	if ro {
		access = "ro"
	}
	size := c.Status.Capacity.Storage()
	if size.Sign() <= 0 {
		return nil, nil, nil, fmt.Errorf("missing claim capacity")
	}
	identity := []string{owner, service, ns, string(c.UID), access}
	// A PV's CSI source is immutable. Leave older dedicated access point
	// bindings available to their existing leases when switching to reuse.
	if v.Spec.CSI != nil && v.Spec.CSI.Driver == "efs.csi.aws.com" {
		identity = append(identity, "reuse-efs", v.Spec.CSI.VolumeHandle)
	}
	digest := sha256.Sum256([]byte(strings.Join(identity, "/")))
	name := fmt.Sprintf("preview-storage-%x", digest[:12])
	info := &bindingInfo{Namespace: ns, Claim: name, Capacity: size.String(), Source: source + "/" + claim, Status: "Awaiting sync"}
	existing := v.Annotations["suparship.io/preview-owner"]
	grant := v.Annotations["suparship.io/preview-access"]
	if existing != "" && existing != owner {
		return nil, nil, nil, fmt.Errorf("source volume is approved for another project")
	}
	if existing == "" && grant != "" || grant != "" && grant != "rw" && grant != "ro" {
		return nil, nil, nil, fmt.Errorf("source volume has inconsistent approval annotations")
	}
	if existing != owner || grant != "rw" && !(ro && grant == "ro") {
		info.Status = "Approval required"
		info.Volume = v.Name
		info.version = v.ResourceVersion
		info.ApprovalID = fmt.Sprintf("%x", sha256.Sum256([]byte(name+"/"+v.Name+"/"+string(v.UID)+"/"+v.ResourceVersion)))
	}
	var vol core.PersistentVolumeSource
	switch {
	case v.Spec.NFS != nil:
		n := *v.Spec.NFS
		if n.ReadOnly && !ro || !path.IsAbs(n.Path) || path.Clean(n.Path) != n.Path || n.Path == "/" {
			return nil, nil, nil, fmt.Errorf("use a dedicated NFS export with compatible access")
		}
		n.ReadOnly = ro
		vol.NFS = &n
		info.Driver = "NFS"
	case v.Spec.CSI != nil:
		src := v.Spec.CSI
		if src.ReadOnly && !ro {
			return nil, nil, nil, fmt.Errorf("source is read-only")
		}
		info.Driver = src.Driver
		dst := &core.CSIPersistentVolumeSource{Driver: src.Driver, ReadOnly: ro, VolumeHandle: src.VolumeHandle}
		switch src.Driver {
		case "efs.csi.aws.com":
			if _, _, err := parseEFSAccessPoint(src.VolumeHandle); err != nil {
				return nil, nil, nil, err
			}
			for _, opt := range v.Spec.MountOptions {
				key, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(opt)), "=")
				if key == "accesspoint" || key == "ro" && !ro || key == "rw" && ro {
					return nil, nil, nil, fmt.Errorf("incompatible source EFS mount option %s", key)
				}
			}
		case "file.csi.azure.com":
			ref := src.NodeStageSecretRef
			parts := strings.Split(src.VolumeHandle, "#")
			if ref == nil || ref.Namespace != source || len(parts) < 3 || parts[1] == "" || parts[2] == "" || len(parts) > 3 && parts[3] != "" {
				return nil, nil, nil, fmt.Errorf("Azure Files requires a source namespace secret and a whole share")
			}
			for key, val := range src.VolumeAttributes {
				switch strings.ToLower(key) {
				case "foldername", "subdir", "sharesnapshot", "secretnamespace", "secretname", "server":
					if val != "" {
						return nil, nil, nil, fmt.Errorf("unsupported Azure Files option %s", key)
					}
				case "sharename":
					if val != parts[2] {
						return nil, nil, nil, fmt.Errorf("Azure share mismatch")
					}
				case "storageaccount":
					if val != parts[1] {
						return nil, nil, nil, fmt.Errorf("Azure account mismatch")
					}
				case "protocol":
					if val != "smb" {
						return nil, nil, nil, fmt.Errorf("only Azure SMB shares are supported")
					}
				}
			}
			dst.NodeStageSecretRef = ref.DeepCopy()
			dst.VolumeHandle = strings.Join(parts[:3], "#") + "##" + name + "#" + source
			dst.VolumeAttributes = map[string]string{"shareName": parts[2], "storageAccount": parts[1], "resourceGroup": parts[0]}
		default:
			return nil, nil, nil, fmt.Errorf("unsupported driver %s", src.Driver)
		}
		vol.CSI = dst
	default:
		return nil, nil, nil, fmt.Errorf("unsupported shared volume type")
	}
	modes := []core.PersistentVolumeAccessMode{core.ReadWriteMany}
	capacity := core.ResourceList{core.ResourceStorage: *size}
	pv := &core.PersistentVolume{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolume"}, ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: core.PersistentVolumeSpec{PersistentVolumeSource: vol, Capacity: capacity, AccessModes: modes, PersistentVolumeReclaimPolicy: core.PersistentVolumeReclaimRetain, ClaimRef: &core.ObjectReference{Namespace: ns, Name: name}}}
	if info.Driver == "efs.csi.aws.com" {
		pv.Spec.MountOptions = slices.Clone(v.Spec.MountOptions)
	}
	class := ""
	pvc := &core.PersistentVolumeClaim{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PersistentVolumeClaim"}, ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Annotations: map[string]string{"suparship.io/preview-owner": owner, "suparship.io/preview-access": access}}, Spec: core.PersistentVolumeClaimSpec{VolumeName: name, AccessModes: modes, StorageClassName: &class, Resources: core.VolumeResourceRequirements{Requests: capacity}}}
	live, err := api.PersistentVolumeClaims(ns).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		if live.Spec.VolumeName != name || live.Annotations["suparship.io/preview-owner"] != owner || live.Annotations["suparship.io/preview-access"] != access || live.DeletionTimestamp != nil {
			return nil, nil, nil, fmt.Errorf("conflicting preview claim")
		}
		if info.ApprovalID == "" {
			info.Status = string(live.Status.Phase)
		}
	} else if !apierrors.IsNotFound(err) {
		return nil, nil, nil, fmt.Errorf("cannot inspect destination claim")
	}
	return info, pv, pvc, nil
}

// Re-resolve the source from the saved project. The browser cannot supply a
// cluster, volume name, owner or arbitrary patch.
func (ah *appHandler) approveSharedStorage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service       string `json:"service"`
		SourceEnv     string `json:"sourceEnv"`
		Mode          string `json:"mode"`
		ApprovalID    string `json:"approvalID"`
		ApproveWrites bool   `json:"approveWrites"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.ApprovalID == "" || req.Service == "" || req.SourceEnv == "" || req.ApproveWrites != (req.Mode == domain.PreviewSharedRW) {
		writeJSON(w, 400, errorResponse{Error: "Confirm the selected source and access mode"})
		return
	}
	app, err := ah.appStore.GetApp(r.Context(), r.PathValue("project"), r.PathValue("app"))
	if err != nil {
		writeJSON(w, 404, errorResponse{Error: "Project unavailable"})
		return
	}
	info, err := ah.sharedStorage(r.Context(), app, req.Service, req.SourceEnv, req.Mode, false)
	if err != nil {
		writeJSON(w, 422, errorResponse{Error: err.Error()})
		return
	}
	if info.ApprovalID != req.ApprovalID || info.version == "" {
		writeJSON(w, 409, errorResponse{Error: "Source changed. Reopen settings and review the current volume."})
		return
	}
	access := "ro"
	if req.ApproveWrites {
		access = "rw"
	}
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"resourceVersion": info.version, "annotations": map[string]string{
		"suparship.io/preview-owner":       app.ProjectName + "/" + app.Name,
		"suparship.io/preview-access":      access,
		"suparship.io/preview-approved-by": sessionFromContext(r.Context()).Username,
	}}})
	_, err = info.client.CoreV1().PersistentVolumes().Patch(r.Context(), info.Volume, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		if apierrors.IsForbidden(err) {
			writeJSON(w, 403, errorResponse{Error: "The registered cluster credential needs patch permission on PV " + info.Volume})
			return
		}
		writeJSON(w, 409, errorResponse{Error: "Could not approve the source volume. Refresh settings and check cluster permissions."})
		return
	}
	writeJSON(w, 200, map[string]bool{"approved": true})
}
