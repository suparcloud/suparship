package changerequest

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestHistoricalMergeCannotReplayAfterRevertAndRestart(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	older := createRequest(t, s, f)
	deploy := func(r *Request) {
		t.Helper()
		r.State = "merged"
		if err := s.Store.Save(ctx, r); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(r.Marker())
		f.deployed[r.Scope.Marker()] = raw
		if err := s.reconcile(ctx, r.Marker()); err != nil {
			t.Fatal(err)
		}
	}
	deploy(older)
	newer, err := s.Create(ctx, older.Scope, "alice", "Return to one replica", Patch{"replicaCount": float64(1)})
	if err != nil {
		t.Fatal(err)
	}
	deploy(newer)
	// A new service instance must rely on persisted completion records.
	restarted := *s
	if err := restarted.reconcile(ctx, older.Marker()); err != nil {
		t.Fatal(err)
	}
	app, _ := s.Apps.GetApp(ctx, "demo", "api")
	if got := Values(app, older.Scope)["replicaCount"]; got != float64(1) {
		t.Fatalf("historical merge rolled back desired state: %v", got)
	}
	if !app.ReviewReceipts[older.ID] || !app.ReviewReceipts[newer.ID] || app.AppliedReviews[older.Scope.Key()] != newer.ID {
		t.Fatal("missing durable completion records")
	}
	delete(app.ReviewReceipts, older.ID)
	if err := s.Apps.SaveApp(ctx, "demo", app); !apierrors.IsConflict(err) {
		t.Fatalf("completion record removal accepted: %v", err)
	}
}

func TestSupersededUnappliedMergeIsSkipped(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	older := createRequest(t, s, f)
	latest := older.Marker()
	latest.ID = "newer-merge"
	latest.Patch = Patch{"replicaCount": float64(4)}
	raw, _ := json.Marshal(latest)
	f.deployed[older.Scope.Marker()] = raw
	if err := s.reconcile(ctx, older.Marker()); err != nil {
		t.Fatal(err)
	}
	app, _ := s.Apps.GetApp(ctx, "demo", "api")
	if got := Values(app, older.Scope)["replicaCount"]; got != float64(1) {
		t.Fatalf("superseded patch applied: %v", got)
	}
	if app.ReviewReceipts[older.ID] {
		t.Fatal("skipped patch recorded as applied")
	}
}

func TestGeneratedComposedApplicationPinsAllSharedSources(t *testing.T) {
	c := testConfig()
	scope := c.Scopes[0]
	scope.Component = "web"
	scope.SourcePosition = 1
	scope.ValuesPath = "gitops-output/envs/prod/demo/api/components/web/values.yaml"
	app := &domain.App{Name: "api", ProjectName: "demo", Spec: domain.AppSpec{Components: []domain.ComponentSpec{{Name: "web", Enabled: true, Template: &domain.AppTemplateRef{Name: "web-service", Version: "1.0.0"}}}}}
	generated := gitops.BuildComposedApplication(app, gitops.ComposedBuildOptions{RepoURL: "https://github.com/org/gitops.git", TargetRevision: "main", AppName: "api-prod", EnvName: "prod", SubPath: "gitops-output", ComponentValues: map[string]string{"web": scope.ValuesPath}})
	raw, _ := json.Marshal(generated)
	var application map[string]any
	if err := json.Unmarshal(raw, &application); err != nil {
		t.Fatal(err)
	}
	spec := obj(application["spec"])
	sources := spec["sources"].([]any)
	spec["sources"] = append(sources, map[string]any{"repoURL": "https://github.com/org/independent.git", "targetRevision": strings.Repeat("a", 40), "path": "manifests"})
	raw, _ = json.Marshal(application)
	calls := 0
	argo := &Argo{Config: c, Run: func(_ context.Context, args []string) ([]byte, int, error) {
		if args[1] == "get" {
			return raw, 0, nil
		}
		calls++
		sha := "head"
		if calls == 1 {
			sha = "base"
		}
		want := revisionArgs([]int{1, 2}, sha)
		if !reflect.DeepEqual(args[len(args)-len(want):], want) {
			t.Fatalf("inconsistent source overrides: %v", args)
		}
		if args[1] == "diff" {
			return []byte("+ replicas: 3"), 1, nil
		}
		replicas := float64(3)
		if sha == "base" {
			replicas = 1
		}
		b, _ := json.Marshal(workload(replicas))
		return b, 0, nil
	}}
	if _, _, err := argo.Diff(context.Background(), &Request{Scope: scope, Base: "base", Head: "head"}); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("expected base/proposed/live comparisons, got %d", calls)
	}
	independent := obj(spec["sources"].([]any)[2])
	independent["targetRevision"] = "main"
	raw, _ = json.Marshal(application)
	if err := argo.Validate(context.Background(), scope); err == nil {
		t.Fatal("independent floating source accepted")
	}
}

func TestRealExternalDiffRetainsTuningAndRedactsSecrets(t *testing.T) {
	for _, command := range []string{"diff", argoExternalDiff} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			before := filepath.Join(dir, "before")
			after := filepath.Join(dir, "after")
			for path, content := range map[string]string{
				before: "spec:\n  replicas: 1\n  cpu: 100m\n  memory: 64Mi\n  password: old-secret\n",
				after:  "spec:\n  replicas: 3\n  cpu: \"1\"\n  memory: 128Mi\n  password: new-secret\n",
			} {
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			args := strings.Fields(command)
			raw, err := exec.Command(args[0], append(args[1:], before, after)...).Output()
			if x, ok := err.(*exec.ExitError); !ok || x.ExitCode() != 1 {
				t.Fatalf("diff: %v", err)
			}
			out := redactDiff(append([]byte("===== apps/Deployment demo/api ======\n"), raw...))
			for _, want := range []string{"apps/Deployment demo/api", "replicas: 1", "replicas: 3", "cpu: 100m", "cpu: \"1\"", "memory: 64Mi", "memory: 128Mi"} {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q in %s", want, out)
				}
			}
			if strings.Contains(out, "secret") || strings.Contains(out, dir) {
				t.Fatal(out)
			}
		})
	}
	if out := redactDiff([]byte("+ cpu: secret\n+ replicas: token\n+ cpu: 1 # secret\n")); strings.Contains(out, "secret") || strings.Contains(out, "token") {
		t.Fatal(out)
	}
}

// Simulate a newer desired-state writer after reconciliation reads its version.
type concurrentReviewStore struct {
	domain.AppStore
	afterRead func()
}

func (s concurrentReviewStore) GetApp(ctx context.Context, project, name string) (*domain.App, error) {
	app, err := s.AppStore.GetApp(ctx, project, name)
	if err == nil {
		s.afterRead()
	}
	return app, err
}
func TestReconciliationRejectsConcurrentDesiredStateWrite(t *testing.T) {
	ctx := context.Background()
	s, f := fixture(t)
	r := createRequest(t, s, f)
	raw, _ := json.Marshal(r.Marker())
	f.deployed[r.Scope.Marker()] = raw
	original := s.Apps
	s.Apps = concurrentReviewStore{AppStore: original, afterRead: func() {
		newer, err := original.GetApp(ctx, "demo", "api")
		if err != nil {
			t.Fatal(err)
		}
		Apply(newer, r.Scope, Patch{"replicaCount": float64(4)})
		if err := original.SaveApp(ctx, "demo", newer); err != nil {
			t.Fatal(err)
		}
	}}
	if err := s.reconcile(ctx, r.Marker()); !apierrors.IsConflict(err) {
		t.Fatalf("stale reconciliation accepted: %v", err)
	}
	app, _ := original.GetApp(ctx, "demo", "api")
	if Values(app, r.Scope)["replicaCount"] != float64(4) || app.ReviewReceipts[r.ID] {
		t.Fatal("concurrent desired state overwritten")
	}
}

func TestCopiedAppCanBeSavedAgainAfterCreation(t *testing.T) {
	ctx := context.Background()
	s, _ := fixture(t)
	original, err := s.Apps.GetApp(ctx, "demo", "api")
	if err != nil {
		t.Fatal(err)
	}
	copied := *original
	copied.Name = "api-copy"
	if err := s.Apps.SaveApp(ctx, "demo", &copied); err != nil {
		t.Fatal(err)
	}
	persisted, err := s.Apps.GetApp(ctx, "demo", "api-copy")
	if err != nil {
		t.Fatal(err)
	}
	if copied.StoreVersion != persisted.StoreVersion {
		t.Fatal("created app retained its source version")
	}
	Apply(&copied, s.Config.Scopes[0], Patch{"replicaCount": float64(5)})
	if err := s.Apps.SaveApp(ctx, "demo", &copied); err != nil {
		t.Fatalf("save after creation failed: %v", err)
	}
}

func TestCreateFromValuesRejectsStaleDraftWithoutApplying(t *testing.T) {
	ctx := context.Background()
	s, _ := fixture(t)
	scope := s.Config.Scopes[0]
	if _, err := s.CreateFromValues(ctx, scope, "alice", "Scale", Patch{"replicaCount": float64(3)}, map[string]any{"replicaCount": float64(0)}); err == nil {
		t.Fatal("accepted stale draft")
	}
	list, err := s.Store.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatal("stale draft was persisted")
	}
	app, err := s.Apps.GetApp(ctx, "demo", "api")
	if err != nil {
		t.Fatal(err)
	}
	before := Clone(Values(app, scope))
	request, err := s.CreateFromValues(ctx, scope, "alice", "Scale", Patch{"replicaCount": float64(3)}, before)
	if err != nil {
		t.Fatal(err)
	}
	if request.State != "preparing" {
		t.Fatal(request.State)
	}
	after, err := s.Apps.GetApp(ctx, "demo", "api")
	if err != nil {
		t.Fatal(err)
	}
	if Digest(before) != Digest(Values(after, scope)) {
		t.Fatal("creating a proposal changed active values")
	}
}
