package domain

import (
	"fmt"
	"path"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

// PreviewMount describes a volume slot on a consuming workload. The storage
// service itself never needs to run as part of a PR.
type PreviewMount struct {
	SourceEnv    string `json:"sourceEnv,omitempty" yaml:"sourceEnv,omitempty"`
	Resource     string `json:"resource,omitempty" yaml:"resource,omitempty"`
	SourceClaim  string `json:"sourceClaim,omitempty" yaml:"sourceClaim,omitempty"`
	Name         string `json:"name,omitempty" yaml:"name,omitempty"`
	MountPath    string `json:"mountPath,omitempty" yaml:"mountPath,omitempty"`
	Mode         string `json:"mode" yaml:"mode"`
	StorageClass string `json:"storageClass,omitempty" yaml:"storageClass,omitempty"`
	Size         string `json:"size,omitempty" yaml:"size,omitempty"`
	Claim        string `json:"claim,omitempty" yaml:"claim,omitempty"`
	Namespace    string `json:"namespace,omitempty" yaml:"namespace,omitempty"`
}

const (
	PreviewEmpty     = "empty"
	PreviewDirectory = "isolated-directory"
	PreviewSharedRO  = "shared-read-only"
	PreviewSharedRW  = "shared-read-write"
)

func (m PreviewMount) Shared() bool { return m.Mode == PreviewSharedRO || m.Mode == PreviewSharedRW }

func ValidatePreviewMounts(mounts []PreviewMount) error {
	if len(mounts) > 16 {
		return fmt.Errorf("at most 16 preview mounts per service")
	}
	names, paths := map[string]bool{}, map[string]bool{}
	for _, m := range mounts {
		if len(validation.IsDNS1123Label(m.Name)) != 0 || names[m.Name] {
			return fmt.Errorf("use unique DNS volume names")
		}
		if !path.IsAbs(m.MountPath) || path.Clean(m.MountPath) != m.MountPath || m.MountPath == "/" || strings.ContainsAny(m.MountPath, "\x00\r\n:") || strings.Contains(m.MountPath, "((") || paths[m.MountPath] {
			return fmt.Errorf("use a unique absolute directory for each mount")
		}
		names[m.Name], paths[m.MountPath] = true, true
		if err := m.ValidatePolicy(); err != nil {
			return err
		}
	}
	return nil
}

func (m PreviewMount) ValidatePolicy() error {
	switch m.Mode {
	case PreviewEmpty, PreviewDirectory:
		q, err := resource.ParseQuantity(m.Size)
		if err != nil || q.Sign() <= 0 || len(validation.IsDNS1123Subdomain(m.StorageClass)) != 0 || m.Claim != "" || m.Namespace != "" {
			return fmt.Errorf("%s requires a storage class and positive capacity, without an existing claim", m.Name)
		}
	case PreviewSharedRO, PreviewSharedRW:
		if len(validation.IsDNS1123Subdomain(m.Claim)) != 0 || len(validation.IsDNS1123Label(m.Namespace)) != 0 || m.Size != "" || m.StorageClass != "" {
			return fmt.Errorf("%s requires a preview namespace and existing shared claim only", m.Name)
		}
	default:
		return fmt.Errorf("unsupported preview storage mode for %s", m.Name)
	}
	return nil
}

const AmbiguousPVC = "<ambiguous>"

func (c ComponentSpec) IsPVC() bool {
	return c.Template != nil && c.Template.Name == "persistent-volume-claim"
}

// PreviewDependency records a chart reference, independently of whether
// the resource has a preview policy or the consumer is currently selected.
type PreviewDependency struct {
	Resource  string `json:"resource"`
	Service   string `json:"service"`
	Claim     string `json:"claim"`
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
}

// PreviewDependencies uses the same list replacement precedence as composed
// preview overlays. Volume slot names are local to each workload.
func (s AppSpec) PreviewDependencies(base string) []PreviewDependency {
	return s.previewDependencies(base, s.Components)
}

// Check the final chart overlay too, including platform defaults and changes since lease creation.
func (s AppSpec) PreviewOverlayDependencies(base, service string, overlay map[string]any) []PreviewDependency {
	return s.previewDependencies(base, []ComponentSpec{{Name: service, Values: overlay}})
}

func (s AppSpec) previewDependencies(base string, workloads []ComponentSpec) []PreviewDependency {
	values := func(c ComponentSpec, key string) any {
		v := c.Values[key]
		for _, env := range []string{base, PreviewOverrideKey} {
			if x, ok := s.EnvironmentDefaults[env].ComponentValues[c.Name][key]; ok {
				v = x
			}
		}
		return v
	}
	claims := map[string]string{}
	for _, c := range s.Components {
		if !c.IsPVC() {
			continue
		}
		for _, key := range []string{"", "claimName", "fullnameOverride", "name"} {
			name := c.Name
			if key != "" {
				name, _ = values(c, key).(string)
			}
			if name == "" {
				continue
			}
			if old := claims[name]; old != "" && old != c.Name {
				claims[name] = AmbiguousPVC
			} else {
				claims[name] = c.Name
			}
		}
	}
	var deps []PreviewDependency
	if len(claims) == 0 {
		return nil
	}
	for _, c := range workloads {
		if c.IsPVC() {
			continue
		}
		vols, _ := values(c, "volumes").([]any)
		mounts, _ := values(c, "volumeMounts").([]any)
		for _, raw := range vols {
			vol, _ := raw.(map[string]any)
			pvc, _ := vol["persistentVolumeClaim"].(map[string]any)
			claim, _ := pvc["claimName"].(string)
			owner := claims[claim]
			if owner == "" {
				continue
			}
			slot, _ := vol["name"].(string)
			dep := PreviewDependency{Resource: owner, Service: c.Name, Claim: claim, Name: slot}
			for _, rawMount := range mounts {
				mount, _ := rawMount.(map[string]any)
				if mount["name"] == slot {
					dep.MountPath, _ = mount["mountPath"].(string)
					break
				}
			}
			deps = append(deps, dep)
		}
	}
	return deps
}
