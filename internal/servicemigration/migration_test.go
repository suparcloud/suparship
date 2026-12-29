package servicemigration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	"github.com/suparcloud/suparship/internal/projectrelease"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func fixture(t *testing.T) []corev1.ConfigMap {
	t.Helper()
	p := project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: "voiceai"}, Spec: project.ProjectSpec{
		Environments: []project.Environment{{Name: "prod", Order: 1, ClusterRefs: []string{"east", "west"}}},
		Services:     []project.Service{{Name: "legacy", Template: project.TemplateRef{Name: "web", Version: "1"}}},
	}}
	raw, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	template := domain.AppTemplateRef{Name: "web", Version: "1"}
	a := domain.App{Name: "api", ProjectName: "voiceai", Spec: domain.AppSpec{Template: template, Stack: "stack", Values: map[string]any{"secret-looking": "DO_NOT_PRINT"},
		Components:          []domain.ComponentSpec{{Name: "web", Enabled: true, Template: &template}, {Name: "worker", Enabled: true, Template: &template}, {Name: "db", Stateful: true, Enabled: true, Template: &template}},
		EnvironmentDefaults: map[string]domain.EnvironmentOverride{"prod": {TargetClusters: []string{"east", "west"}, PinnedImageTag: "v1", TemplateVersions: map[string]string{"worker": "2"}}},
	}}
	makeCM := func(name, typ, key string, v any) corev1.ConfigMap {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: project.Namespace, ResourceVersion: "1", Labels: map[string]string{"suparship.io/project": "voiceai", "suparship.io/type": typ}}, Data: map[string]string{key: string(b)}}
	}
	return []corev1.ConfigMap{
		{ObjectMeta: metav1.ObjectMeta{Name: "suparship-project-voiceai", Namespace: project.Namespace, ResourceVersion: "1"}, Data: map[string]string{project.ConfigMapKey: string(raw)}},
		makeCM("suparship-app-voiceai-api", "app", "app.json", a),
		makeCM("suparship-stack-voiceai-stack", "stack", "stack.json", domain.Stack{Name: "stack", ProjectName: "voiceai"}),
		makeCM("suparship-appenv-voiceai-api-prod", "app-environment", "env.json", domain.AppEnvironment{AppName: "api", ProjectName: "voiceai", EnvName: "prod", Namespace: "existing", EnvType: domain.AppEnvProd}),
	}
}

func TestDeterministicInventoryAndShadowRollback(t *testing.T) {
	ctx := context.Background()
	cms := fixture(t)
	client := fake.NewSimpleClientset()
	for i := range cms {
		if _, err := client.CoreV1().ConfigMaps(project.Namespace).Create(ctx, &cms[i], metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Inventory(ctx, client, "voiceai")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Plan.Services) != 4 || len(s.Plan.Blockers) != 0 || len(s.Plan.Destinations) != 4 {
		t.Fatal(s.Plan)
	}
	b, _ := json.Marshal(s.Plan)
	if strings.Contains(string(b), "DO_NOT_PRINT") {
		t.Fatal("value exposed")
	}
	for _, d := range s.Plan.Destinations {
		if !d.ImportedUnverified {
			t.Fatal("verified legacy baseline")
		}
	}
	r, err := Convert("voiceai", []corev1.ConfigMap{cms[3], cms[1], cms[0], cms[2]})
	if err != nil || !reflect.DeepEqual(r.Plan, s.Plan) {
		t.Fatal("non-deterministic inventory", err)
	}
	record, err := ImportShadow(ctx, client, s, "operator", "backup.json")
	if err != nil {
		t.Fatal(err)
	}
	repeat, err := ImportShadow(ctx, client, s, "operator", "backup-2.json")
	if err != nil || !reflect.DeepEqual(repeat, record) {
		t.Fatal("retry", err)
	}
	if err := RollbackShadow(ctx, client, "voiceai", "wrong"); err == nil {
		t.Fatal("wrong generation accepted")
	}
	if err := RollbackShadow(ctx, client, "voiceai", record.Generation); err != nil {
		t.Fatal(err)
	}
	after, err := Inventory(ctx, client, "voiceai")
	if err != nil || !reflect.DeepEqual(after.Plan, s.Plan) {
		t.Fatal("rollback affected legacy", err)
	}
	changed := cms[1].DeepCopy()
	changed.ResourceVersion = "2"
	if _, err := client.CoreV1().ConfigMaps(project.Namespace).Update(ctx, changed, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportShadow(ctx, client, s, "operator", "backup.json"); err == nil {
		t.Fatal("stale generation accepted")
	}
}

func TestConflictingDefinition(t *testing.T) {
	cms := fixture(t)
	var a domain.App
	_ = json.Unmarshal([]byte(cms[1].Data["app.json"]), &a)
	a.Name = "legacy"
	b, _ := json.Marshal(a)
	cms[1].Name = "suparship-app-voiceai-legacy"
	cms[1].Data["app.json"] = string(b)
	s, err := Convert("voiceai", cms)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Plan.Blockers) == 0 {
		t.Fatal("expected conflicting definition and orphan environment blocker")
	}
}

func TestGitPreflight(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "test")
	git("config", "user.email", "test@localhost")
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, f := range []string{"east.yaml", "west.yaml"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("image:\n  repository: example/api\n  tag: v1\n  digest: "+digest+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("commit", "-m", "legacy")
	base := git("rev-parse", "HEAD")
	p := Plan{Project: "voiceai", Services: []ServiceMapping{{ID: "svc", Enabled: true}}}
	in := GitInput{Base: base, Stage: "prod", Environment: "prod", Destination: projectrelease.Destination{Repo: root, Branch: "main", ReleaseBranch: "releases", Manifest: "manifest.json", Pointer: "pointer.json", Bindings: map[string][]projectrelease.Binding{"svc": {
		{Path: "east.yaml", Repository: []string{"image", "repository"}, Digest: []string{"image", "digest"}, Tag: []string{"image", "tag"}},
		{Path: "west.yaml", Repository: []string{"image", "repository"}, Digest: []string{"image", "digest"}, Tag: []string{"image", "tag"}},
	}}}, Services: map[string]GitService{"svc": {Chart: "source/web@1", Config: "revision"}}}
	out, err := Preflight(ctx, p, root, in)
	if err != nil || out.Verified || len(out.Blockers) != 0 || out.Baseline.Services["svc"].Digest != digest {
		t.Fatal(out, err)
	}
	if git("rev-parse", "HEAD") != base || git("status", "--porcelain") != "" {
		t.Fatal("preflight changed repository")
	}
	p.Services[0].Stateful = true
	out, err = Preflight(ctx, p, root, in)
	if err != nil || len(out.Blockers) == 0 {
		t.Fatal("unprotected dependency", err)
	}
	in.Services["svc"] = GitService{Chart: "source/web@1", Config: "revision", Retain: true}
	out, err = Preflight(ctx, p, root, in)
	if err != nil || len(out.Blockers) != 0 || !reflect.DeepEqual(out.Ownership.Destination.Retained, []string{"svc"}) {
		t.Fatal(out, err)
	}
	p.Services[0].Stateful = false
	in.Destination.Bindings["svc"][0].Digest = nil
	in.Services["svc"] = GitService{Chart: "source/web@1", Config: "revision", ResolvedDigest: digest}
	out, err = Preflight(ctx, p, root, in)
	if err != nil || len(out.Blockers) != 1 {
		t.Fatal("tag-only chart should block immutable publication", out, err)
	}
}

func TestHelmTagDigestProof(t *testing.T) {
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("Helm is required for actual chart rendering")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "chart")
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("Chart.yaml", "apiVersion: v2\nname: example\nversion: 1.0.0\n")
	write("templates/pod.yaml", `apiVersion: v1
kind: Pod
metadata:
  name: example
spec:
  containers:
    - name: api
      image: "{{ .Values.image.repository }}:{{ .Values.image.tag }}"
    - name: sidecar
      image: example/sidecar:v1
`)
	cmd := exec.Command("helm", "package", dir, "--destination", root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	archive := filepath.Join(root, "example-1.0.0.tgz")
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(raw)
	proof := HelmProof{ChartArchive: archive, ArchiveDigest: "sha256:" + hex.EncodeToString(hash[:]), Release: "release", Namespace: "existing"}
	digest := "sha256:" + strings.Repeat("a", 64)
	a := projectrelease.Artifact{Image: "example/api", Tag: "v1", Digest: digest, Chart: "source/web@1", Config: "config"}
	b := projectrelease.Binding{Repository: []string{"image", "repository"}, Tag: []string{"image", "tag"}, TagDigest: true}
	for _, pinned := range []bool{false, true} {
		tag := "v1"
		if pinned {
			tag += "@" + digest
		}
		values := []byte("image:\n  repository: example/api\n  tag: " + tag + "\n")
		got, err := proveTagDigest(context.Background(), values, b, a, proof)
		if err != nil || got != pinned {
			t.Fatal(got, err)
		}
		artifact, err := readArtifact(values, b, GitService{Chart: a.Chart, Config: a.Config, ResolvedDigest: digest})
		if err != nil || artifact != a {
			t.Fatal(artifact, err)
		}
	}
	// A tag interpolated into another workload field is not safe to pin.
	write("templates/pod.yaml", `apiVersion: v1
kind: Pod
metadata:
  name: example
  labels:
    image: "{{ .Values.image.tag }}"
spec:
  containers:
    - name: api
      image: "{{ .Values.image.repository }}:{{ .Values.image.tag }}"
`)
	cmd = exec.Command("helm", "package", dir, "--destination", root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	raw, err = os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	hash = sha256.Sum256(raw)
	proof.ArchiveDigest = "sha256:" + hex.EncodeToString(hash[:])
	if _, err := proveTagDigest(context.Background(), []byte("image:\n  repository: example/api\n  tag: v1\n"), b, a, proof); err == nil {
		t.Fatal("accepted unrelated manifest change")
	}
}

func TestLegacyReviewPreviewAndMultiTagHold(t *testing.T) {
	ctx := context.Background()
	cms := fixture(t)
	var app domain.App
	if err := json.Unmarshal([]byte(cms[1].Data["app.json"]), &app); err != nil {
		t.Fatal(err)
	}
	o := app.Spec.EnvironmentDefaults["prod"]
	o.PinnedImageTag = ""
	o.PinnedFrom = "rollback"
	app.Spec.EnvironmentDefaults["prod"] = o
	raw, _ := json.Marshal(app)
	cms[1].Data["app.json"] = string(raw)
	cms = append(cms,
		corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "suparship-review-42", Namespace: project.Namespace, Labels: map[string]string{"suparship.io/type": "change-review"}}, Data: map[string]string{"request.json": `{"id":"42","scope":{"project":"voiceai"},"state":"merged","deployment":"pending"}`}},
		corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "suparship-preview-pr-42", Namespace: project.Namespace, Labels: map[string]string{"suparship.io/type": "preview", "suparship.io/project": "voiceai"}}, Data: map[string]string{"preview.yaml": `apiVersion: suparship.io/v1alpha1
kind: Preview
metadata:
  name: pr-42
spec:
  project: voiceai
  service: legacy
`}},
	)
	client := fake.NewSimpleClientset()
	for i := range cms {
		if _, err := client.CoreV1().ConfigMaps(project.Namespace).Create(ctx, &cms[i], metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Inventory(ctx, client, "voiceai")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Plan.Blockers) != 2 || len(s.Plan.Sources) != 6 {
		t.Fatal(s.Plan)
	}
	for _, d := range s.Plan.Destinations {
		if d.Namespace == "existing" && !d.PinnedImage {
			t.Fatal("multi-image rollback hold omitted")
		}
	}
}

func TestReviewedContentAfterRevert(t *testing.T) {
	cms := fixture(t)
	for i := range cms {
		cms[i].UID = "existing"
	}
	s, err := inventoryFromConfigMaps("voiceai", cms)
	if err != nil {
		t.Fatal(err)
	}
	for i := range cms {
		cms[i].ResourceVersion = "2"
	}
	if !matchesReviewedContent("voiceai", cms, s.Plan) || cms[0].ResourceVersion != "2" {
		t.Fatalf("unchanged inventory should match without modifying input: %v", s.Plan.Blockers)
	}
	for i := range cms {
		cms[i].UID = "new"
		if matchesReviewedContent("voiceai", cms, s.Plan) {
			t.Fatal("recreated source accepted")
		}
		cms[i].UID = "existing"
		cms[i].BinaryData = map[string][]byte{"unreviewed": []byte("change")}
		if matchesReviewedContent("voiceai", cms, s.Plan) {
			t.Fatal("binary change accepted")
		}
		cms[i].BinaryData = nil
	}
}
