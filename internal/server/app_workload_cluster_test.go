package server

import (
	"context"
	"fmt"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/k8s"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/runtime"
)

// minimalKubeconfig is just enough for clientcmd to build a REST config + client
// (no connection is made at build time, so the unreachable server is fine).
const minimalKubeconfig = `apiVersion: v1
kind: Config
clusters:
- name: c
  cluster:
    server: https://workload.invalid:6443
contexts:
- name: c
  context:
    cluster: c
    user: u
current-context: c
users:
- name: u
  user:
    token: x
`

// fakeKubeconfigGetter returns a kubeconfig only for clusters in have.
type fakeKubeconfigGetter struct{ have map[string]bool }

func (f fakeKubeconfigGetter) GetKubeconfig(_ context.Context, clusterName string) ([]byte, error) {
	if f.have[clusterName] {
		return []byte(minimalKubeconfig), nil
	}
	return nil, fmt.Errorf("cluster %q not registered", clusterName)
}

func orgWithEnvs(envs ...rbac.OrgEnvironment) *rbac.Org {
	return &rbac.Org{Name: "test", Environments: envs}
}

func TestWorkloadClusterClient(t *testing.T) {
	pool := k8s.NewClusterClientPool(fakeKubeconfigGetter{have: map[string]bool{"remote-1": true}})

	tests := []struct {
		name       string
		pool       *k8s.ClusterClientPool
		org        *rbac.Org
		envName    string
		wantClient bool
		wantErr    bool
	}{
		{
			name:    "no pool wired → local fallback",
			pool:    nil,
			org:     orgWithEnvs(rbac.OrgEnvironment{Name: "staging", ActiveClusterRef: "remote-1"}),
			envName: "staging",
		},
		{
			name:    "env bound to a registered remote cluster → remote client",
			pool:    pool,
			org:     orgWithEnvs(rbac.OrgEnvironment{Name: "staging", ClusterRefs: []string{"remote-1"}, ActiveClusterRef: "remote-1"}),
			envName: "staging", wantClient: true,
		},
		{
			name:    "ClusterRefs fallback when ActiveClusterRef empty → remote client",
			pool:    pool,
			org:     orgWithEnvs(rbac.OrgEnvironment{Name: "staging", ClusterRefs: []string{"remote-1"}}),
			envName: "staging", wantClient: true,
		},
		{
			name:    "env bound to an unregistered cluster → error, no local fallback",
			pool:    pool,
			org:     orgWithEnvs(rbac.OrgEnvironment{Name: "staging", ActiveClusterRef: "missing"}),
			envName: "staging", wantErr: true,
		},
		{
			name:    "env not bound to any cluster → local fallback",
			pool:    pool,
			org:     orgWithEnvs(rbac.OrgEnvironment{Name: "staging"}),
			envName: "staging",
		},
		{
			name:    "env not present in org → local fallback",
			pool:    pool,
			org:     orgWithEnvs(rbac.OrgEnvironment{Name: "prod", ActiveClusterRef: "remote-1"}),
			envName: "staging",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ah := &appHandler{orgProvider: &staticOrgProvider{org: tc.org}, clusterPool: tc.pool}
			client, err := ah.workloadClusterClient(context.Background(), "", "", tc.envName)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error for an unregistered cluster, got nil")
				}
				if client != nil {
					t.Error("client must be nil when the workload cluster is unreachable (no local fallback)")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantClient && client == nil {
				t.Error("expected a remote workload-cluster client, got nil")
			}
			if !tc.wantClient && client != nil {
				t.Error("expected nil (local fallback), got a remote client")
			}
		})
	}
}

func TestWorkloadClustersForEnv(t *testing.T) {
	pool := k8s.NewClusterClientPool(fakeKubeconfigGetter{have: map[string]bool{"c1": true, "c2": true}})
	ctx := context.Background()

	// active mode → only the active cluster.
	ah := &appHandler{clusterPool: pool, orgProvider: &staticOrgProvider{org: orgWithEnvs(
		rbac.OrgEnvironment{Name: "staging", ClusterRefs: []string{"c1", "c2"}, ActiveClusterRef: "c1", DeployMode: rbac.DeployModeActive},
	)}}
	clients, unreachable, routed := ah.workloadClustersForEnv(ctx, "", "", "staging")
	if !routed || len(clients) != 1 || clients[0].name != "c1" || len(unreachable) != 0 {
		t.Fatalf("active: got clients=%v unreachable=%v routed=%v", names(clients), unreachable, routed)
	}

	// all mode → every cluster.
	ah.orgProvider = &staticOrgProvider{org: orgWithEnvs(
		rbac.OrgEnvironment{Name: "staging", ClusterRefs: []string{"c1", "c2"}, DeployMode: rbac.DeployModeAll},
	)}
	clients, _, routed = ah.workloadClustersForEnv(ctx, "", "", "staging")
	if !routed || len(clients) != 2 {
		t.Fatalf("all: expected 2 clients, got %v (routed=%v)", names(clients), routed)
	}

	// all mode with an unregistered cluster → it lands in unreachable.
	ah.orgProvider = &staticOrgProvider{org: orgWithEnvs(
		rbac.OrgEnvironment{Name: "staging", ClusterRefs: []string{"c1", "missing"}, DeployMode: rbac.DeployModeAll},
	)}
	clients, unreachable, routed = ah.workloadClustersForEnv(ctx, "", "", "staging")
	if !routed || len(clients) != 1 || len(unreachable) != 1 || unreachable[0] != "missing" {
		t.Fatalf("unreachable: got clients=%v unreachable=%v", names(clients), unreachable)
	}

	// no pool → not routed (local fallback).
	ah.clusterPool = nil
	if _, _, r := ah.workloadClustersForEnv(ctx, "", "", "staging"); r {
		t.Error("no pool should not route")
	}
}

// A preview's status must be read from its BASE env's cluster — the preview's
// own name (e.g. "pr-712") is not a configured org env, so without base-env
// routing it falls back to the local cluster and always reads 0/0 "not deployed".
// Proof: with the base env "staging" bound to an unregistered cluster, enriching
// the preview surfaces that cluster as unreachable; routing on "pr-712" instead
// would not be routed at all (no such diagnostic).
func TestEnrichPreviewRoutesViaBaseEnv(t *testing.T) {
	pool := k8s.NewClusterClientPool(fakeKubeconfigGetter{have: map[string]bool{}})
	ah := &appHandler{
		clusterPool: pool,
		orgProvider: &staticOrgProvider{org: orgWithEnvs(
			rbac.OrgEnvironment{Name: "staging", ActiveClusterRef: "missing"},
		)},
	}
	env := &domain.AppEnvironment{
		AppName: "web", ProjectName: "voiceai", EnvName: "pr-712",
		EnvType: domain.AppEnvPreview, BaseEnv: "staging", Namespace: "voiceai-preview",
	}
	ah.enrichEnvWithLiveStatus(context.Background(), "web", env)

	if rows := appRuntimeStatusDTO(env.Status).Clusters; len(rows) != 1 || rows[0].ClusterRef != "missing" || rows[0].Phase != domain.StatusUnknown {
		t.Fatalf("missing preview target: %+v", rows)
	}
	found := false
	for _, d := range env.Status.Diagnostics {
		if d.Cluster == "missing" {
			found = true
		}
	}
	if !found {
		t.Fatalf("preview should route via base env 'staging' to cluster 'missing'; diagnostics=%+v", env.Status.Diagnostics)
	}
}

// A per-app-targeted app must resolve to ITS target cluster for live status —
// not the env's active cluster — else an app deployed to a non-active cluster
// (per-app cluster targeting) reads back as "not deployed" with no workloads or
// routes. This is the biglysales-tts regression.
func TestWorkloadClustersForEnv_HonorsPerAppTargetClusters(t *testing.T) {
	pool := k8s.NewClusterClientPool(fakeKubeconfigGetter{have: map[string]bool{"aks": true, "eks": true}})
	store := newMemAppStore()
	store.addApp(&domain.App{
		Name: "web", ProjectName: "demo",
		Spec: domain.AppSpec{EnvironmentDefaults: map[string]domain.EnvironmentOverride{
			"staging": {TargetClusters: []string{"eks"}}, // deploys to the non-active cluster
		}},
	})
	ah := &appHandler{
		clusterPool: pool,
		appStore:    store,
		orgProvider: &staticOrgProvider{org: orgWithEnvs(rbac.OrgEnvironment{
			Name: "staging", ClusterRefs: []string{"aks", "eks"},
			ActiveClusterRef: "aks", DeployMode: rbac.DeployModeActive,
		})},
	}
	ctx := context.Background()

	// The targeted app reads status from "eks", not the env-active "aks".
	clients, _, routed := ah.workloadClustersForEnv(ctx, "demo", "web", "staging")
	if !routed || len(clients) != 1 || clients[0].name != "eks" {
		t.Fatalf("per-app target: got clients=%v routed=%v, want [eks]", names(clients), routed)
	}

	// An untargeted app (empty appName) still resolves to the env's active cluster.
	clients, _, _ = ah.workloadClustersForEnv(ctx, "demo", "", "staging")
	if len(clients) != 1 || clients[0].name != "aks" {
		t.Errorf("untargeted: got %v, want [aks] (env active)", names(clients))
	}
}

func names(cs []namedClient) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.name
	}
	return out
}

func TestClusterRuntimeObservations(t *testing.T) {
	instances := []domain.WorkloadInstance{{Component: "api"}, {Component: "worker"}}
	api := &runtime.RuntimeInfo{Status: runtime.StatusHealthy, Replicas: 2, Available: 2, Image: "app:v1"}
	east := clusterObservation("east", instances, map[string]*runtime.RuntimeInfo{"api": api, "worker": {Status: runtime.StatusDegraded, Replicas: 1, Image: "worker:v2"}})
	west := clusterObservation("west", instances[:1], map[string]*runtime.RuntimeInfo{"api": api})
	dto := appRuntimeStatusDTO(domain.AppRuntimeStatus{Replicas: 5, Available: 4, Clusters: []domain.ClusterRuntimeStatus{east, west}})
	if dto.Replicas != 5 || dto.Available != 4 || len(dto.Clusters) != 2 {
		t.Fatalf("aggregate: %+v", dto)
	}
	if east.Phase != runtime.StatusDegraded || east.Replicas != 3 || east.Available != 2 || len(east.Components) != 2 || east.Components[1].Tag != "v2" || east.Image != "" {
		t.Fatalf("east: %+v", east)
	}
	if west.Phase != runtime.StatusHealthy || west.Replicas != 2 || west.Tag != "v1" {
		t.Fatalf("west: %+v", west)
	}
	if partial := clusterObservation("partial", instances, map[string]*runtime.RuntimeInfo{"api": api}); partial.Phase != runtime.StatusUnknown {
		t.Fatalf("partial: %+v", partial)
	}
}
