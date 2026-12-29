package server

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/changerequest"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Resolve only temporary comparisons. Never rewrite the configured owner or
// persist a discovered deployment as an approved review destination.
func (h *changeRequestHandler) previewTarget(ctx context.Context, scope changerequest.Scope, service string) (changerequest.Scope, error) {
	if scope.Component == "" || service == "" || h.rbac.appHandler == nil {
		return scope, nil
	}
	reader, ok := h.rbac.appHandler.argoAppGate.(environmentApplicationReader)
	if !ok {
		return scope, nil
	}
	app, err := h.service.Apps.GetApp(ctx, scope.Project, scope.App)
	if err != nil {
		return scope, err
	}
	if app.TargetProject == "" || !app.Spec.IsComposed() {
		return scope, nil
	}
	items, err := reader.EnvironmentApplications(ctx, scope.Project, scope.App, scope.Environment)
	if err != nil {
		return scope, fmt.Errorf("cannot list ArgoCD Applications for %s in %s", app.TargetProject, scope.Environment)
	}
	return migratedPreviewTarget(scope, app.TargetProject, service, items)
}

func migratedPreviewTarget(scope changerequest.Scope, target, service string, items []unstructured.Unstructured) (changerequest.Scope, error) {
	if len(validation.IsDNS1123Label(service)) != 0 || len(validation.IsDNS1123Label(target)) != 0 {
		return scope, fmt.Errorf("invalid project or service")
	}
	prefix, ok := strings.CutSuffix(scope.ValuesPath, "/"+scope.Project+"/"+scope.App+"/components/"+scope.Component+"/values.yaml")
	if !ok {
		prefix, ok = strings.CutSuffix(scope.ValuesPath, "/"+scope.App+"/services/"+scope.Component+"/values.yaml")
	}
	if !ok || !strings.HasSuffix(prefix, "/"+scope.Environment) {
		return scope, fmt.Errorf("check the configured review values path for %s", scope.Environment)
	}
	path := prefix + "/" + target + "/services/" + service + "/values.yaml"
	return matchPreviewApplication(scope, target, service, path, items)
}

func matchPreviewApplication(scope changerequest.Scope, target, service, path string, items []unstructured.Unstructured) (changerequest.Scope, error) {
	var match changerequest.Scope
	for _, item := range items {
		labels := item.GetLabels()
		cluster := labels["suparship.io/cluster"]
		if item.GetDeletionTimestamp() != nil || cluster == "" || labels["suparship.io/project"] != scope.Project || labels["suparship.io/app"] != scope.App || labels["suparship.io/env"] != scope.Environment {
			continue
		}
		name := item.GetName()
		if scope.ArgoApplication != "" && name != scope.ArgoApplication && !strings.HasSuffix(scope.ArgoApplication, "-"+cluster) && !strings.HasSuffix(scope.ArgoApplication, "-"+cluster+"-"+scope.Component) {
			continue
		}
		project, _, _ := unstructured.NestedString(item.Object, "spec", "project")
		if project != scope.Project && (project != target || labels[gitops.NativeProjectLabel] != target) {
			continue
		}
		sources, _, _ := unstructured.NestedSlice(item.Object, "spec", "sources")
		for _, raw := range sources {
			src, _ := raw.(map[string]any)
			release, _, _ := unstructured.NestedString(src, "helm", "releaseName")
			if release != scope.App+"-"+service {
				continue
			}
			files, _, _ := unstructured.NestedStringSlice(src, "helm", "valueFiles")
			for _, file := range files {
				ref, filePath, found := strings.Cut(file, "/")
				if !found || !strings.HasPrefix(ref, "$") || filePath != path {
					continue
				}
				for i, source := range sources {
					m, _ := source.(map[string]any)
					if m["ref"] != ref[1:] {
						continue
					}
					if match.ArgoApplication != "" {
						return scope, fmt.Errorf("multiple ArgoCD Applications match %s in %s. Check the review target", service, scope.Environment)
					}
					match = scope
					match.Component = service
					match.ArgoApplication = name
					match.SourcePosition = i + 1
					match.ValuesPath = path
					if project != scope.Project {
						match.PreviewProject = project
					}
				}
			}
		}
	}
	if match.ArgoApplication == "" {
		if scope.ArgoApplication == "" {
			return scope, fmt.Errorf("no live ArgoCD Application references %s", path)
		}
		return scope, fmt.Errorf("no live ArgoCD Application matches %s for review target %s. Check the cluster and values path in Environments & delivery", path, scope.ArgoApplication)
	}
	return match, nil
}

// servicePreview permits a disposable comparison without creating a review
// scope, a pull request, or an apply-reviewed token. Resolve again on POST.
func (h *changeRequestHandler) servicePreview(w http.ResponseWriter, r *http.Request) {
	if !h.human(w, r) {
		return
	}
	scope := changerequest.Scope{Project: r.PathValue("project"), App: r.PathValue("app"), Environment: r.PathValue("environment"), Component: r.PathValue("service")}
	if _, configured := h.service.Config.Scope(scope.Project, scope.App, scope.Environment); configured {
		writeJSON(w, 409, errorResponse{Error: "Review settings changed. Check availability again."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	target, err := h.discoverPreview(ctx, scope)
	if err != nil {
		writeJSON(w, 409, errorResponse{Error: err.Error()})
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"scope": target, "canEdit": true, "previewOnly": true, "requests": []string{}})
		return
	}
	var draft changerequest.ComponentDraft
	if !reviewDecode(w, r, &draft) {
		return
	}
	if draft.Component != target.Component || draft.Values == nil || draft.Before == nil {
		writeJSON(w, 400, errorResponse{Error: "preview requires matching service and saved values"})
		return
	}
	h.compareServices(ctx, w, target, []changerequest.ComponentDraft{draft})
}

func (h *changeRequestHandler) discoverPreview(ctx context.Context, s changerequest.Scope) (changerequest.Scope, error) {
	unavailable := fmt.Errorf("ArgoCD preview requires a deployed service and a GitOps connection")
	ah := h.rbac.appHandler
	if ah == nil || ah.gitopsConfigStore == nil {
		return s, unavailable
	}
	reader, ok := ah.argoAppGate.(environmentApplicationReader)
	if !ok {
		return s, unavailable
	}
	for _, v := range []string{s.Project, s.App, s.Environment, s.Component} {
		if len(validation.IsDNS1123Label(v)) != 0 {
			return s, unavailable
		}
	}
	app, err := h.service.Apps.GetApp(ctx, s.Project, s.App)
	if err != nil || !app.Spec.IsComposed() || len(validation.IsDNS1123Label(app.TargetProject)) != 0 {
		return s, unavailable
	}
	enabled := false
	for _, c := range app.Spec.Components {
		if c.Name == s.Component && c.Enabled {
			enabled = true
			break
		}
	}
	if !enabled {
		return s, unavailable
	}
	env, err := h.service.Apps.GetAppEnvironment(ctx, s.Project, s.App, s.Environment)
	if err != nil || env.EnvType == domain.AppEnvPreview || s.Environment == "preview" {
		return s, unavailable
	}
	cfg, err := ah.gitopsConfigStore.Get(ctx)
	if err != nil || cfg == nil {
		return s, unavailable
	}
	prefix := strings.Trim(strings.TrimSpace(cfg.SubPath), "/")
	if strings.Contains(prefix, "..") || strings.Contains(prefix, "\\") {
		return s, unavailable
	}
	file := path.Join(prefix, "envs", s.Environment, app.TargetProject, "services", s.Component, "values.yaml")
	items, err := reader.EnvironmentApplications(ctx, s.Project, s.App, s.Environment)
	if err != nil {
		return s, fmt.Errorf("cannot list ArgoCD Applications for %s in %s", app.TargetProject, s.Environment)
	}
	return matchPreviewApplication(s, app.TargetProject, s.Component, file, items)
}
