package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type argoLink struct {
	Dedicated  bool     `json:"dedicated,omitempty"`
	Cluster    string   `json:"cluster"`
	Name       string   `json:"name"`
	URL        string   `json:"url"`
	Components []string `json:"components"`
}

// Links are derived from the publication targets. Never refresh or sync an Application.
func (ah *appHandler) handleArgoLinks(w http.ResponseWriter, r *http.Request) {
	ctx := withEnrichMemos(r.Context())
	base := ""
	if ah.gitopsConfigStore != nil {
		if cfg, err := ah.gitopsConfigStore.Get(ctx); err == nil {
			base = cfg.ArgoCDUIURL
		}
	}
	if base == "" && ah.argoDefaultURL != nil {
		base = ah.argoDefaultURL(ctx)
	}
	if base == "" || !gitops.ValidArgoUIURL(base) {
		writeJSON(w, http.StatusOK, []argoLink{})
		return
	}
	project, name, envName := r.PathValue("project"), r.PathValue("app"), r.PathValue("env")
	app, err := ah.appStore.GetApp(ctx, project, name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "app unavailable"})
		return
	}
	appMemoFrom(ctx).seed(project, app)
	env, err := ah.appStore.GetAppEnvironment(ctx, project, name, envName)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "environment unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, ah.argoLinks(ctx, base, app, env))
}

type environmentApplicationReader interface {
	EnvironmentApplications(context.Context, string, string, string) ([]unstructured.Unstructured, error)
}

func applicationURL(base, namespace, name string) string {
	return strings.TrimRight(base, "/") + "/applications/" + url.PathEscape(namespace) + "/" + url.PathEscape(name)
}

func liveArgoLinks(base string, app *domain.App, items []unstructured.Unstructured, previewName string) []argoLink {
	links := []argoLink{}
	for i := range items {
		obj := &items[i]
		if obj.GetDeletionTimestamp() != nil {
			continue
		}
		labels := obj.GetLabels()
		cluster := labels["suparship.io/cluster"]
		if cluster == "" {
			cluster = previewName
		}
		if cluster == "" || obj.GetNamespace() == "" {
			continue
		}
		// Stateful Applications may lack a service label. The Helm release
		// identifies their service even when the Application was renamed.
		sources, _, _ := unstructured.NestedSlice(obj.Object, "spec", "sources")
		var components []string
		for _, raw := range sources {
			source, _ := raw.(map[string]any)
			release, _, _ := unstructured.NestedString(source, "helm", "releaseName")
			if component, ok := strings.CutPrefix(release, app.Name+"-"); ok && component != "" {
				components = append(components, component)
			}
		}
		if len(components) == 0 {
			continue
		} // Platform companions have no component releases.
		dedicated := labels["suparship.io/service"] != "" || labels[gitops.NativeProjectLabel] != ""
		if len(components) == 1 {
			for _, c := range app.Spec.Components {
				if c.Name == components[0] && c.Stateful {
					dedicated = true
				}
			}
		}
		links = append(links, argoLink{Cluster: cluster, Name: obj.GetName(), Components: components, Dedicated: dedicated, URL: applicationURL(base, obj.GetNamespace(), obj.GetName())})
	}
	sort.Slice(links, func(i, j int) bool {
		if links[i].Cluster != links[j].Cluster {
			return links[i].Cluster < links[j].Cluster
		}
		return links[i].Name < links[j].Name
	})
	return links
}

func (ah *appHandler) argoLinks(ctx context.Context, base string, app *domain.App, env *domain.AppEnvironment) []argoLink {
	preview := env.EnvType == domain.AppEnvPreview
	var targets []argoClusterApp
	if reader, ok := ah.argoAppGate.(environmentApplicationReader); ok && app.Spec.IsComposed() {
		items, err := reader.EnvironmentApplications(ctx, app.ProjectName, app.Name, env.EnvName)
		if err == nil {
			previewName := ""
			if preview {
				previewName = env.EnvName
			}
			if links := liveArgoLinks(base, app, items, previewName); len(links) > 0 {
				return links
			}
		}
		if !preview && app.TargetProject != "" {
			return []argoLink{}
		}
	}
	if preview {
		targets = []argoClusterApp{{cluster: env.EnvName, name: app.Name + "-" + env.EnvName}}
	} else {
		targets = ah.argoAppNamesForEnv(ctx, app.ProjectName, app.Name, env.EnvName)
		app = domain.AppForReleaseValidation(app, env.EnvName)
	}
	components := app.Spec.Components
	if !app.Spec.IsComposed() {
		components = app.EffectiveComponents()
	}
	shared := []string{}
	var dedicated []string
	for _, c := range components {
		if app.Spec.IsComposed() && preview && (!c.EnabledInPreview() || (env.PreviewLease != nil && len(env.PreviewLease.Services) > 0 && !slices.Contains(env.PreviewLease.Services, c.Name))) {
			continue
		}
		if app.Spec.IsComposed() && (preview || c.Stateful || app.Spec.ServiceApplications) {
			dedicated = append(dedicated, c.Name)
		} else {
			shared = append(shared, c.Name)
		}
	}

	links := []argoLink{}
	for _, target := range targets {
		add := func(name string, components []string) {
			links = append(links, argoLink{
				Dedicated:  name != target.name,
				Cluster:    target.cluster,
				Name:       name,
				URL:        applicationURL(base, "argocd", name),
				Components: components,
			})
		}
		if len(shared) > 0 || !app.Spec.IsComposed() {
			name := target.name
			if !preview {
				name = gitops.ServiceAppName(name, target.cluster, app.Spec.StandaloneServiceName())
			}
			add(name, shared)
		}
		for _, c := range dedicated {
			name := target.name + "-" + c
			if !preview {
				name = gitops.ServiceAppName(target.name, target.cluster, c)
			}
			add(name, []string{c})
		}
	}
	return links
}

// Use only the configured host. Never resolve or expose a token for a link.
func (cfg *Config) argoDefaultURL(ctx context.Context) string {
	host := cfg.ArgoServer
	if cfg.ChangeReviewManager != nil {
		ref, err := cfg.ChangeReviewManager.ExportArgoAPI(ctx)
		if err == nil && ref != nil && ref.Server != "" {
			host = ref.Server
		}
	}
	if !strings.Contains(host, "://") {
		host = "https://" + host
	}
	if gitops.ValidArgoUIURL(host) {
		return host
	}
	return ""
}
