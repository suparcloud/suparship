package changerequest

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/kube"
	"github.com/suparcloud/suparship/internal/rbac"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

type testAuthz struct{ deny string }

func (a *testAuthz) Authorize(_ context.Context, id rbac.Identity, _ string, _ rbac.Role) (bool, error) {
	return id.Username != a.deny, nil
}
func versionedClient() *fake.Clientset {
	c := fake.NewSimpleClientset()
	version := 0
	c.PrependReactor("*", "configmaps", func(action ktesting.Action) (bool, runtime.Object, error) {
		var cm *corev1.ConfigMap
		switch action.GetVerb() {
		case "create":
			cm = action.(ktesting.CreateAction).GetObject().(*corev1.ConfigMap)
		case "update":
			cm = action.(ktesting.UpdateAction).GetObject().(*corev1.ConfigMap)
			old, e := c.Tracker().Get(corev1.SchemeGroupVersion.WithResource("configmaps"), action.GetNamespace(), cm.Name)
			if e != nil {
				return true, nil, e
			}
			if old.(*corev1.ConfigMap).ResourceVersion != cm.ResourceVersion {
				return true, nil, apierrors.NewConflict(corev1.Resource("configmaps"), cm.Name, fmt.Errorf("stale"))
			}
		default:
			return false, nil, nil
		}
		version++
		cm.ResourceVersion = strconv.Itoa(version)
		return false, nil, nil
	})
	return c
}

type ghFixture struct {
	previewRef        string
	missingProtection bool
	pat               bool
	statuses          []map[string]any
	statusPosts       int
	comment           string
	commentWrites     int

	base, head, tree string
	pr               bool
	merged           bool
	closed           bool
	checks           map[string]string
	files            map[string][]byte
	deployed         map[string][]byte
	reviews          []map[string]any
	denyRepo         bool
	wrongHead        bool
}

func (f *ghFixture) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	p := r.URL.Path
	var body map[string]any
	if r.Method != "GET" {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	switch {
	case p == "/user":
		reply(map[string]any{"id": 99, "login": "publisher", "type": "User"})
	case strings.Contains(p, "/commits/") && strings.HasSuffix(p, "/statuses"):
		out := []map[string]any{}
		parts := strings.Split(p, "/")
		head := parts[len(parts)-2]
		for i := len(f.statuses) - 1; i >= 0; i-- {
			if f.statuses[i]["sha"] == head {
				out = append(out, f.statuses[i])
			}
		}
		reply(out)
	case strings.Contains(p, "/statuses/"):
		f.statusPosts++
		body["creator"] = map[string]any{"id": 99}
		body["sha"] = p[strings.LastIndex(p, "/")+1:]
		f.statuses = append(f.statuses, body)
		f.checks[body["context"].(string)] = body["state"].(string)
		reply(map[string]any{"id": f.statusPosts})
	case strings.Contains(p, "/issues/"):
		f.comment = body["body"].(string)
		f.commentWrites++
		reply(map[string]any{"id": 7})
	case strings.HasSuffix(p, "/protection"):
		if f.missingProtection {
			reply(map[string]any{})
			return
		}
		checks := []any{}
		for _, n := range []string{"validation", "deployment-diff", "approval"} {
			appID := 1
			if f.pat {
				appID = -1
			}
			checks = append(checks, map[string]any{"context": "suparship/" + n, "app_id": appID})
		}
		reply(map[string]any{"required_status_checks": map[string]any{"strict": true, "checks": checks}})
	case strings.HasPrefix(p, "/user/"):
		id, _ := strconv.Atoi(strings.TrimPrefix(p, "/user/"))
		reply(map[string]any{"id": id, "login": "peer"})
	case strings.HasSuffix(p, "/permission"):
		permission := "write"
		if f.denyRepo {
			permission = "read"
		}
		reply(map[string]any{"permission": permission})
	case strings.HasSuffix(p, "/reviews"):
		reply(f.reviews)
	case strings.Contains(p, "/check-runs"):
		f.checks[body["name"].(string)] = body["conclusion"].(string)
		reply(map[string]any{"id": 1})
	case strings.HasSuffix(p, "/merge"):
		if body["sha"] != f.head || f.checks["suparship/approval"] != "success" {
			w.WriteHeader(409)
			return
		}
		f.merged = true
		reply(map[string]any{"merged": true})
	case strings.HasSuffix(p, "/pulls/1"):
		if r.Method == "PATCH" && body["state"] == "closed" {
			f.closed = true
		}
		state := "open"
		if f.closed || f.merged {
			state = "closed"
		}
		head := f.head
		if f.wrongHead {
			head = "tampered"
		}
		reply(map[string]any{"number": 1, "html_url": "https://github.com/org/gitops/pull/1", "state": state, "merged": f.merged, "merge_commit_sha": "merged", "head": map[string]any{"sha": head, "ref": "suparship/change-" + string(f.files["requestID"]), "repo": map[string]any{"full_name": "org/gitops"}}, "base": map[string]any{"sha": f.base, "ref": "main"}})
	case strings.HasSuffix(p, "/pulls"):
		if r.Method == "GET" {
			if f.pr {
				reply([]any{map[string]any{"number": 1, "html_url": "https://github.com/org/gitops/pull/1"}})
			} else {
				reply([]any{})
			}
		} else {
			f.pr = true
			reply(map[string]any{"number": 1, "html_url": "https://github.com/org/gitops/pull/1"})
		}
	case strings.Contains(p, "/contents/"):
		file := strings.SplitN(p, "/contents/", 2)[1]
		content := []byte("replicaCount: 1\nimage:\n  tag: v1\n")
		if r.URL.Query().Get("ref") == "merged" {
			content = f.files[file]
		} else if value, ok := f.deployed[file]; ok {
			content = value
		} else if f.merged {
			content = f.files[file]
		}
		reply(map[string]any{"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString(content)})
	case strings.HasSuffix(p, "/git/trees"):
		for _, raw := range body["tree"].([]any) {
			entry := raw.(map[string]any)
			f.files[entry["path"].(string)] = []byte(entry["content"].(string))
		}
		f.tree = "tree-" + strconv.Itoa(len(f.files))
		reply(map[string]any{"sha": f.tree})
	case strings.HasSuffix(p, "/git/commits"):
		f.head = "head-" + f.tree
		reply(map[string]any{"sha": f.head})
	case strings.Contains(p, "/git/commits/"):
		tree := f.tree
		if strings.HasSuffix(p, "/"+f.base) {
			tree = "base-tree"
		}
		reply(map[string]any{"tree": map[string]string{"sha": tree}})
	case strings.Contains(p, "/git/ref/heads/"):
		if strings.HasSuffix(p, "/main") {
			reply(map[string]any{"object": map[string]string{"sha": f.base}})
		} else if f.pr || f.previewRef != "" {
			reply(map[string]any{"object": map[string]string{"sha": f.head}})
		} else {
			w.WriteHeader(404)
		}
	case strings.HasSuffix(p, "/git/refs/heads/main"):
		if r.Method != "PATCH" || body["force"] != false || body["sha"] != f.head {
			w.WriteHeader(422)
			return
		}
		f.base = f.head
		f.deployed = Clone(f.files)
		reply(map[string]any{})
	case strings.Contains(p, "/git/refs"):
		if r.Method == "POST" {
			f.previewRef, _ = body["ref"].(string)
		}
		if r.Method == "DELETE" && strings.HasSuffix(p, "/git/"+f.previewRef) {
			f.previewRef = ""
		}
		reply(map[string]any{})
	default:
		panic(r.Method + " " + p)
	}
}
func fixture(t *testing.T) (*Service, *ghFixture) {
	t.Helper()
	ctx := context.Background()
	c := versionedClient()
	apps := kube.NewK8sAppStore(c)
	app := &domain.App{Name: "api", ProjectName: "demo", Spec: domain.AppSpec{EnvironmentDefaults: map[string]domain.EnvironmentOverride{"prod": {RawValues: map[string]any{"replicaCount": float64(1)}}, "staging": {RawValues: map[string]any{"replicaCount": float64(7)}}}}}
	if e := apps.SaveApp(ctx, "demo", app); e != nil {
		t.Fatal(e)
	}
	config := testConfig()
	config.RequireApproval = true
	s := New(config, &Store{Client: c}, apps, &testAuthz{})
	for i, u := range []string{"alice", "bob", "carol"} {
		if e := s.Store.Link(ctx, Identity{u, int64(i + 1), u}); e != nil {
			t.Fatal(e)
		}
	}
	f := &ghFixture{base: "base", checks: map[string]string{}, files: map[string][]byte{}, deployed: map[string][]byte{}}
	httpServer := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(httpServer.Close)
	s.GitHub.API = httpServer.URL
	s.GitHub.token = "installation"
	s.GitHub.expires = time.Now().Add(time.Hour)
	s.Argo.Run = func(_ context.Context, args []string) ([]byte, int, error) {
		switch args[1] {
		case "get":
			return []byte(`{"spec":{"project":"demo","source":{"repoURL":"https://github.com/org/gitops.git","targetRevision":"main","path":"gitops-output/envs/prod/demo/api","helm":{"valueFiles":["values.yaml"]}}},"status":{"sync":{"revision":"merged","status":"Synced"},"health":{"status":"Healthy"}}}`), 0, nil
		case "manifests":
			n := 1
			if args[len(args)-1] != f.base {
				n = 3
			}
			b, _ := json.Marshal(workload(float64(n)))
			return b, 0, nil
		case "diff":
			return []byte("- replicas: 1\n+ replicas: 3\n"), 1, nil
		default:
			t.Fatalf("unexpected command %v", args)
			return nil, 0, nil
		}
	}
	return s, f
}
func createRequest(t *testing.T, s *Service, f *ghFixture) *Request {
	t.Helper()
	r, e := s.Create(context.Background(), s.Config.Scopes[0], "alice", "Scale production", Patch{"replicaCount": float64(3)})
	if e != nil {
		t.Fatal(e)
	}
	f.files["requestID"] = []byte(r.ID)
	return r
}
func TestWorkflowApprovalsAcrossInterfaces(t *testing.T) {
	for _, origin := range []string{"ui", "github"} {
		t.Run(origin, func(t *testing.T) {
			ctx := context.Background()
			s, f := fixture(t)
			r := createRequest(t, s, f)
			if e := s.Refresh(ctx, r); e != nil {
				t.Fatal(e)
			}
			a, _ := s.Apps.GetApp(ctx, "demo", "api")
			if Values(a, r.Scope)["replicaCount"] != float64(1) {
				t.Fatal("pending request changed active state")
			}
			if r.Ready {
				t.Fatal("ready without peer")
			}
			if e := s.Review(ctx, r, "alice", r.Head, "approved"); e == nil {
				t.Fatal("self approval accepted")
			}
			if origin == "ui" {
				if e := s.Review(ctx, r, "bob", r.Head, "approved"); e != nil {
					t.Fatal(e)
				}
			} else {
				f.reviews = []map[string]any{{"user": map[string]any{"id": 2, "login": "bob"}, "state": "APPROVED", "commit_id": r.Head, "submitted_at": time.Now()}}
			}
			if e := s.Refresh(ctx, r); e != nil {
				t.Fatal(e)
			}
			if !r.Ready {
				t.Fatal("peer approval not recognized")
			}
			if origin == "ui" {
				f.merged = true
				if e := s.Refresh(ctx, r); e != nil {
					t.Fatal(e)
				}
			} else {
				if e := s.Merge(ctx, r, r.Head); e != nil {
					t.Fatal(e)
				}
			}
			a, _ = s.Apps.GetApp(ctx, "demo", "api")
			if r.State != "merged" || r.Deployment != "healthy" || Values(a, r.Scope)["replicaCount"] != float64(3) || a.Spec.EnvironmentDefaults["staging"].RawValues["replicaCount"] != float64(7) {
				t.Fatalf("merged state incorrect: %+v %+v", r, a)
			}
			if e := s.Refresh(ctx, r); e != nil {
				t.Fatal("replay:", e)
			}
		})
	}
}
func TestReadinessInvalidation(t *testing.T) {
	for _, cause := range []string{"permissions", "tamper", "changes_requested", "active_edit", "stale_head"} {
		t.Run(cause, func(t *testing.T) {
			ctx := context.Background()
			s, f := fixture(t)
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
			if !r.Ready {
				t.Fatal("expected approval")
			}
			switch cause {
			case "permissions":
				f.denyRepo = true
			case "tamper":
				f.wrongHead = true
			case "changes_requested":
				if e := s.Review(ctx, r, "carol", r.Head, "changes_requested"); e != nil {
					t.Fatal(e)
				}
			case "active_edit":
				a, _ := s.Apps.GetApp(ctx, "demo", "api")
				a.Spec.DisplayName = "changed"
				if e := s.Apps.SaveApp(ctx, "demo", a); e != nil {
					t.Fatal(e)
				}
			case "stale_head":
				if s.Review(ctx, r, "bob", "old", "approved") == nil {
					t.Fatal("accepted stale review")
				}
				return
			}
			_ = s.Refresh(ctx, r)
			if r.Ready {
				t.Fatal("invalid approval remained ready")
			}
			if f.checks["suparship/approval"] == "success" {
				t.Fatal("GitHub merge gate remained green")
			}
		})
	}
}
func TestIdentityUniquenessAndLease(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	if s.Store.Link(ctx, Identity{"imposter", 2, "bob"}) == nil {
		t.Fatal("duplicate identity")
	}
	release, e := s.Store.Lock(ctx, "one")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Store.Lock(ctx, "two"); e == nil {
		t.Fatal("concurrent lease granted")
	}
	release()
	release2, e := s.Store.Lock(ctx, "two")
	if e != nil {
		t.Fatal(e)
	}
	release2()
}
func TestGuardRecoversMissedMergeAndRejectsStalePublisher(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	r := createRequest(t, s, f)
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("git: %s %v", b, e)
		}
	}
	git("init")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	write := func(path string, b []byte) {
		t.Helper()
		full := filepath.Join(dir, path)
		if e := os.MkdirAll(filepath.Dir(full), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(full, b, 0644); e != nil {
			t.Fatal(e)
		}
	}
	marker, _ := json.Marshal(r.Marker())
	f.deployed[r.Scope.Marker()] = marker
	write(r.Scope.Marker(), marker)
	write(r.Scope.ValuesPath, []byte("replicaCount: 3\nimage:\n  tag: promoted\n"))
	git("add", ".")
	git("commit", "-m", "Merged review")
	savedScope := s.Config.Scopes[0]
	s.Config.Scopes[0].ArgoApplication = "unreconciled-replacement"
	if e := s.Guard(ctx, dir, false); e == nil {
		t.Fatal("unreconciled old mapping accepted")
	}
	s.Config.Scopes[0] = savedScope
	stale, _ := s.Apps.GetApp(ctx, "demo", "api")
	if e := s.Guard(ctx, dir, false); e != nil {
		t.Fatal(e)
	}
	if e := s.Apps.SaveApp(ctx, "demo", stale); !apierrors.IsConflict(e) {
		t.Fatalf("stale app write not rejected: %v", e)
	}
	write(r.Scope.ValuesPath, []byte("replicaCount: 1\nimage:\n  tag: promoted\n"))
	if s.Guard(ctx, dir, true) == nil {
		t.Fatal("stale publisher accepted")
	}
	write(r.Scope.ValuesPath, []byte("replicaCount: 3\nimage:\n  tag: promoted\n"))
	if e := s.Guard(ctx, dir, true); e != nil {
		t.Fatal(e)
	}
	a, _ := s.Apps.GetApp(ctx, "demo", "api")
	Apply(a, r.Scope, Patch{"replicaCount": float64(4)})
	if e := s.Apps.SaveApp(ctx, "demo", a); e != nil {
		t.Fatal(e)
	}
	write(r.Scope.ValuesPath, []byte("replicaCount: 4\n"))
	if e := s.Guard(ctx, dir, true); e != nil {
		t.Fatal("later direct edit must survive", e)
	}
	// A settings remap must not let an already applied marker block publishing,
	// but an unacknowledged marker must still fail closed.
	originalScope := s.Config.Scopes[0]
	s.Config.Scopes[0].ArgoApplication = "api-prod-replacement"
	if e := s.Guard(ctx, dir, false); e != nil {
		t.Fatal("drained remap blocked", e)
	}
	s.Config.Scopes[0] = originalScope
	if e := os.Remove(filepath.Join(dir, r.Scope.Marker())); e != nil {
		t.Fatal(e)
	}
	if s.Guard(ctx, dir, true) == nil {
		t.Fatal("marker removal accepted")
	}
}
func TestStoreRejectsConcurrentUpdate(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	r := createRequest(t, s, f)
	copy, _ := s.Store.Get(ctx, r.ID)
	r.Error = "first"
	if e := s.Store.Save(ctx, r); e != nil {
		t.Fatal(e)
	}
	copy.Error = "lost"
	if !apierrors.IsConflict(s.Store.Save(ctx, copy)) {
		t.Fatal("concurrent update accepted")
	}
}

func TestAuthorEditInvalidatesApprovalAndPreservesHistory(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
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
	if e := s.Edit(ctx, r, "bob", r.Head, "Wrong editor", Patch{"replicaCount": float64(4)}); e == nil {
		t.Fatal("peer edited author's proposal")
	}
	if e := s.Edit(ctx, r, "alice", r.Head, "Scale to four", Patch{"replicaCount": float64(4)}); e != nil {
		t.Fatal(e)
	}
	if r.Ready || r.State != "preparing" || f.checks["suparship/approval"] == "success" {
		t.Fatal("edited proposal retained approval")
	}
	if len(r.Reviews) == 0 {
		t.Fatal("edit lost review audit history")
	}
}
func TestFailedDiffBlocksPreviouslyApprovedRequest(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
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
	s.Argo.Run = func(context.Context, []string) ([]byte, int, error) { return nil, 2, nil }
	if e := s.Refresh(ctx, r); e == nil {
		t.Fatal("failed Argo comparison succeeded")
	}
	if r.Ready || f.checks["suparship/approval"] == "success" || f.checks["suparship/deployment-diff"] == "success" {
		t.Fatal("failed diff left merge gate open")
	}
}

func TestOptionalApprovalAllowsValidatedProposalWithoutPeer(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	s.Config.RequireApproval = false
	f.missingProtection = true
	r := createRequest(t, s, f)
	if err := s.Refresh(ctx, r); err != nil {
		t.Fatal(err)
	}
	if !r.Ready || f.checks["suparship/approval"] != "success" {
		t.Fatalf("optional approval blocked: ready=%v checks=%v", r.Ready, f.checks)
	}
	if err := s.Merge(ctx, r, "stale-head"); err == nil {
		t.Fatal("stale head accepted")
	}
	if err := s.Merge(ctx, r, r.Head); err != nil {
		t.Fatal(err)
	}
	if r.State != "merged" {
		t.Fatalf("state=%s", r.State)
	}
}

func TestOptionalApprovalStillBlocksFailedComparison(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	s.Config.RequireApproval = false
	r := createRequest(t, s, f)
	s.Argo.Run = func(context.Context, []string) ([]byte, int, error) {
		return nil, 1, fmt.Errorf("comparison unavailable")
	}
	if err := s.Merge(ctx, r, r.Head); err == nil {
		t.Fatal("applied without comparison")
	}
	if r.Ready || f.merged {
		t.Fatal("failed comparison allowed apply")
	}
}
