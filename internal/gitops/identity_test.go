package gitops

import (
	"gopkg.in/yaml.v3"
	"os"
	"path/filepath"
	"testing"
)

func TestProjectIdentityRoundTrip(t *testing.T) {
	p := &Publisher{}
	root := t.TempDir()
	base := filepath.Join(root, composedAppsDir, "staging", "demo", "notes", "_targets", "east")
	file := filepath.Join(root, "_infra", "renamed-appproject.yaml")
	for _, svc := range []string{"web", "db"} {
		a := &Application{Kind: "Application"}
		a.Metadata.Name = "demo-notes-east-" + svc
		a.Metadata.Namespace = "argocd"
		a.Metadata.Labels = map[string]string{"suparship.io/project": "demo", "suparship.io/app": "notes", "suparship.io/env": "staging", "suparship.io/cluster": "east"}
		if svc == "web" {
			a.Metadata.Labels[serviceLabel] = svc
		}
		a.Spec.Project = "demo"
		a.Spec.Destination = ApplicationDestination{Server: "https://east", Namespace: "notes-staging"}
		a.Spec.Sources = []ApplicationSource{{Ref: "appvalues", RepoURL: "https://git"}, {RepoURL: "https://git", Helm: &HelmSource{ReleaseName: "notes-" + svc}}}
		if err := p.writeManifest(filepath.Join(base, svc+"-application.yaml"), a); err != nil {
			t.Fatal(err)
		}
	}
	for _, reverse := range []bool{false, true} {
		h := &Handoff{New: map[string]string{}}
		if err := p.applyIdentity(root, "demo", "notes", "renamed", reverse, h); err != nil {
			t.Fatal(err)
		}
		expected, prefix, suffix := "renamed", "renamed-", "-east"
		if reverse {
			expected, prefix, suffix = "demo", "demo-notes-east-", ""
		}
		for _, svc := range []string{"web", "db"} {
			var a Application
			data, err := os.ReadFile(filepath.Join(base, svc+"-application.yaml"))
			if err != nil || yaml.Unmarshal(data, &a) != nil || a.Metadata.Name != prefix+svc+suffix || a.Spec.Project != expected || a.Spec.Sources[1].Helm.ReleaseName != "notes-"+svc || h.New[prefix+svc+suffix] != "staging-composed" {
				t.Fatal(svc, a, err)
			}
		}
		if !reverse {
			var project AppProject
			data, err := os.ReadFile(file)
			if err != nil || yaml.Unmarshal(data, &project) != nil || len(project.Spec.Destinations) != 1 || project.Spec.Destinations[0].Namespace != "notes-staging" || len(project.Spec.SourceRepos) != 1 || project.Spec.SourceRepos[0] != "https://git" || checkClassicProject(file) == nil {
				t.Fatal(project, err)
			}
			if err := p.applyIdentity(root, "demo", "notes", "renamed", false, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("AppProject left behind")
	}
	if err := p.writeFile(file, []byte("kind: AppProject\n")); err != nil {
		t.Fatal(err)
	}
	if p.applyIdentity(root, "demo", "notes", "renamed", false, nil) == nil {
		t.Fatal("claimed foreign AppProject")
	}
}
