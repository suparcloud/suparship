package server

import (
	"bytes"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/registry"
	"github.com/suparcloud/suparship/internal/tpl"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	sigyaml "sigs.k8s.io/yaml"
)

// Opt in explicitly. Never use the ambient Kubernetes context, log the live
// configuration or persist a file containing operator variables.
func TestExportLocalKind(t *testing.T) {
	if os.Getenv("SUPARSHIP_TEST_LOCAL_EXPORT") != "1" {
		t.Skip("requires the local Tilt stack")
	}
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{CurrentContext: "kind-suparship-dev"},
	).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client := kubernetes.NewForConfigOrDie(config)
	h := exportHandler{
		kubeClient:            client,
		dynClient:             dynamic.NewForConfigOrDie(config),
		logger:                slog.New(slog.NewTextHandler(io.Discard, nil)),
		orgProvider:           rbac.NewK8sOrgProvider(client, nil),
		clusterStore:          kube.NewK8sClusterStore(client),
		gitopsConfigStore:     gitops.NewConfigStore(client),
		registryStore:         registry.NewStore(client),
		templateRegistryStore: tpl.NewRegistryStore(client),
		reviewManager:         &changerequest.Manager{Store: &changerequest.Store{Client: client}},
	}
	w := httptest.NewRecorder()
	h.handleExport(w, httptest.NewRequest("GET", "/api/v1/org/export?format=yaml&includeSecrets=1", nil))
	if w.Code != 200 {
		t.Fatalf("export HTTP %d", w.Code)
	}
	var v helmValues
	if err := sigyaml.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatal("invalid values")
	}
	counts := map[string]int{}
	for _, obj := range v.ExtraObjects {
		kind, _ := obj["kind"].(string)
		counts[kind]++
	}
	t.Logf("environments=%d clusters=%d registries=%d sealed=%d external=%d", len(v.Environments), len(v.Clusters), len(v.Registries), counts["SealedSecret"], counts["ExternalSecret"])
	cmd := exec.Command("helm", "template", "suparship", "../../charts/suparship", "-n", "suparship-system", "-f", "-", "--show-only", "templates/configmap-org.yaml")
	cmd.Stdin = bytes.NewReader(w.Body.Bytes())
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal("Helm render failed")
	}
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := sigyaml.Unmarshal(raw, &cm); err != nil {
		t.Fatal("invalid rendered ConfigMap")
	}
	org, err := rbac.ParseOrg([]byte(cm.Data["org.yaml"]))
	if err != nil || org.Name != v.Org.Name || len(org.Environments) != len(v.Environments) || len(org.Teams) != len(v.Teams) || len(org.RoleBindings) != len(v.RoleBindings) {
		t.Fatal("invalid organization after rendering")
	}
}
