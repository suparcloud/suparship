package changerequest

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func workload(replicas float64) map[string]any {
	return map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "api", "namespace": "demo"}, "spec": map[string]any{"replicas": replicas, "template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "api", "image": "example:v1", "resources": map[string]any{"requests": map[string]any{"cpu": "100m"}}}}}}}}
}
func TestDesiredDiffAcceptsArbitraryChanges(t *testing.T) {
	old := workload(1)
	next := workload(3)
	out, e := desiredDiff([]map[string]any{old}, []map[string]any{next})
	if e != nil || !strings.Contains(out, "Proposed") {
		t.Fatalf("%s %v", out, e)
	}
	obj(obj(obj(next["spec"])["template"])["spec"])["containers"].([]any)[0].(map[string]any)["image"] = "malicious:v2"
	if out, e = desiredDiff([]map[string]any{old}, []map[string]any{next}); e != nil || !strings.Contains(out, "malicious:v2") {
		t.Fatalf("image change hidden: %s %v", out, e)
	}
	if out, e = desiredDiff([]map[string]any{old}, nil); e != nil || !strings.Contains(out, "Removed") {
		t.Fatalf("deletion hidden: %s %v", out, e)
	}
	if out, e = desiredDiff(nil, []map[string]any{next}); e != nil || !strings.Contains(out, "Added") {
		t.Fatalf("addition hidden: %s %v", out, e)
	}
}
func TestRedactLiveDiff(t *testing.T) {
	out := redactDiff([]byte("- replicas: 1\n+ replicas: 3\n- password: secret123\n+ value: secret456\n+ cpu: 200m\n"))
	if strings.Contains(out, "secret") || !strings.Contains(out, "replicas: 3") {
		t.Fatal(out)
	}
}
func TestDiffExitCodesAndReadOnlyCommands(t *testing.T) {
	for _, code := range []int{0, 1, 2} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			c := testConfig()
			a := &Argo{Config: c, Run: func(_ context.Context, args []string) ([]byte, int, error) {
				switch args[1] {
				case "get":
					return []byte(`{"spec":{"project":"demo","source":{"repoURL":"https://github.com/org/gitops.git","targetRevision":"main","path":"gitops-output/envs/prod/demo/api","helm":{"valueFiles":["values.yaml"]}}}}`), 0, nil
				case "manifests":
					replicas := "1"
					if args[len(args)-1] == "head" {
						replicas = "3"
					}
					return []byte("apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: api\nspec:\n  replicas: " + replicas + "\n"), 0, nil
				case "diff":
					return []byte("- replicas: 1\n+ replicas: 3\n"), code, nil
				default:
					t.Fatalf("unexpected command: %v", args)
					return nil, 0, nil
				}
			}}
			_, live, e := a.Diff(context.Background(), &Request{Scope: c.Scopes[0], Base: "base", Head: "head"})
			if (e != nil) != (code > 1) {
				t.Fatalf("exit %d: %v", code, e)
			}
			if code == 1 && !strings.Contains(live, "replicas: 3") {
				t.Fatal(live)
			}
		})
	}
}
func TestRevisionTargetsOnlyGitOpsSource(t *testing.T) {
	args := revisionArgs([]int{3}, "abc")
	if strings.Join(args, " ") != "--revisions abc --source-positions 3" {
		t.Fatal(args)
	}
}
