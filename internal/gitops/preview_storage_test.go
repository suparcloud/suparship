package gitops_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"gopkg.in/yaml.v3"
)

func TestPreviewStoragePublication(t *testing.T) {
	for _, composed := range []bool{false, true} {
		t.Run(map[bool]string{true: "composed", false: "standalone"}[composed], func(t *testing.T) {
			dir := t.TempDir()
			p, err := gitops.NewPublisher(gitops.PublisherConfig{RepoURL: "https://git/repo.git", ArgoCDRepoURL: "https://git/repo.git", SyncAutomated: true, TemplateLoader: keyedTemplateLoader{"web-service": "web"}})
			if err != nil {
				t.Fatal(err)
			}
			tpl := domain.AppTemplateRef{Name: "web-service"}
			values := map[string]any{"volumes": []any{map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "stable"}}, map[string]any{"name": "config", "configMap": map[string]any{"name": "other"}}}}
			a := &domain.App{Name: "api", ProjectName: "demo", Spec: domain.AppSpec{Template: tpl, Composed: composed, Components: []domain.ComponentSpec{{Name: "web", Enabled: true, Template: &tpl, Type: domain.ComponentWeb, Values: values}}, RawValues: values}}
			a.RenderingPreview = &domain.PreviewLease{StorageID: "one", Storage: map[string][]domain.PreviewMount{"web": {
				{Name: "data", Mode: domain.PreviewEmpty, MountPath: "/data", StorageClass: "gp3", Size: "2Gi"},
				{Name: "media", Mode: domain.PreviewDirectory, MountPath: "/media", StorageClass: "efs", Size: "3Gi"},
				{Name: "assets", Mode: domain.PreviewSharedRO, MountPath: "/assets", Namespace: "demo-previews", Claim: "assets"},
			}}}
			spec := gitops.PreviewPublishSpec{PreviewName: "pr-42", BaseEnv: "staging", Namespace: "demo-previews", ClusterServer: "https://kubernetes.default.svc"}
			publish := func() string {
				t.Helper()
				if err := p.PublishPreviewForTest(dir, a, spec); err != nil {
					t.Fatal(err)
				}
				root := filepath.Join(dir, "previews", "staging", "demo", "pr-42", "api")
				if composed {
					root = filepath.Join(root, "components", "web")
				}
				raw, err := os.ReadFile(filepath.Join(root, "values.yaml"))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), "stable") || !strings.Contains(string(raw), "other") || strings.Count(string(raw), "readOnly: true") != 2 || !strings.Contains(string(raw), "claimName: assets") {
					t.Fatalf("mounts %s", raw)
				}
				var parsed map[string]any
				if err := yaml.Unmarshal(raw, &parsed); err != nil {
					t.Fatal(err)
				}
				return parsed["volumes"].([]any)[0].(map[string]any)["persistentVolumeClaim"].(map[string]any)["claimName"].(string)
			}
			first := publish()
			if again := publish(); first != again {
				t.Fatal("claim changed on redeploy")
			}
			resources := filepath.Join(dir, "_app-resources", "previews", "staging", "demo", "pr-42", "api")
			claims, _ := filepath.Glob(filepath.Join(resources, "component-*-pvc.yaml"))
			if len(claims) != 2 {
				t.Fatalf("expected exactly two owned claims, got %v", claims)
			}
			raw, err := os.ReadFile(filepath.Join(resources, "component-"+first+"-pvc.yaml"))
			if err != nil || !strings.Contains(string(raw), "ReadWriteOnce") || !strings.Contains(string(raw), "storageClassName: gp3") {
				t.Fatalf("bad PVC %s %v", raw, err)
			}
			if removed, err := p.DeletePreviewForTest(dir, "demo", "pr-42", "api", "staging"); err != nil || !removed {
				t.Fatalf("prune: %v", err)
			}
			if _, err := os.Stat(resources); !os.IsNotExist(err) {
				t.Fatal("orphaned preview claim")
			}
			a.RenderingPreview.StorageID = "two"
			if first == publish() {
				t.Fatal("recreated preview reused a claim")
			}
			if values["volumes"].([]any)[0].(map[string]any)["persistentVolumeClaim"].(map[string]any)["claimName"] != "stable" {
				t.Fatal("modified stable config")
			}
		})
	}
}

func TestPreviewPVCSharedByWorkloads(t *testing.T) {
	dir := t.TempDir()
	p, err := gitops.NewPublisher(gitops.PublisherConfig{RepoURL: "https://git/repo.git", ArgoCDRepoURL: "https://git/repo.git", SyncAutomated: true, TemplateLoader: keyedTemplateLoader{"web-service": "web"}})
	if err != nil {
		t.Fatal(err)
	}
	tpl := domain.AppTemplateRef{Name: "web-service"}
	a := &domain.App{Name: "api", ProjectName: "demo", Spec: domain.AppSpec{Template: tpl, Composed: true}}
	lease := &domain.PreviewLease{StorageID: "one", Storage: map[string][]domain.PreviewMount{}}
	a.RenderingPreview = lease
	for _, service := range []string{"web", "worker"} {
		slot := service + "-files"
		a.Spec.Components = append(a.Spec.Components, domain.ComponentSpec{Name: service, Enabled: true, Template: &tpl, Type: domain.ComponentWeb, Values: map[string]any{
			"volumes":      []any{map[string]any{"name": slot, "persistentVolumeClaim": map[string]any{"claimName": "public-uploads"}}},
			"volumeMounts": []any{map[string]any{"name": slot, "mountPath": "/" + service, "subPath": "images"}},
		}})
		lease.Storage[service] = []domain.PreviewMount{{Resource: "public-uploads", SourceClaim: "public-uploads", Name: slot, MountPath: "/" + service, Mode: domain.PreviewDirectory, StorageClass: "efs", Size: "1Gi"}}
	}
	spec := gitops.PreviewPublishSpec{PreviewName: "pr-42", BaseEnv: "staging", Namespace: "demo-previews", ClusterServer: "https://kubernetes.default.svc"}
	if err := p.PublishPreviewForTest(dir, a, spec); err != nil {
		t.Fatal(err)
	}
	root := "previews/staging/demo/pr-42/api"
	claims, err := filepath.Glob(filepath.Join(dir, "_app-resources", root, "component-*-pvc.yaml"))
	if err != nil || len(claims) != 1 {
		t.Fatalf("claims %v %v", claims, err)
	}
	claim := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(claims[0]), "component-"), "-pvc.yaml")
	for service := range lease.Storage {
		data, err := os.ReadFile(filepath.Join(dir, root, "components", service, "values.yaml"))
		if err != nil || !strings.Contains(string(data), "claimName: "+claim) || !strings.Contains(string(data), "mountPath: /"+service) || !strings.Contains(string(data), "subPath: images") {
			t.Fatalf("%s: %v %s", service, err, data)
		}
	}
}
