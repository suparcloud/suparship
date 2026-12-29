package servicemigration

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/projectrelease"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestRestoreIsolated(t *testing.T) {
	ctx := context.Background()
	cms := fixture(t)
	snapshot, err := Convert("voiceai", cms)
	if err != nil {
		t.Fatal(err)
	}
	namespace := "restore-drill"
	client := fake.NewSimpleClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: namespace}})
	result, err := RestoreIsolated(ctx, client, namespace, snapshot)
	if err != nil || len(result.Created) != len(cms) {
		t.Fatal(result, err)
	}
	if result, err = RestoreIsolated(ctx, client, namespace, snapshot); err != nil || len(result.Existing) != len(cms) || len(result.Created) != 0 {
		t.Fatal(result, err)
	}
	if _, err := RestoreIsolated(ctx, client, project.Namespace, snapshot); err == nil {
		t.Fatal("control-plane restore allowed")
	}
	cm, err := client.CoreV1().ConfigMaps(namespace).Get(ctx, cms[0].Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cm.Data[project.ConfigMapKey] = "modified"
	if _, err := client.CoreV1().ConfigMaps(namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreIsolated(ctx, client, namespace, snapshot); err == nil {
		t.Fatal("overwrote existing record")
	}
	cm, err = client.CoreV1().ConfigMaps(namespace).Get(ctx, cms[0].Name, metav1.GetOptions{})
	if err != nil || cm.Data[project.ConfigMapKey] != "modified" {
		t.Fatal("existing record changed", err)
	}
}

func TestReconcileAfterDeployment(t *testing.T) {
	ctx := context.Background()
	root, p, git := adoptionFixture(t)
	proj := project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: "voiceai"}, Spec: project.ProjectSpec{Environments: []project.Environment{{Name: "prod", Order: 1}}}}
	raw, err := proj.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	app := domain.App{Name: "api", ProjectName: "voiceai", Spec: domain.AppSpec{Template: domain.AppTemplateRef{Name: "web", Version: "1"}, CD: domain.CDConfig{Managed: true}}}
	a, _ := json.Marshal(app)
	client := fake.NewSimpleClientset(
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: proj.ConfigMapName(), Namespace: project.Namespace, ResourceVersion: "1"}, Data: map[string]string{project.ConfigMapKey: string(raw)}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "suparship-app-voiceai-api", Namespace: project.Namespace, ResourceVersion: "1", Labels: map[string]string{"suparship.io/project": "voiceai", "suparship.io/type": "app"}}, Data: map[string]string{"app.json": string(a)}},
	)
	snapshot, err := Inventory(ctx, client, "voiceai")
	if err != nil {
		t.Fatal(err)
	}
	id := snapshot.Plan.Services[0].ID
	p.Generation = snapshot.Plan.Fingerprint
	p.Ownership.Generation = p.Generation
	p.Destination.Bindings = map[string][]projectrelease.Binding{id: p.Destination.Bindings["svc"]}
	p.Ownership.Destination = p.Destination
	p.Baseline.Services = map[string]projectrelease.Artifact{id: p.Baseline.Services["svc"]}
	p.ReleaseID = p.Baseline.ID()
	if _, err := ImportShadow(ctx, client, snapshot, "operator", "backup"); err != nil {
		t.Fatal(err)
	}
	git("checkout", "--detach")
	adoption, err := CommitAdoption(ctx, root, p)
	if err != nil {
		t.Fatal(err)
	}
	git("checkout", "main")
	next := p.Baseline.Services[id]
	next.Tag = "v2"
	next.Digest = "sha256:" + strings.Repeat("c", 64)
	p.Baseline.Services[id] = next
	pointer, _ := json.Marshal(p.Baseline)
	write := func(file string, b []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, file), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("pointer.json", pointer)
	values := "image:\n  repository: example/api\n  tag: v2\n  digest: " + next.Digest + "\n"
	write("values.yaml", []byte(values))
	git("add", ".")
	git("commit", "-m", "deploy v2")
	base := git("rev-parse", "main")
	out, err := Reconcile(ctx, client, root, "voiceai", "prod", "main", base, adoption)
	if err != nil || out.State != "legacy-replay-candidate" || len(out.Versions) != 1 || !out.Versions[0].Changed || out.Versions[0].Current != next || out.Versions[0].App != "api" {
		t.Fatal(out, err)
	}
	write("values.yaml", []byte(values+"replicas: 5\n"))
	git("add", "values.yaml")
	git("commit", "-m", "non-image drift")
	base = git("rev-parse", "main")
	out, err = Reconcile(ctx, client, root, "voiceai", "prod", "main", base, adoption)
	if err != nil || out.State != "blocked" || len(out.Blockers) == 0 {
		t.Fatal(out, err)
	}
	if git("status", "--porcelain") != "" || git("rev-parse", "main") != base {
		t.Fatal("reconcile mutated Git")
	}
}
