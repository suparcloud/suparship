package changerequest

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	ktesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/clientcmd"
)

func TestPATReviewWorkflowAndStablePolling(t *testing.T) {
	for _, origin := range []string{"ui", "github"} {
		t.Run(origin, func(t *testing.T) {
			ctx := context.Background()
			s, f := fixture(t)
			f.pat = true
			s.Config.UseExistingConnections = true
			s.Config.GitHubToken = "existing-pat"
			s.Config.StatusPublisher = 99
			s.GitHub.Config = s.Config
			r := createRequest(t, s, f)
			if e := s.Refresh(ctx, r); e != nil {
				t.Fatal(e)
			}
			if r.Ready || f.checks["suparship/approval"] != "failure" {
				t.Fatal("unapproved review passed")
			}
			if !strings.Contains(f.comment, "Desired → proposed") || !strings.Contains(f.comment, r.Head) {
				t.Fatal("GitHub PR did not get the Argo diff")
			}
			if e := s.Review(ctx, r, "alice", r.Head, "approved"); e == nil {
				t.Fatal("self approval accepted")
			}
			if origin == "ui" {
				if e := s.Review(ctx, r, "bob", r.Head, "approved"); e != nil {
					t.Fatal(e)
				}
			} else {
				f.reviews = []map[string]any{{"user": map[string]any{"id": 2}, "state": "APPROVED", "commit_id": r.Head}}
			}
			if e := s.Refresh(ctx, r); e != nil {
				t.Fatal(e)
			}
			if !r.Ready || f.checks["suparship/approval"] != "success" {
				t.Fatal("peer approval did not publish success")
			}
			posts, comments := f.statusPosts, f.commentWrites
			for range 3 {
				if e := s.Refresh(ctx, r); e != nil {
					t.Fatal(e)
				}
			}
			if f.statusPosts != posts || f.commentWrites != comments {
				t.Fatal("unchanged polling exhausted append-only statuses or repeated comments")
			}
			if e := s.Merge(ctx, r, r.Head); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestPATRefreshFailureInvalidatesStatuses(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	f.pat = true
	s.Config.UseExistingConnections = true
	s.Config.GitHubToken = "pat"
	s.Config.StatusPublisher = 99
	s.GitHub.Config = s.Config
	r := createRequest(t, s, f)
	if e := s.Refresh(ctx, r); e != nil {
		t.Fatal(e)
	}
	if e := s.Review(ctx, r, "bob", r.Head, "approved"); e != nil {
		t.Fatal(e)
	}
	if e := s.Refresh(ctx, r); e != nil {
		t.Fatal(e)
	}
	expired, cancel := context.WithCancel(ctx)
	defer cancel()
	s.Argo.Run = func(context.Context, []string) ([]byte, int, error) { cancel(); return nil, 1, nil }
	if e := s.Refresh(expired, r); e == nil {
		t.Fatal("failed diff accepted")
	}
	if r.Ready || f.checks["suparship/approval"] != "failure" || f.checks["suparship/deployment-diff"] != "failure" {
		t.Fatal("old successful statuses remained")
	}
	if !strings.Contains(f.comment, "not currently validated") {
		t.Fatal("stale diff still appeared validated")
	}
}

func TestInheritedConnectionsDoNotPersistCredentialsAndFollowRotation(t *testing.T) {
	ctx := context.Background()
	m, _ := managerFixture(t)
	token := "existing-pat"
	m.Connections = func(context.Context) (Config, error) {
		return Config{UseExistingConnections: true, Repository: "org/gitops", EligibilityRepository: "org/gitops", Branch: "main", GitHubToken: token, StatusPublisher: 99, Kubernetes: &rest.Config{Host: "https://cluster"}}, nil
	}
	if e := m.VerifyExisting(ctx, "", "https://ship.example.com"); e != nil {
		t.Fatal(e)
	}
	secret, e := m.Store.Client.CoreV1().Secrets(namespace).Get(ctx, settingsSecret, metav1.GetOptions{})
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(secret.Data)
	if len(secret.Data) != 1 || strings.Contains(string(secret.Data["config.json"]), token) {
		t.Fatalf("copied credential into review settings (%d keys, %d bytes)", len(secret.Data), len(raw))
	}
	old, e := m.Service(ctx)
	if e != nil {
		t.Fatal(e)
	}
	token = "rotated-pat"
	current, e := m.Service(ctx)
	if e != nil || current.Config.GitHubToken != token {
		t.Fatal("credential rotation not inherited")
	}
	if old.CheckCurrent(ctx) == nil {
		t.Fatal("old credential snapshot accepted")
	}
	out, e := m.Organization(ctx)
	if e != nil || !out.Inherited || !out.Configured || out.EligibilityRepository != "org/gitops" {
		t.Fatal("connection summary incorrect")
	}
	encoded, _ := json.Marshal(out)
	if strings.Contains(string(encoded), token) {
		t.Fatal("token returned to browser")
	}
	m.Connections = func(context.Context) (Config, error) { return Config{}, fmt.Errorf("connection unavailable") }
	if e := m.Guard(ctx, t.TempDir(), false); e != nil {
		t.Fatal("disabled reviews blocked direct save", e)
	}
}

func TestKubernetesPermissionReportOnlyListsDeniedPermissions(t *testing.T) {
	m, _ := managerFixture(t)
	m.Store.Client.(*fake.Clientset).PrependReactor("create", "selfsubjectaccessreviews", func(action ktesting.Action) (bool, runtime.Object, error) {
		review := action.(ktesting.CreateAction).GetObject().(*authorizationv1.SelfSubjectAccessReview)
		attrs := review.Spec.ResourceAttributes
		if attrs.Namespace != "argocd" {
			t.Fatal("checked a different Argo connection")
		}
		review.Status.Allowed = attrs.Subresource != "portforward"
		return true, review, nil
	})
	e := m.checkKubernetesPermissions(context.Background())
	if e == nil || !strings.Contains(e.Error(), "create pods/portforward") || strings.Contains(e.Error(), "get secrets") {
		t.Fatalf("incorrect missing permissions: %v", e)
	}
}
func TestCoreKubeconfigReusesIdentityAndDoesNotChangeOriginal(t *testing.T) {
	cfg := &rest.Config{Host: "https://existing-cluster", BearerTokenFile: "/var/run/secrets/token", TLSClientConfig: rest.TLSClientConfig{CAData: []byte("existing-ca")}, Impersonate: rest.ImpersonationConfig{UserName: "existing-user"}}
	name, e := coreKubeconfig(cfg, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	parsed, e := clientcmd.LoadFromFile(name)
	if e != nil {
		t.Fatal(e)
	}
	if parsed.Contexts["existing"].Namespace != "argocd" || parsed.Clusters["existing"].Server != cfg.Host || parsed.AuthInfos["existing"].TokenFile != cfg.BearerTokenFile || parsed.AuthInfos["existing"].Impersonate != "existing-user" {
		t.Fatal("did not preserve connection")
	}
	info, e := os.Stat(name)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("temporary credentials are not private")
	}
	if cfg.Host != "https://existing-cluster" {
		t.Fatal("mutated shared connection")
	}
}
func TestPATVerificationNeverRequiresAppCredentials(t *testing.T) {
	calls := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/user":
			fmt.Fprint(w, `{"id":99}`)
		case strings.Contains(r.URL.Path, "/git/ref/"):
			fmt.Fprint(w, `{"object":{"sha":"base"}}`)
		case strings.HasSuffix(r.URL.Path, "/pulls"):
			fmt.Fprint(w, `[]`)
		case strings.Contains(r.URL.Path, "/protection"):
			fmt.Fprint(w, `{}`)
		case strings.Contains(r.URL.Path, "/statuses/"):
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(500)
		}
		if r.Header.Get("Authorization") != "Bearer existing-pat" {
			t.Error("did not reuse PAT")
		}
	}))
	defer server.Close()
	g := &GitHub{Config: Config{UseExistingConnections: true, GitHubToken: "existing-pat", Repository: "org/gitops", Branch: "main"}, API: server.URL}
	id, e := g.VerifyReviewAccess(context.Background())
	if e != nil || id != 99 {
		t.Fatalf("PAT rejected: %v", e)
	}
	if len(calls) != 4 {
		t.Fatalf("unexpected verification calls: %v", calls)
	}
}

func TestDisableInheritedReviewWithoutAvailableConnection(t *testing.T) {
	ctx := context.Background()
	m, _ := managerFixture(t)
	m.Connections = func(context.Context) (Config, error) {
		return Config{UseExistingConnections: true, Repository: "org/gitops", EligibilityRepository: "org/gitops", Branch: "main", GitHubToken: "pat", StatusPublisher: 99}, nil
	}
	if e := m.VerifyExisting(ctx, "", ""); e != nil {
		t.Fatal(e)
	}
	state, _ := m.Scope(ctx, "demo", "api", "prod")
	state.Enabled = true
	state.Scope = testConfig().Scopes[0]
	if e := m.SaveScope(ctx, state); e != nil {
		t.Fatal(e)
	}
	state, _ = m.Scope(ctx, "demo", "api", "prod")
	state.Enabled = false
	m.Connections = func(context.Context) (Config, error) { return Config{}, fmt.Errorf("existing connection unavailable") }
	if e := m.SaveScope(ctx, state); e != nil {
		t.Fatal("cannot disable unavailable integration", e)
	}
	if e := m.Guard(ctx, t.TempDir(), true); e != nil {
		t.Fatal("disabled integration blocked direct save", e)
	}
}
func TestPATOwnerChangeFailsClosedBeforePublishing(t *testing.T) {
	mutations := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			mutations++
		}
		fmt.Fprint(w, `{"id":98}`)
	}))
	defer server.Close()
	g := &GitHub{Config: Config{UseExistingConnections: true, GitHubToken: "rotated-pat", StatusPublisher: 99}, API: server.URL}
	if e := g.Do(context.Background(), "POST", "/statuses/head", map[string]string{}, nil); e == nil {
		t.Fatal("changed owner accepted")
	}
	if mutations != 0 {
		t.Fatal("published with unexpected identity")
	}
}
func TestPATMissingPermissionMessageIsSpecific(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer server.Close()
	g := &GitHub{Config: Config{UseExistingConnections: true, GitHubToken: "pat"}, API: server.URL}
	for _, tc := range []struct{ method, path, permission string }{{"POST", "/repos/org/gitops/statuses/head", "Commit statuses write"}, {"POST", "/repos/org/gitops/pulls", "Pull requests write"}, {"GET", "/repos/org/gitops/git/ref/heads/main", "Contents read"}} {
		e := g.Do(context.Background(), tc.method, tc.path, nil, nil)
		if e == nil || !strings.Contains(e.Error(), tc.permission) || strings.Contains(e.Error(), "private key") {
			t.Fatalf("wrong permission guidance: %v", e)
		}
	}
}

func TestArgoCoreCommandUsesExistingClusterAndCleansTemporaryCredentials(t *testing.T) {
	dir := t.TempDir()
	capture := filepath.Join(dir, "capture")
	script := "#!/bin/sh\nset -e\n[ -z \"$ARGOCD_AUTH_TOKEN\" ] || exit 9\nprintf '%s\\n' \"$@\" > \"$REVIEW_CAPTURE.args\"\nprintf '%s' \"$KUBECONFIG\" > \"$REVIEW_CAPTURE.path\"\n/bin/cat \"$KUBECONFIG\"\n"
	if e := os.WriteFile(filepath.Join(dir, "argocd"), []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir)
	t.Setenv("REVIEW_CAPTURE", capture)
	t.Setenv("ARGOCD_AUTH_TOKEN", "must-not-use-this")
	t.Setenv("KUBECONFIG", "must-not-use-this")
	a := &Argo{Config: Config{UseExistingConnections: true, Kubernetes: &rest.Config{Host: "https://existing-cluster", BearerToken: "test-token"}}}
	out, code, e := a.run(context.Background(), "app", "get", "api-prod", "-o", "json")
	if e != nil || code != 0 {
		t.Fatalf("command failed: %d %v", code, e)
	}
	if !strings.Contains(string(out), "https://existing-cluster") || !strings.Contains(string(out), "namespace: argocd") {
		t.Fatal("command used a different cluster or namespace")
	}
	args, e := os.ReadFile(capture + ".args")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(args), "--core") || strings.Contains(string(args), "--server") || strings.Contains(string(args), "test-token") {
		t.Fatalf("unexpected Argo command arguments: %q", string(args))
	}
	temporary, e := os.ReadFile(capture + ".path")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(string(temporary)); !os.IsNotExist(e) {
		t.Fatal("temporary kubeconfig retained")
	}
	if os.Getenv("KUBECONFIG") != "must-not-use-this" {
		t.Fatal("mutated process Kubernetes connection")
	}
}

func TestArgoAPIWithExistingPATDoesNotUseKubernetes(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$ARGOCD_AUTH_TOKEN\" = supplied-argo-token ] || exit 9\n[ \"$KUBECONFIG\" = /dev/null ] || exit 8\nprintf '%s\\n' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "argocd"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("ARGOCD_AUTH_TOKEN", "unrelated-token")
	a := &Argo{Config: Config{UseExistingConnections: true, GitHubToken: "existing-pat", ArgoServer: "argocd.example.com", ArgoToken: "supplied-argo-token"}}
	out, code, err := a.run(context.Background(), "app", "get", "telephony")
	if err != nil || code != 0 {
		t.Fatalf("API connection failed: %d %v", code, err)
	}
	if strings.Contains(string(out), "--core") || !strings.Contains(string(out), "argocd.example.com") || strings.Contains(string(out), "supplied-argo-token") {
		t.Fatal("incorrect connection or token leaked into arguments")
	}
}

func TestHeadSourcesRequireVerifiedDefaultBranch(t *testing.T) {
	for _, branch := range []string{"main", "other", ""} {
		t.Run("default_"+branch, func(t *testing.T) {
			a := &Argo{Config: Config{Repository: "org/gitops", Branch: "main"}, DefaultBranch: func(context.Context) (string, error) { return branch, nil }, Run: func(context.Context, []string) ([]byte, int, error) {
				return []byte(`{"spec":{"project":"demo","sources":[{"repoURL":"https://github.com/org/gitops.git","targetRevision":"HEAD","ref":"values"},{"repoURL":"https://github.com/org/gitops.git","targetRevision":"HEAD","path":"charts/web","helm":{"valueFiles":["$values/envs/prod/values.yaml"]}}]}}`), 0, nil
			}}
			positions, err := a.revisionPositions(context.Background(), Scope{Project: "demo", SourcePosition: 1, ValuesPath: "envs/prod/values.yaml"})
			if branch == "main" {
				if err != nil || fmt.Sprint(positions) != "[1 2]" {
					t.Fatalf("shared sources not pinned: %v %v", positions, err)
				}
			} else if err == nil {
				t.Fatal("unverified or different default branch accepted")
			}
		})
	}
}

func TestMissingMergeGateKeepsDiffVisibleButBlocksMerge(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	f.pat = true
	s.Config.UseExistingConnections = true
	s.Config.GitHubToken = "existing-pat"
	s.Config.StatusPublisher = 99
	s.GitHub.Config = s.Config
	r := createRequest(t, s, f)
	f.missingProtection = true
	if err := s.Refresh(ctx, r); err != nil {
		t.Fatal(err)
	}
	if r.Ready || r.Error == "" || f.checks["suparship/validation"] != "failure" || f.checks["suparship/deployment-diff"] != "success" || !strings.Contains(f.comment, "Desired → proposed") {
		t.Fatalf("diff or gate incorrect: ready=%v error=%s checks=%v", r.Ready, r.Error, f.checks)
	}
	if err := s.Merge(ctx, r, r.Head); err == nil {
		t.Fatal("merged without repository gate")
	}
}

func TestReviewArgoSecretReference(t *testing.T) {
	ctx := context.Background()
	m, _ := managerFixture(t)
	m.Connections = func(context.Context) (Config, error) {
		return Config{Repository: "org/gitops", Branch: "main", GitHubToken: "pat", StatusPublisher: 99}, nil
	}
	secrets := m.Store.Client.CoreV1().Secrets(namespace)
	ref := ArgoAPIReference{Server: "argo.example.org", ExistingSecret: "review-api", TokenKey: "access"}
	secret, err := secrets.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: ref.ExistingSecret, Annotations: map[string]string{"suparship.io/argocd-server": ref.Server}}, Data: map[string][]byte{"access": []byte("sensitive-token")}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []ArgoAPIReference{{"wrong.example.org", ref.ExistingSecret, "access"}, {ref.Server, ref.ExistingSecret, "absent"}, {ref.Server, "../invalid", "access"}} {
		if m.VerifyWithArgo(ctx, "", "", &bad) == nil {
			t.Fatal("invalid reference accepted")
		}
	}
	if err = m.VerifyWithArgo(ctx, "", "", &ref); err != nil {
		t.Fatal(err)
	}
	org, err := m.Organization(ctx)
	if err != nil || org.ArgoAPI == nil || *org.ArgoAPI != ref {
		t.Fatal("missing reference", err)
	}
	stored, err := secrets.Get(ctx, settingsSecret, metav1.GetOptions{})
	if err != nil || len(stored.Data) != 1 || strings.Contains(string(stored.Data["config.json"]), "sensitive-token") {
		t.Fatal("unexpected credentials in settings", err)
	}
	export, err := m.ExportArgoAPI(ctx)
	if err != nil || export == nil || *export != ref {
		t.Fatal("export lost reference", err)
	}
	first, err := m.Service(ctx)
	if err != nil || first.Config.ArgoToken != "sensitive-token" {
		t.Fatal("missing credential", err)
	}
	secret.Data["access"] = []byte("rotated")
	if _, err = secrets.Update(ctx, secret, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	next, err := m.Service(ctx)
	if err != nil || next.Config.ArgoToken != "rotated" {
		t.Fatal("rotation ignored", err)
	}
	if err = secrets.Delete(ctx, ref.ExistingSecret, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Service(ctx); err == nil {
		t.Fatal("cached token reused after deletion")
	}
	if _, err = m.service(ctx, false); err != nil {
		t.Fatal("direct publication blocked by missing diff credential", err)
	}
	if err = m.VerifyWithArgo(ctx, org.Version, "", &ArgoAPIReference{}); err != nil {
		t.Fatal(err)
	}
	if got, err := m.ExportArgoAPI(ctx); got != nil || err != nil {
		t.Fatal("override not cleared", err)
	}
}
