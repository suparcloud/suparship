package gitops

import (
	"github.com/suparcloud/suparship/internal/product"
	"testing"
)

func TestIndependentApplication(t *testing.T) {
	target := ServiceTarget{Project: product.Project{ID: "p", Slug: "shipnotes"}, Service: product.Service{ProjectID: "p", ID: "s", Slug: "api", Spec: product.ServiceSpec{Enabled: true}}, Environment: "staging", Cluster: "east", Namespace: "shipnotes-staging", Server: "https://example.org", HelmRelease: "shipnotes-api", Repo: "https://example.org/git", ChartPath: "charts/web/1", ArgoNamespace: "argocd", AppProject: "shipnotes", KargoProject: "kargo-p", Stage: "staging", ClusterOverride: true}
	a, err := RenderService(target)
	if err != nil {
		t.Fatal(err)
	}
	sources := a.Application.Spec.Sources
	if len(sources) != 2 || sources[0].TargetRevision != "suparship/p/staging/services/s" || sources[1].TargetRevision != sources[0].TargetRevision || sources[1].Helm.ValueFiles[0] != "$values/envs/staging/shipnotes/api/values.yaml" || len(sources[1].Helm.ValueFiles) != 2 {
		t.Fatal(a)
	}
	target.Cluster = "west"
	b, err := RenderService(target)
	if err != nil || b.Application.Metadata.Name == a.Application.Metadata.Name || b.ValuesPath != a.ValuesPath || b.OverridePath == a.OverridePath {
		t.Fatal(b, err)
	}
	target.Service.ProjectID = "foreign"
	if _, err := RenderService(target); err == nil {
		t.Fatal("foreign member allowed")
	}
}
