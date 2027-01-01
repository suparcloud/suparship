package gitops

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectExistsInTree(t *testing.T) {
	for _, rel := range []string{"envs/dev/demo/external.yaml", "envs/dev/_clusters/cluster/demo/web/values.yaml", "previews/dev/demo/pr1/web/app.yaml", "_composed-apps/dev/demo/web/application.yaml", "envs-external/staging/demo/api/app.yaml", "_app-resources/prod/demo/other.yaml", "previews/demo/pr1/app.yaml", "dev/demo/foo.yaml", "_infra/demo-appproject.yaml", "_infra/team/custom.yml"} {
		t.Run(rel, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, rel)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			data := "kind: Service\n"
			if rel == "_infra/team/custom.yml" {
				data += "---\nkind: AppProject\nmetadata:\n  name: demo\n"
			}
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string]bool{"demo": true, "dem": false} {
				if got, err := projectExistsInTree(root, name); err != nil || got != want {
					t.Fatalf("%s: %v, %v", name, got, err)
				}
			}
		})
	}
}
