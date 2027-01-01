package gitops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestIndependentSharedBinding(t *testing.T) {
	p := Publisher{cfg: PublisherConfig{SubPath: "team", Branch: "develop", ArgoCDRepoURL: "https://git.example/repo"}}
	dir := t.TempDir()
	pv := &core.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "preview-storage-demo"}}
	pvc := &core.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: pv.Name, Namespace: "crm-v2-previews"}}
	if err := p.writeSharedBinding(dir, "https://staging", pv, pvc); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string][]string{
		"_infra/preview-storage-demo-app.yaml":                  {"CreateNamespace=true", "prune: false", "team/_preview-infrastructure/preview-storage-demo", "targetRevision: develop", "server: https://staging", "namespace: crm-v2-previews"},
		"_infra/preview-storage-demo-project.yaml":              {"kind: PersistentVolume", "kind: PersistentVolumeClaim", "kind: Namespace"},
		"_preview-infrastructure/preview-storage-demo/pv.yaml":  {"name: preview-storage-demo"},
		"_preview-infrastructure/preview-storage-demo/pvc.yaml": {"namespace: crm-v2-previews"},
	} {
		b, err := os.ReadFile(filepath.Join(dir, "team", file))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range want {
			if !strings.Contains(string(b), s) {
				t.Errorf("%s missing %s: %s", file, s, b)
			}
		}
	}
}
