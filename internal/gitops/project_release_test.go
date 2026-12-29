package gitops

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestProjectReleasePipeline(t *testing.T) {
	p := ProjectReleasePipeline{
		Project: "demo", Warehouse: "phase-zero-release", Stage: "phase-zero-production",
		RepoURL: "https://github.com/example/disposable.git", ReleaseBranch: "releases",
		ManifestPath: "releases/demo/manifest.json",
		RunnerURL:    "https://runner.example.com/release", RunnerSecret: "runner-token",
		SourceStages: []string{"phase-zero-validation"},
	}
	w, s, err := BuildProjectReleasePipeline(p)
	if err != nil {
		t.Fatal(err)
	}
	if w.Spec.Subscriptions[0].Git.Branch != "releases" || s.Spec.RequestedFreight[0].Sources.Direct {
		t.Fatal("unexpected release origin or destination eligibility")
	}
	steps := s.Spec.PromotionTemplate.Spec.Steps
	if len(steps) != 1 || steps[0].Uses != "http" {
		t.Fatal("expected one trusted writer invocation")
	}
	b, err := yaml.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ctx.promotion", "ctx.targetFreight.name", `warehouse("phase-zero-release")`, "phase-zero-validation", "response.body.commit"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("stage missing %s", want)
		}
	}
	// Optional fixture export for server-side dry-run against a disposable installation.
	if file := os.Getenv("SUPARSHIP_PHASE_ZERO_SPEC"); file != "" {
		wh, err := yaml.Marshal(w)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(file, append(append(wh, []byte("---\n")...), b...), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p.RunnerURL = "http://runner.example.com"
	if _, _, err := BuildProjectReleasePipeline(p); err == nil {
		t.Fatal("accepted insecure runner URL")
	}
}

func TestProjectReleaseApplicationHealthRevision(t *testing.T) {
	_, stage, err := BuildProjectReleasePipeline(ProjectReleasePipeline{
		Project: "demo", Warehouse: "releases", Stage: "prod",
		RepoURL: "https://example.com/release.git", ReleaseBranch: "releases", ManifestPath: "manifest.json",
		RunnerURL: "https://runner.example.com/publish", RunnerSecret: "runner-token",
		SourceStages:     []string{"validation"},
		ArgoApplications: []ObjectMeta{{Name: "service-a", Namespace: "argocd"}, {Name: "service-b", Namespace: "argocd"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	steps := stage.Spec.PromotionTemplate.Spec.Steps
	if len(steps) != 2 || steps[1].Uses != "argocd-update" {
		t.Fatal("missing Argo health step")
	}
	for _, app := range steps[1].Config["apps"].([]map[string]any) {
		source := app["sources"].([]map[string]any)[0]
		if source["repoURL"] != "https://example.com/release.git" || source["desiredRevision"] != "${{ outputs['publish-release'].commit }}" || source["updateTargetRevision"] != false {
			t.Fatal("Argo health must check exact deployment commit without pinning target ref", source)
		}
	}
}
