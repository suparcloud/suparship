package gitops

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/suparcloud/suparship/internal/domain"
	"gopkg.in/yaml.v3"
)

// Unique per lease and PVC service, or per slot for legacy leases. Never recycle a claim if teardown is
// still in progress when someone recreates the same PR.
func previewClaimName(id, service, slot string) string {
	sum := sha256.Sum256([]byte(id + "/" + service + "/" + slot))
	return fmt.Sprintf("preview-%x", sum[:12])
}

func (p *Publisher) previewStorageValues(repo string, app *domain.App, spec PreviewPublishSpec, service string, overlay map[string]any) (map[string]any, error) {
	l := app.RenderingPreview
	if l == nil {
		return overlay, nil
	}
	for _, d := range app.Spec.PreviewOverlayDependencies(spec.BaseEnv, service, overlay) {
		if !slices.ContainsFunc(l.Storage[service], func(m domain.PreviewMount) bool {
			return m.Name == d.Name && (m.Resource == "" || m.Resource == d.Resource && m.SourceClaim == d.Claim)
		}) {
			return nil, fmt.Errorf("%s has an unplanned PVC reference to %s, check preview storage and recreate the preview", service, d.Claim)
		}
	}
	if len(l.Storage[service]) == 0 {
		return overlay, nil
	}
	mounts := l.Storage[service]
	if l.StorageID == "" {
		return nil, fmt.Errorf("missing preview storage identity")
	}
	if err := domain.ValidatePreviewMounts(mounts); err != nil {
		return nil, err
	}
	values := deepCopyMap(overlay)
	if values == nil {
		values = map[string]any{}
	}
	dir := p.outputDir(repo, "_app-resources", "previews", spec.BaseEnv, app.ProjectName, spec.PreviewName, app.Name)
	for _, m := range mounts {
		claim := m.Claim
		if m.Shared() {
			if m.Namespace != spec.Namespace {
				return nil, fmt.Errorf("shared claim namespace mismatch")
			}
		} else {
			owner, slot := service, m.Name
			if m.Resource != "" {
				owner, slot = m.Resource, ""
			}
			claim = previewClaimName(l.StorageID, owner, slot)
			access := "ReadWriteOnce"
			if m.Mode == domain.PreviewDirectory {
				access = "ReadWriteMany"
			}
			pvc := map[string]any{
				"apiVersion": "v1", "kind": "PersistentVolumeClaim",
				"metadata": map[string]any{"name": claim, "namespace": spec.Namespace,
					"labels":      map[string]string{"suparship.io/preview": spec.PreviewName, "suparship.io/service": owner},
					"annotations": map[string]string{"argocd.argoproj.io/sync-wave": "-1"}},
				"spec": map[string]any{"accessModes": []string{access}, "storageClassName": m.StorageClass,
					"resources": map[string]any{"requests": map[string]string{"storage": m.Size}}},
			}
			data, err := yaml.Marshal(pvc)
			if err != nil {
				return nil, err
			}
			if err := p.writeFile(filepath.Join(dir, "component-"+claim+"-pvc.yaml"), data); err != nil {
				return nil, err
			}
		}
		ro := m.Mode == domain.PreviewSharedRO
		if m.Resource != "" {
			if err := rebindPreviewPVC(values, m, claim, ro); err != nil {
				return nil, err
			}
			continue
		}
		volume := map[string]any{"name": m.Name, "persistentVolumeClaim": map[string]any{"claimName": claim, "readOnly": ro}}
		mount := map[string]any{"name": m.Name, "mountPath": m.MountPath, "readOnly": ro}
		if err := setPreviewSlot(values, "volumes", volume); err != nil {
			return nil, err
		}
		if err := setPreviewSlot(values, "volumeMounts", mount); err != nil {
			return nil, err
		}
	}
	return values, nil
}

// Replace an existing PVC slot or append a new one. Never shadow a secret,
// config map, unrelated mount or ambiguous multi-mount slot.
func setPreviewSlot(values map[string]any, key string, item map[string]any) error {
	list, ok := values[key].([]any)
	if !ok && values[key] != nil {
		return fmt.Errorf("preview storage requires a list at %s", key)
	}
	found := -1
	for i, raw := range list {
		old, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid entry in %s", key)
		}
		if old["name"] != item["name"] {
			if key == "volumeMounts" && old["mountPath"] == item["mountPath"] {
				return fmt.Errorf("conflicting preview mount path")
			}
			continue
		}
		if found >= 0 || key == "volumes" && old["persistentVolumeClaim"] == nil {
			return fmt.Errorf("conflicting volume slot %s", item["name"])
		}
		found = i
	}
	if found < 0 {
		list = append(list, item)
	} else {
		list[found] = item
	}
	values[key] = list
	return nil
}

// Only platform-owned claims live in the per-PR resource tree. Shared claims
// remain outside it, including when the preview is pruned.
func (p *Publisher) prunePreviewClaims(repo string, app *domain.App, spec PreviewPublishSpec) error {
	dir := p.outputDir(repo, "_app-resources", "previews", spec.BaseEnv, app.ProjectName, spec.PreviewName, app.Name)
	files, err := filepath.Glob(filepath.Join(dir, "component-preview-*-pvc.yaml"))
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := os.Remove(file); err != nil {
			return err
		}
	}
	return nil
}

// A lease may redirect an existing slot only while it still points at the
// original claim. Preserve per-consumer paths, subPaths and stricter access.
func rebindPreviewPVC(values map[string]any, m domain.PreviewMount, claim string, ro bool) error {
	vols, _ := values["volumes"].([]any)
	mounts, _ := values["volumeMounts"].([]any)
	found, matched := false, false
	for _, raw := range vols {
		v, _ := raw.(map[string]any)
		if v["name"] != m.Name {
			continue
		}
		pvc, _ := v["persistentVolumeClaim"].(map[string]any)
		if found || pvc["claimName"] != m.SourceClaim {
			return fmt.Errorf("preview volume %s changed source", m.Name)
		}
		found = true
		pvc["claimName"] = claim
		if ro {
			pvc["readOnly"] = true
		}
	}
	for _, raw := range mounts {
		mount, _ := raw.(map[string]any)
		if mount["name"] != m.Name {
			continue
		}
		if mount["mountPath"] == m.MountPath {
			matched = true
		}
		if ro {
			mount["readOnly"] = true
		}
	}
	if !found || !matched {
		return fmt.Errorf("preview volume %s changed, recreate the preview", m.Name)
	}
	return nil
}
