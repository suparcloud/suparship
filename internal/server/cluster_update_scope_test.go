package server

import (
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
)

func TestStagingClusterUpdate(t *testing.T) {
	base := &domain.AppEnvironment{EnvName: "staging", EnvType: domain.AppEnvStaging}
	higher := &domain.AppEnvironment{EnvName: "next", EnvType: domain.AppEnvStaging, Order: 2}
	envs := []*domain.AppEnvironment{higher, base}
	req := updateAppRequest{ClusterOverrides: map[string]map[string]domain.ClusterValueOverride{"staging": {}}}
	if stagingClusterUpdate(req, envs) != base {
		t.Fatal("clearing one base override should publish only staging")
	}
	if stagingClusterUpdate(req, nil) != nil {
		t.Fatal("no persisted target")
	}
	req.EnvRawValues = map[string]map[string]any{"prod": {"x": 1}}
	if stagingClusterUpdate(req, envs) != nil {
		t.Fatal("mixed update must retain full publication")
	}
	req.EnvRawValues = nil
	req.ClusterOverrides["next"] = nil
	if stagingClusterUpdate(req, envs) != nil {
		t.Fatal("multiple targets")
	}
	delete(req.ClusterOverrides, "staging")
	if stagingClusterUpdate(req, envs) != nil {
		t.Fatal("must not materialize higher environment")
	}
}
