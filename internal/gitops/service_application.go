package gitops

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/suparcloud/suparship/internal/product"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ServiceTarget contains server-resolved physical coordinates. Imported
// releases retain their existing Helm release name and workload namespace.
type ServiceTarget struct {
	Project                                                               product.Project
	Service                                                               product.Service
	Environment, Cluster, Server, Namespace, HelmRelease                  string
	Repo, Root, ChartPath, ArgoNamespace, AppProject, KargoProject, Stage string
	ClusterOverride                                                       bool
}

type ServiceManifest struct {
	Application                               Application
	ApplicationPath, ValuesPath, OverridePath string
}

// RenderService creates no resources. Only a checked publication may include
// this manifest in a destination, including its first production deployment.
func RenderService(t ServiceTarget) (ServiceManifest, error) {
	var out ServiceManifest
	if t.Project.ID == "" || t.Service.ID == "" || t.Service.ProjectID != t.Project.ID || t.Project.Archived || !t.Service.Spec.Enabled || t.Repo == "" || t.Server == "" {
		return out, errors.New("missing or inactive service target")
	}
	for _, slug := range []string{t.Project.Slug, t.Service.Slug, t.Environment, t.Cluster, t.Namespace, t.ArgoNamespace, t.KargoProject} {
		if product.ValidateSlug(slug) != nil {
			return out, errors.New("invalid service target slug")
		}
	}
	for _, name := range []string{t.AppProject, t.Stage, t.HelmRelease, t.Project.ID, t.Service.ID} {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return out, errors.New("invalid service target identity")
		}
	}
	if !strings.HasPrefix(t.ChartPath, "charts/") || !safeMappedServicePath(t.ChartPath) || (t.Root != "" && !safeMappedServicePath(t.Root)) {
		return out, errors.New("invalid chart or Git root")
	}
	out.ApplicationPath = path.Join(t.Root, "_applications", t.Environment, t.Cluster, t.Project.Slug, t.Service.Slug+".yaml")
	out.ValuesPath = path.Join(t.Root, "envs", t.Environment, t.Project.Slug, t.Service.Slug, "values.yaml")
	files := []string{"$values/" + out.ValuesPath}
	if t.ClusterOverride {
		out.OverridePath = path.Join(t.Root, "envs", t.Environment, "_clusters", t.Cluster, t.Project.Slug, t.Service.Slug, "values.yaml")
		files = append(files, "$values/"+out.OverridePath)
	}
	ref := "suparship/" + t.Project.ID + "/" + t.Environment + "/services/" + t.Service.ID
	key := sha256.Sum256([]byte(strings.Join([]string{t.Project.ID, t.Service.ID, t.Environment, t.Cluster}, "/")))
	out.Application = Application{
		APIVersion: "argoproj.io/v1alpha1", Kind: "Application",
		Metadata: ObjectMeta{Name: fmt.Sprintf("svc-%x", key[:16]), Namespace: t.ArgoNamespace, Annotations: map[string]string{"kargo.akuity.io/authorized-stage": t.KargoProject + ":" + t.Stage, "suparship.io/service-id": t.Service.ID, "suparship.io/project-id": t.Project.ID}},
		Spec: ApplicationSpec{Project: t.AppProject, Destination: ApplicationDestination{Server: t.Server, Namespace: t.Namespace},
			Sources: []ApplicationSource{
				{RepoURL: t.Repo, TargetRevision: ref, Ref: "values"},
				{RepoURL: t.Repo, TargetRevision: ref, Path: path.Join(t.Root, t.ChartPath), Helm: &HelmSource{ReleaseName: t.HelmRelease, ValueFiles: files}},
			},
			SyncPolicy: &SyncPolicy{Automated: &AutomatedSyncPolicy{SelfHeal: true}, SyncOptions: []string{"FailOnSharedResource=true"}},
		}}
	return out, nil
}

func safeMappedServicePath(p string) bool {
	return !path.IsAbs(p) && path.Clean(p) == p && p != "." && !strings.Contains(p, "..") && !strings.ContainsAny(p, "\\\r\n")
}
