package changerequest

import (
	"encoding/json"
	"github.com/suparcloud/suparship/internal/domain"
	"testing"
)

func patchJSON(t *testing.T, s string) Patch {
	t.Helper()
	var p Patch
	if e := json.Unmarshal([]byte(s), &p); e != nil {
		t.Fatal(e)
	}
	return p
}
func TestPatchScope(t *testing.T) {
	for _, s := range []string{`{"replicaCount":3}`, `{"resources":{"requests":{"cpu":"100m","memory":"128Mi"},"limits":{"cpu":"2"}}}`} {
		if e := ValidatePatch(patchJSON(t, s)); e != nil {
			t.Fatal(e)
		}
	}
	for _, s := range []string{`{}`, `{"image":{"tag":"other"}}`, `{"replicaCount":1.5}`, `{"replicaCount":-1}`, `{"replicaCount":10001}`, `{"resources":{"requests":{"cpu":"secret"}}}`, `{"resources":{"requests":{"memory":"-1Mi"}}}`, `{"resources":{"env":{"cpu":"1"}}}`, `{"resources":{"limits":{"password":"abc"}}}`, `{"replicaCount":null}`} {
		if ValidatePatch(patchJSON(t, s)) == nil {
			t.Fatalf("accepted %s", s)
		}
	}
}
func TestApplyPreservesOtherFieldsAndEnvironments(t *testing.T) {
	s := Scope{Environment: "prod", Component: "api"}
	a := &domain.App{Spec: domain.AppSpec{EnvironmentDefaults: map[string]domain.EnvironmentOverride{"prod": {ComponentValues: map[string]map[string]any{"api": {"image": map[string]any{"tag": "v2"}, "resources": map[string]any{"limits": map[string]any{"memory": "512Mi"}}}, "worker": {"replicaCount": float64(4)}}}, "staging": {RawValues: map[string]any{"replicaCount": float64(1)}}}}}
	p := patchJSON(t, `{"resources":{"requests":{"cpu":"200m"}}}`)
	before := Selected(Values(a, s), p)
	Apply(a, s, p)
	if Digest(Selected(Values(a, s), p)) != Digest(p) {
		t.Fatal("patch not applied")
	}
	if Digest(before) == Digest(p) {
		t.Fatal("missing prior values must differ from proposal")
	}
	if Values(a, s)["image"].(map[string]any)["tag"] != "v2" || a.Spec.EnvironmentDefaults["staging"].RawValues["replicaCount"] != float64(1) || a.Spec.EnvironmentDefaults["prod"].ComponentValues["worker"]["replicaCount"] != float64(4) {
		t.Fatal("unrelated configuration changed")
	}
	if Values(a, s)["resources"].(map[string]any)["limits"].(map[string]any)["memory"] != "512Mi" {
		t.Fatal("resource sibling lost")
	}
}
func testConfig() Config {
	return Config{Repository: "org/gitops", EligibilityRepository: "org/apps", Branch: "main", AppID: 1, InstallationID: 2, PrivateKeyFile: "key", WebhookSecretFile: "secret", ArgoServer: "argo.example.com", ArgoTokenFile: "token", PublicURL: "https://ship.example.com", Scopes: []Scope{{Project: "demo", App: "api", Environment: "prod", ValuesPath: "gitops-output/envs/prod/demo/api/values.yaml", ArgoApplication: "api-prod"}}}
}
func TestConfigRejectsCrossScopePaths(t *testing.T) {
	c := testConfig()
	if e := c.Validate(); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"../values.yaml", "gitops-output/envs/staging/demo/api/values.yaml", "gitops-output/envs/prod/other/api/values.yaml", "gitops-output/envs/prod/demo/api/../../values.yaml"} {
		bad := Clone(c)
		bad.Scopes[0].ValuesPath = p
		if bad.Validate() == nil {
			t.Fatalf("accepted %s", p)
		}
	}
}
