package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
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

func (ah *appHandler) argoLinks(ctx context.Context, base string, app *domain.App, env *domain.AppEnvironment) []argoLink {
	preview := env.EnvType == domain.AppEnvPreview
	var targets []argoClusterApp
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
		if app.Spec.IsComposed() && preview && !c.EnabledInPreview() {
			continue
		}
		if app.Spec.IsComposed() && c.Stateful {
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
				URL:        strings.TrimRight(base, "/") + "/applications/argocd/" + url.PathEscape(name),
				Components: components,
			})
		}
		if len(shared) > 0 || !app.Spec.IsComposed() {
			add(target.name, shared)
		}
		for _, c := range dedicated {
			add(target.name+"-"+c, []string{c})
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
