package releaseops

// This integration test is deliberately opt-in. The companion script creates
// and deletes a disposable kind cluster; never run it against existing clusters.

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/project"
	pr "github.com/suparcloud/suparship/internal/projectrelease"
	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/servicemigration"
	"gopkg.in/yaml.v3"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	sigyaml "sigs.k8s.io/yaml"
)

func TestLiveKargoRelease(t *testing.T) {
	contextName := os.Getenv("SUPARSHIP_LIVE_PROOF_CONTEXT")
	configFile := os.Getenv("SUPARSHIP_LIVE_PROOF_KUBECONFIG")
	if contextName == "" || configFile == "" {
		t.Skip("isolated live proof is opt-in")
	}
	if !strings.HasPrefix(contextName, "kind-suparship-real-proof") {
		t.Fatal("requires dedicated proof context")
	}
	full := os.Getenv("SUPARSHIP_LIVE_PROOF_FULL") == "true"
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(&clientcmd.ClientConfigLoadingRules{ExplicitPath: configFile}, &clientcmd.ConfigOverrides{CurrentContext: contextName})
	conf, err := loader.ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewForConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	dyn, err := dynamic.NewForConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = client.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: project.Namespace}}, meta.CreateOptions{})
	must(err)
	legacy := project.Project{APIVersion: project.CurrentAPIVersion, Kind: project.ProjectKind, Metadata: project.ProjectMeta{Name: "demo"}, Spec: project.ProjectSpec{
		Environments: []project.Environment{{Name: "validation", Order: 1}, {Name: "prod", Order: 2}},
		Services:     []project.Service{{Name: "api", Template: project.TemplateRef{Name: "web", Version: "1"}}, {Name: "worker", Template: project.TemplateRef{Name: "worker", Version: "1"}}},
	}}
	mapped := os.Getenv("SUPARSHIP_LIVE_PROOF_MAPPED") == "true"
	if mapped {
		legacy.Metadata.Name = "default"
		legacy.Spec.Services = nil
		projects := project.NewK8sStore(client)
		must(projects.Save(ctx, &legacy))
		org := rbac.NewK8sOrgProvider(client, nil)
		settings := rbac.NewDefaultOrg("proof", "Proof", "operator")
		must(org.SaveOrg(ctx, settings))
		apps := kube.NewK8sAppStore(client)
		app := &domain.App{Name: "demo", ProjectName: "default"}
		for _, name := range []string{"api", "worker"} {
			app.Spec.Components = append(app.Spec.Components, domain.ComponentSpec{Name: name, Enabled: true, Template: &domain.AppTemplateRef{Name: "web", Version: "1"}, Images: []domain.ComponentImage{{TagKey: "tag"}}})
		}
		must(apps.SaveApp(ctx, "default", app))
		input := servicemigration.ProjectMappingInput{Teams: map[string]string{"default": settings.Teams[0].Name}}
		plan, err := servicemigration.PlanProjectMappings(ctx, projects, apps, org, input)
		must(err)
		_, err = servicemigration.ApplyProjectMappings(ctx, client, input, plan.Generation)
		must(err)
	} else {
		raw, err := legacy.Marshal()
		must(err)
		_, err = client.CoreV1().ConfigMaps(project.Namespace).Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: project.ConfigMapPrefix + "demo"}, Data: map[string]string{project.ConfigMapKey: string(raw)}}, meta.CreateOptions{})
		must(err)
	}
	inventory, err := servicemigration.Inventory(ctx, client, "demo")
	must(err)
	_, err = servicemigration.ImportShadow(ctx, client, inventory, "proof-operator", "disposable-proof")
	must(err)

	root, approvals := t.TempDir(), t.TempDir()
	work := filepath.Join(root, "work")
	must(os.Mkdir(work, 0700))
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	write := func(rel string, data []byte) {
		t.Helper()
		p := filepath.Join(work, rel)
		must(os.MkdirAll(filepath.Dir(p), 0700))
		must(os.WriteFile(p, data, 0600))
	}
	writeJSON := func(rel string, value any) { t.Helper(); data, err := json.Marshal(value); must(err); write(rel, data) }
	git(work, "init", "-b", "main")
	git(work, "config", "user.name", "Phase Zero")
	git(work, "config", "user.email", "proof@example.com")
	bare := filepath.Join(root, "repo.git")
	git(root, "init", "--bare", bare)
	git(root, "--git-dir", bare, "config", "http.receivepack", "true")
	git(root, "--git-dir", bare, "config", "receive.denyNonFastForwards", "true")
	git(root, "--git-dir", bare, "config", "receive.denyDeletes", "true")
	backend := filepath.Join(git(root, "--exec-path"), "git-http-backend")
	gitServer := httptest.NewServer(&cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer gitServer.Close()
	hostURL := strings.Replace(gitServer.URL, "127.0.0.1", "host.docker.internal", 1)
	repoURL := hostURL + "/repo.git"
	// The host test process accesses the same HTTP endpoint over loopback,
	// while the isolated Docker node reaches it through its host gateway.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+gitServer.URL+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", hostURL)
	token := strings.Repeat("x", 40)
	cert, err := tls.LoadX509KeyPair(os.Getenv("SUPARSHIP_LIVE_PROOF_CERT"), os.Getenv("SUPARSHIP_LIVE_PROOF_KEY"))
	must(err)
	// Drop the first accepted validation response to exercise a controller
	// retry after the Git ref was already updated. The lease must fence a
	// competing operation throughout the active Promotion.
	var interrupted, recovered, fenced atomic.Bool
	handler := Handler(dyn, approvals, token)
	probe := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		if rec.Code == http.StatusOK && r.URL.Query().Get("stage") == "release-validation" {
			var result pr.Result
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Error(err)
			}
			if interrupted.CompareAndSwap(false, true) {
				competitor := kube.ProjectReleaseBinding{Project: "demo", Stage: "release-validation", Promotion: "competing-promotion"}
				fenced.Store(errors.Is(reserve(r.Context(), dyn, competitor), errReserved))
				http.Error(w, "simulated lost acknowledgement", http.StatusServiceUnavailable)
				return
			}
			recovered.Store(result.Recovered)
		}
		for key, values := range rec.Header() {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})
	runner := httptest.NewUnstartedServer(probe)
	runner.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	runner.StartTLS()
	defer runner.Close()
	runnerURL := strings.Replace(runner.URL, "127.0.0.1", "host.docker.internal", 1) + "/publish"

	services := map[string]pr.Artifact{}
	bindings := map[string][]pr.Binding{}
	serviceNames := map[string]string{}
	for _, svc := range inventory.Plan.Services {
		name := svc.App
		if mapped {
			name = svc.Component
		}
		serviceNames[svc.ID] = name
		artifact := pr.Artifact{Image: "example/" + name, Digest: "sha256:" + strings.Repeat("a", 64), Chart: "1", Config: "1", Tag: "v1"}
		services[svc.ID] = artifact
		for _, env := range []string{"validation", "prod"} {
			dir := "charts/" + name
			if mapped {
				dir = "envs/" + env + "/default/demo/components/" + name
			}
			file := dir + "/values.yaml"
			bindings[svc.ID] = []pr.Binding{{Path: file, Repository: []string{"repository"}, Digest: []string{"digest"}, Tag: []string{"tag"}}}
			write(file, []byte("repository: "+artifact.Image+"\ndigest: "+artifact.Digest+"\ntag: v1\n"))
			write(dir+"/Chart.yaml", []byte("apiVersion: v2\nname: "+name+"\nversion: 1.0.0\n"))
			write(dir+"/templates/configmap.yaml", []byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}\ndata:\n  image: {{ .Values.repository | quote }}\n  digest: {{ .Values.digest | quote }}\n"))
			if !mapped {
				break
			}
		}
	}
	base := pr.Snapshot{Project: "demo", Services: services}
	writeJSON("current.json", base)
	git(work, "add", ".")
	git(work, "commit", "-m", "Baseline")
	git(work, "branch", "validation")
	approvalMap := map[string]Approval{}
	for _, env := range []string{"prod", "validation"} {
		branch := "main"
		source := "release-validation"
		if env == "validation" {
			branch = "validation"
			source = ""
		}
		git(work, "checkout", branch)
		d := pr.Destination{Repo: repoURL, Branch: branch, ReleaseBranch: "releases", Manifest: "release.json", Pointer: "current.json", Bindings: bindings}
		if mapped {
			d.Bindings = map[string][]pr.Binding{}
			for id, b := range bindings {
				binding := b[0]
				binding.Path = "envs/" + env + "/default/demo/components/" + serviceNames[id] + "/values.yaml"
				d.Bindings[id] = []pr.Binding{binding}
			}
		}
		a := Approval{Request: pr.Request{Project: "demo", Operation: "proof-" + env}, Destination: d, Stage: "release-" + env, Warehouse: "project-release", SourceStage: source, ValidationOnly: source == "", Expires: time.Now().Add(time.Hour), Environment: env, Generation: inventory.Plan.Fingerprint}
		writeJSON(a.ownership().Path(), a.ownership())
		git(work, "add", ".")
		git(work, "commit", "-m", "Adopt "+env)
		a.Request.Base = git(work, "rev-parse", "HEAD")
		approvalMap[env] = a
	}
	git(work, "checkout", "-b", "releases")
	for id, a := range services {
		if full || serviceNames[id] == "api" {
			a.Digest = "sha256:" + strings.Repeat("b", 64)
			services[id] = a
		}
	}
	target := pr.Snapshot{Project: "demo", Services: services}
	writeJSON("release.json", target)
	git(work, "add", ".")
	git(work, "commit", "-m", "Candidate")
	revision := git(work, "rev-parse", "HEAD")
	git(work, "remote", "add", "origin", repoURL)
	git(work, "push", "origin", "main", "validation", "releases")
	for env, a := range approvalMap {
		a.Request.Revision = revision
		a.Request.ID = target.ID()
		if !full {
			for id, name := range serviceNames {
				if name == "api" {
					a.Request.Selected = []string{id}
				}
			}
			if len(a.Request.Selected) != 1 {
				t.Fatal("missing API selection")
			}
		}
		approvalMap[env] = a
		b, err := json.Marshal(a)
		must(err)
		must(os.WriteFile(filepath.Join(approvals, env+".json"), b, 0600))
	}
	kargoGVR := func(name string) schema.GroupVersionResource {
		return schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: name}
	}
	_, err = dyn.Resource(kargoGVR("projects")).Create(ctx, &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kargo.akuity.io/v1alpha1", "kind": "Project", "metadata": map[string]any{"name": "kargo-demo"}}}, meta.CreateOptions{})
	must(err)
	waitFor := func(label string, check func() bool) {
		t.Helper()
		for !check() {
			select {
			case <-ctx.Done():
				t.Fatal("timeout:", label)
			case <-time.After(2 * time.Second):
			}
		}
	}
	waitFor("Kargo namespace", func() bool {
		_, err := client.CoreV1().Namespaces().Get(ctx, "kargo-demo", meta.GetOptions{})
		return err == nil
	})
	_, err = client.CoreV1().Secrets("kargo-demo").Create(ctx, &core.Secret{ObjectMeta: meta.ObjectMeta{Name: "runner-token", Labels: map[string]string{"kargo.akuity.io/cred-type": "generic"}}, StringData: map[string]string{"token": token}}, meta.CreateOptions{})
	must(err)
	createKargo := func(resource string, value any) {
		t.Helper()
		raw, err := yaml.Marshal(value)
		must(err)
		jsonData, err := sigyaml.YAMLToJSON(raw)
		must(err)
		var obj map[string]any
		must(json.Unmarshal(jsonData, &obj))
		_, err = dyn.Resource(kargoGVR(resource)).Namespace("kargo-demo").Create(ctx, &unstructured.Unstructured{Object: obj}, meta.CreateOptions{})
		must(err)
	}
	argoGVR := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	for _, env := range []string{"validation", "prod"} {
		a := approvalMap[env]
		_, err = client.CoreV1().Namespaces().Create(ctx, &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: "proof-" + env}}, meta.CreateOptions{})
		must(err)
		apps := []gitops.ObjectMeta{}
		for _, svc := range serviceNames {
			name := "proof-" + env + "-" + svc
			apps = append(apps, gitops.ObjectMeta{Name: name, Namespace: "argocd"})
			app := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "argoproj.io/v1alpha1", "kind": "Application", "metadata": map[string]any{"name": name, "namespace": "argocd", "annotations": map[string]any{"kargo.akuity.io/authorized-stage": "kargo-demo:" + a.Stage}},
				"spec": map[string]any{"project": "default", "destination": map[string]any{"server": "https://kubernetes.default.svc", "namespace": "proof-" + env}, "source": map[string]any{"repoURL": repoURL, "targetRevision": a.Destination.Branch, "path": "charts/" + svc}, "syncPolicy": map[string]any{"automated": map[string]any{}}}}}
			if mapped {
				app.SetLabels(map[string]string{"suparship.io/project": "default", "suparship.io/app": "demo", "suparship.io/env": env})
				must(unstructured.SetNestedField(app.Object, "envs/"+env+"/default/demo/components/"+svc, "spec", "source", "path"))
			}
			_, err = dyn.Resource(argoGVR).Namespace("argocd").Create(ctx, app, meta.CreateOptions{})
			must(err)
		}
		opts := gitops.ProjectReleasePipeline{Project: "demo", Warehouse: a.Warehouse, Stage: a.Stage, RepoURL: repoURL, ReleaseBranch: "releases", ManifestPath: "release.json", RunnerURL: runnerURL, RunnerSecret: "runner-token", ArgoApplications: apps}
		if a.SourceStage != "" {
			opts.SourceStages = []string{a.SourceStage}
		}
		wh, stage, err := gitops.BuildProjectReleasePipeline(opts)
		must(err)
		if env == "validation" {
			createKargo("warehouses", wh)
		}
		createKargo("stages", stage)
	}
	waitFor("Warehouse discovery", func() bool {
		wh, err := dyn.Resource(kargoGVR("warehouses")).Namespace("kargo-demo").Get(ctx, "project-release", meta.GetOptions{})
		if err != nil {
			return false
		}
		latest, _, _ := unstructured.NestedString(wh.Object, "status", "lastFreightID")
		return latest != ""
	})
	for _, env := range []string{"validation", "prod"} {
		a := approvalMap[env]
		name, err := Submit(ctx, dyn, approvals, "demo", a.Request.Operation)
		must(err)
		holder := a.binding("")
		holder.Promotion = name
		must(checkHolder(ctx, dyn, holder))
		t.Log("submitted", env, name, "lease", leaseName(a.binding("")))
		restarted := false
		waitFor("Promotion "+name, func() bool {
			promo, err := dyn.Resource(kargoGVR("promotions")).Namespace("kargo-demo").Get(ctx, name, meta.GetOptions{})
			if err != nil {
				return false
			}
			phase, _, _ := unstructured.NestedString(promo.Object, "status", "phase")
			// Kargo 1.9.5 has a five-minute default requeue for a Running
			// HTTP step. Restart the disposable controller after the
			// accepted Git write and observed Running step to test recovery.
			steps, _, _ := unstructured.NestedSlice(promo.Object, "status", "stepExecutionMetadata")
			if env == "validation" && !restarted && interrupted.Load() && fenced.Load() && phase == "Running" && len(steps) > 0 {
				first, ok := steps[0].(map[string]any)
				if ok && first["status"] == "Running" {
					patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{"annotations": map[string]any{"kubectl.kubernetes.io/restartedAt": time.Now().UTC().Format(time.RFC3339Nano)}}}}})
					_, err = client.AppsV1().Deployments("kargo").Patch(ctx, "kargo-controller", types.MergePatchType, patch, meta.PatchOptions{})
					must(err)
					restarted = true
					t.Log("restarted isolated Kargo controller after lost acknowledgement")
				}
			}
			if phase == "Failed" || phase == "Errored" || phase == "Aborted" {
				message, _, _ := unstructured.NestedString(promo.Object, "status", "message")
				t.Fatalf("promotion %s: %s: %s", name, phase, message)
			}
			return phase == "Succeeded"
		})
		if env == "validation" {
			if !interrupted.Load() || !recovered.Load() || !fenced.Load() {
				t.Fatal("expected recovered publication and rejected competing reservation", interrupted.Load(), recovered.Load(), fenced.Load())
			}
			t.Log("Git publication acknowledgement lost and recovered; competing reservation rejected")
		}
		head := git(root, "--git-dir", bare, "rev-parse", a.Destination.Branch)
		if parent := git(root, "--git-dir", bare, "rev-parse", head+"^"); parent != a.Request.Base {
			t.Fatal("unexpected commit parent", parent)
		}
		paths := git(root, "--git-dir", bare, "diff", "--name-only", a.Request.Base, head)
		expectedPaths := "charts/api/values.yaml\ncurrent.json"
		if full {
			expectedPaths = "charts/api/values.yaml\ncharts/worker/values.yaml\ncurrent.json"
		}
		if mapped {
			expectedPaths = "current.json\nenvs/" + env + "/default/demo/components/api/values.yaml"
			if full {
				expectedPaths += "\nenvs/" + env + "/default/demo/components/worker/values.yaml"
			}
		}
		if paths != expectedPaths {
			t.Fatal("unexpected changes", paths)
		}
		promo, err := dyn.Resource(kargoGVR("promotions")).Namespace("kargo-demo").Get(ctx, name, meta.GetOptions{})
		must(err)
		checks, _, _ := unstructured.NestedSlice(promo.Object, "status", "healthChecks")
		if len(checks) != 1 {
			t.Fatal("expected one exact revision health check", checks)
		}
		apps, _, _ := unstructured.NestedSlice(checks[0].(map[string]any), "config", "apps")
		if len(apps) != 2 {
			t.Fatal("expected two app checks", apps)
		}
		for _, app := range apps {
			revisions, _, _ := unstructured.NestedStringSlice(app.(map[string]any), "desiredRevisions")
			if len(revisions) != 1 || revisions[0] != head {
				t.Fatal("incorrect health revision", revisions)
			}
		}
		t.Logf("%s base=%s deployment=%s release=%s changed=%s", env, a.Request.Base, head, revision, paths)
		for _, svc := range serviceNames {
			appName := "proof-" + env + "-" + svc
			waitFor("Argo revision "+appName, func() bool {
				app, err := dyn.Resource(argoGVR).Namespace("argocd").Get(ctx, appName, meta.GetOptions{})
				if err != nil {
					return false
				}
				rev, _, _ := unstructured.NestedString(app.Object, "status", "sync", "revision")
				health, _, _ := unstructured.NestedString(app.Object, "status", "health", "status")
				branch, _, _ := unstructured.NestedString(app.Object, "spec", "source", "targetRevision")
				if branch != a.Destination.Branch {
					t.Fatal("Argo source branch was unexpectedly changed", branch)
				}
				return rev == head && health == "Healthy"
			})
			cm, err := client.CoreV1().ConfigMaps("proof-"+env).Get(ctx, appName, meta.GetOptions{})
			must(err)
			expected := strings.Repeat("a", 64)
			if full || svc == "api" {
				expected = strings.Repeat("b", 64)
			}
			if cm.Data["digest"] != "sha256:"+expected {
				t.Fatal("incorrect rendered image digest", cm.Data)
			}
		}
		// Kargo deliberately distrusts health for 10s after sync. Prompt
		// reconciliation after the settling window in this disposable test.
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(12 * time.Second):
		}
		refresh, _ := json.Marshal(map[string]any{"metadata": map[string]any{"annotations": map[string]any{"kargo.akuity.io/refresh": time.Now().UTC().Format(time.RFC3339Nano)}}})
		_, err = dyn.Resource(kargoGVR("stages")).Namespace("kargo-demo").Patch(ctx, a.Stage, types.MergePatchType, refresh, meta.PatchOptions{})
		must(err)
		waitFor("release verified in "+a.Stage, func() bool {
			list, err := dyn.Resource(kargoGVR("freights")).Namespace("kargo-demo").List(ctx, meta.ListOptions{})
			if err != nil {
				return false
			}
			for _, f := range list.Items {
				_, found, _ := unstructured.NestedMap(f.Object, "status", "verifiedIn", a.Stage)
				if found {
					return true
				}
			}
			return false
		})
		t.Log("observed Argo revisions, ConfigMaps, verified Freight", env)
	}
}
