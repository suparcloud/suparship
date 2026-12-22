package gitops

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestServiceApplicationHandoff(t *testing.T) {
	p := &Publisher{}
	root := t.TempDir()
	live := "_composed-apps/staging/demo/notes/_targets/east/application.yaml"
	archive := ".suparship/releases/demo/notes/staging/east-application.yaml"
	app := Application{Kind: "Application"}
	app.Metadata.Name = "demo-notes-east"
	app.Metadata.Namespace = "argocd"
	app.Metadata.Finalizers = []string{ArgoCDResourcesFinalizer}
	app.Metadata.Annotations = map[string]string{"kargo.akuity.io/authorized-stage": "kargo-notes:release-staging"}
	app.Metadata.Labels = map[string]string{"suparship.io/project": "demo", "suparship.io/app": "notes", "suparship.io/cluster": "east", "suparship.io/env": "staging"}
	app.Spec.Sources = []ApplicationSource{{Ref: "appvalues"}, {Helm: &HelmSource{ReleaseName: "notes-web"}}, {Helm: &HelmSource{ReleaseName: "notes-api"}}}
	for _, file := range []string{live, archive} {
		if err := p.writeManifest(filepath.Join(root, file), &app); err != nil {
			t.Fatal(err)
		}
	}
	stage := filepath.Join(root, "_infra/kargo/stage.yaml")
	if err := p.writeFile(stage, []byte("spec:\n  promotionTemplate:\n    spec:\n      steps:\n        - uses: copy\n          config: {inPath: ./src/"+archive+", outPath: ./src/"+live+"}\n        - uses: argocd-update\n          config: {apps: [{name: demo-notes-east}]}\n")); err != nil {
		t.Fatal(err)
	}
	read := func(file string) []byte {
		t.Helper()
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, reverse := range []bool{false, true} {
		h := &Handoff{Old: map[string]string{}, New: map[string]string{}, Targets: map[string][]string{}}
		if err := p.pauseGroups(root, "demo", "notes", h); err != nil {
			t.Fatal(err)
		}
		if !reverse {
			b := string(read(filepath.Join(root, live)))
			if strings.Contains(b, ArgoCDResourcesFinalizer) || !strings.Contains(b, pausedKey) {
				t.Fatal("unsafe pause")
			}
		}
		if err := p.transformGroups(root, "demo", "notes", reverse, h); err != nil {
			t.Fatal(err)
		}
		b := string(read(stage))
		if len(h.New)+len(h.Old) != 3 || strings.Count(b, "uses: copy") != len(h.New) || strings.Count(b, "name: demo-notes-east") != len(h.New) {
			t.Fatal(b)
		}
		if !reverse && (!strings.Contains(b, "east-api-application.yaml") || !strings.Contains(b, "east/api-application.yaml")) {
			t.Fatal(b)
		}
	}
	for _, file := range []string{live, archive} {
		var got Application
		if err := yaml.Unmarshal(read(filepath.Join(root, file)), &got); err != nil || !reflect.DeepEqual(got, app) {
			t.Fatalf("round trip failed %s %v %+v", file, err, got)
		}
	}
	app.Spec.Sources[2] = app.Spec.Sources[1]
	if _, err := splitApplication(&app); err == nil {
		t.Fatal("accepted duplicate release")
	}
}
