package server

import (
	"reflect"
	"slices"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
)

func (p *previewOverridePatch) appliesTo(env *domain.AppEnvironment) bool {
	if env.EnvType != domain.AppEnvPreview {
		return false
	}
	if p == nil {
		return true
	}
	if p.BaseEnv != env.BaseEnv {
		return false
	}
	lease := env.PreviewLease
	return lease == nil || (lease.ExpiresAt.After(time.Now()) && slices.Contains(lease.Services, p.Service))
}

// Preview-band overlays do not change stable or validation inputs. Keep these
// saves out of stable publication and its validation lifecycle lease. Unknown or
// mixed request fields conservatively retain the full publication path.
func previewValuesOnly(req updateAppRequest) bool {
	if req.PreviewOverride != nil {
		req.PreviewOverride = nil
		return reflect.DeepEqual(req, updateAppRequest{})
	}
	if len(req.EnvRawValues)+len(req.EnvComponentValues)+len(req.EnvComponentEnvVars) == 0 {
		return false
	}
	for env := range req.EnvRawValues {
		if env != "preview" {
			return false
		}
	}
	for env := range req.EnvComponentValues {
		if env != "preview" {
			return false
		}
	}
	for env := range req.EnvComponentEnvVars {
		if env != "preview" {
			return false
		}
	}
	req.EnvRawValues = nil
	req.EnvComponentValues = nil
	req.EnvComponentEnvVars = nil
	return reflect.DeepEqual(req, updateAppRequest{})
}

// A cluster overlay on an existing staging environment changes no release
// bindings. Avoid regenerating other environments and their promotion stages.
func stagingClusterUpdate(req updateAppRequest, persisted []*domain.AppEnvironment) *domain.AppEnvironment {
	if len(req.ClusterOverrides) != 1 {
		return nil
	}
	overrides := req.ClusterOverrides
	req.ClusterOverrides = nil
	if !reflect.DeepEqual(req, updateAppRequest{}) {
		return nil
	}
	env := domain.BaseEnvironment(persisted, domain.ManagedValidationEnv)
	if env == nil || env.EnvType != domain.AppEnvStaging {
		return nil
	}
	if _, ok := overrides[env.EnvName]; !ok {
		return nil
	}
	return env
}

func editedEnvironments(req updateAppRequest) map[string]bool {
	names := map[string]bool{}
	for name := range req.EnvRawValues {
		names[name] = true
	}
	for name := range req.EnvComponentValues {
		names[name] = true
	}
	for name := range req.EnvComponentEnvVars {
		names[name] = true
	}
	for name := range req.ClusterOverrides {
		names[name] = true
	}
	req.EnvRawValues = nil
	req.EnvComponentValues = nil
	req.EnvComponentEnvVars = nil
	req.ClusterOverrides = nil
	if !reflect.DeepEqual(req, updateAppRequest{}) {
		return nil
	}
	return names
}
