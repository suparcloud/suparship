package gitops

import (
	"github.com/suparcloud/suparship/internal/domain"
	"strings"
	"testing"
)

func TestServiceSecretProjection(t *testing.T) {
	p := &Publisher{}
	app := &domain.App{ProjectName: "demo", Name: "crm"}
	env := AppPublishEnv{EnvName: "staging", ScopeKeys: ScopePresence{GlobalShared: true}, ServiceSecrets: map[string]ServiceSecretKeys{"worker": {Global: []string{"TOKEN", "OTHER"}, Environment: []string{"TOKEN"}}}}
	if p.buildComponentExternalSecret(env, app, domain.ComponentSpec{Name: "web"}, "ns") != nil {
		t.Fatal("sibling received worker secrets")
	}
	c := domain.ComponentSpec{Name: "worker"}
	cfg := p.buildComponentExternalSecret(env, app, c, "ns")
	if cfg == nil || len(cfg.Items) != 3 || !strings.HasSuffix(cfg.Items[1].Key, "service.demo.crm.worker.global") || !strings.HasSuffix(cfg.Items[2].Key, "service.demo.crm.worker.env-staging") {
		t.Fatalf("wrong precedence %+v", cfg)
	}
	inherit := false
	c.InheritAppVars = &inherit
	cfg = p.buildComponentExternalSecret(env, app, c, "ns")
	if cfg == nil || len(cfg.Items) != 0 || len(cfg.Data) != 2 || cfg.Data[1].SecretKey != "TOKEN" || !strings.HasSuffix(cfg.Data[1].ItemKey, "env-staging") {
		t.Fatalf("unexpected curated references %+v", cfg)
	}
}
