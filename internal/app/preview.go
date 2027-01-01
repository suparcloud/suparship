// Package app — preview creation pipeline.
//
// CreatePreview is the end-to-end, pure-function pipeline for provisioning a
// preview EnvironmentInstance. It mirrors the Create function for stable
// environments and is designed to be composed in the same way: the caller
// performs validation, calls CreatePreview, then persists and returns the
// result.
package app

import (
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/helmvalues"
	"github.com/suparcloud/suparship/internal/platform"
)

// PreviewRequest carries the inputs required to create a new preview
// EnvironmentInstance through the full creation pipeline.
type PreviewRequest struct {
	BaseEnv         string
	ClusterProfiles domain.RoutingProfiles
	// App is the parent app. Must not be nil.
	App *domain.App

	// PreviewName is the sanitised, validated preview identifier (e.g. "pr-42").
	// Callers must sanitise with domain.SanitizePreviewName and validate with
	// domain.ValidatePreviewName before passing the value here.
	PreviewName string

	// BuildOpts carries GitOps and ArgoCD configuration for the generated
	// ArgoCD Application manifest. RepoURL is required when the ArgoCD
	// Application should be committed to a GitOps repository; all other
	// fields have sensible defaults.
	BuildOpts gitops.BuildOptions

	// BaseDomain is the ingress DNS zone of the base env the preview clones
	// (e.g. "staging.acme.com"). It drives the preview's routing host so the
	// Instance URL matches what the chart actually renders. Empty falls back to
	// "localhost" (local/dev). Only consulted when the app exposes an HTTP route.
	BaseDomain string

	// NamespacePattern is the project's preview namespace pattern. Tokens:
	// {project}, {app}, {name}. Empty falls back to
	// domain.DefaultPreviewNamespacePattern. Validate with
	// domain.ValidatePreviewNamespacePattern before passing it here.
	NamespacePattern string

	// Secure selects https (true) vs http (false) for the generated preview
	// URL. Handlers supply it from the org's EffectiveSecureEndpoints so this
	// pipeline stays free of org I/O.
	Secure bool
}

// PreviewResult holds the pure-function outputs of CreatePreview.
type PreviewResult struct {
	// Instance is the EnvironmentInstance representing the new preview.
	// Its namespace and URL are deterministically derived from the app name
	// and preview name.
	Instance *domain.EnvironmentInstance

	// URLs contains all exposed preview routes. Instance.URL retains the first
	// route for callers that only support one link.
	URLs []string

	// ArgoApp is the generated ArgoCD Application manifest for this preview.
	// Callers that commit to a GitOps repository should serialise this to
	// YAML and write it to the gitops-output tree.
	ArgoApp *gitops.Application
}

// CreatePreview is the end-to-end preview creation pipeline. It is a pure
// function with no I/O; the caller is responsible for persistence.
//
// The project opt-out and service settings determine preview eligibility.
// A standalone chart without components represents one implicit service.
//
// Steps:
//  1. Validate that app is non-nil and previewName is non-empty.
//  2. Verify that the app has previews enabled.
//  3. Build the EnvironmentInstance with a deterministic namespace and URL
//     (via domain.GenerateNamespace / domain.GenerateURL).
//  4. Generate the ArgoCD Application manifest using
//     gitops.BuildArgoApplicationFromInstance.
//
// Returns an error when the app has previews disabled or the request is
// structurally invalid (nil app, empty preview name). All other errors are
// programming mistakes.
func CreatePreview(req PreviewRequest) (*PreviewResult, error) {
	if req.App == nil {
		return nil, fmt.Errorf("app must not be nil")
	}
	if req.PreviewName == "" {
		return nil, fmt.Errorf("preview name must not be empty")
	}

	if !req.App.Spec.CanPreview() {
		return nil, fmt.Errorf("app %q has previews disabled", req.App.Name)
	}

	ns := domain.GeneratePreviewNamespaceFromPattern(req.App.Name, req.PreviewName, req.App.ProjectName, req.NamespacePattern)

	base := req.BaseDomain
	if base == "" {
		base = "localhost"
	}
	urls := []string{}
	addRoute := func(name string, c domain.ComponentSpec) {
		values, hosts := gitops.PreviewServiceValues(req.App, c, gitops.PreviewPublishSpec{PreviewName: req.PreviewName, BaseEnv: req.BaseEnv, ClusterProfiles: req.ClusterProfiles})
		fallback := domain.GenerateURLWithDomain(name, req.PreviewName, domain.AppEnvPreview, base, req.Secure)
		// The ALB chart accepts wildcard rules, but only concrete hosts are links.
		alb, _ := values["albIngress"].(map[string]any)
		if alb["enabled"] == true {
			var pv helmvalues.PlatformValues
			if req.App.Spec.IsComposed() {
				pv = helmvalues.MapComponentPlatformValuesForEnv(req.App, c, req.PreviewName, domain.AppEnvPreview, base, ns, "", "", nil, nil, nil)
			} else {
				pv = helmvalues.MapPlatformValuesForEnv(req.App, req.PreviewName, domain.AppEnvPreview, base, ns, "", "", nil, nil, nil)
			}
			pv.PreviewName = req.PreviewName
			ctx := platform.Context{Platform: pv}
			rules, _ := alb["hosts"].([]any)
			for _, rule := range rules {
				raw, _ := rule.(string)
				host := ctx.Interpolate(raw)
				if len(validation.IsDNS1123Subdomain(host)) == 0 && !slices.Contains(hosts, host) {
					hosts = append(hosts, host)
				}
			}
		}
		if len(hosts) > 0 {
			for _, host := range hosts {
				urls = append(urls, "https://"+host)
			}
			return
		}
		// Imported worker charts can carry legacy web/external metadata.
		// Only web charts have an implicit platform route.
		chart := req.App.Spec.Template.Name
		if c.Template != nil {
			chart = c.Template.Name
		}
		ingress, _ := values["ingress"].(map[string]any)
		httpRoute, _ := values["httpRoute"].(map[string]any)
		routes, explicit := values["routes"].([]any)
		if ingress["enabled"] == true || httpRoute["enabled"] == true || len(routes) > 0 ||
			(!explicit && ingress["enabled"] != false && httpRoute["enabled"] != false &&
				(c.Type == "" || c.Type == domain.ComponentWeb) && (chart == "web" || chart == "web-service" || chart == "")) {
			urls = append(urls, fallback)
		}
	}
	if req.App.Spec.IsComposed() {
		for _, c := range req.App.Spec.PreviewComponents() {
			if c.ExposeMode == domain.ExposeExternal || c.ExposeMode == domain.ExposeInternal {
				addRoute(req.App.ComponentRouteName(c), c)
			}
		}
	} else if AppHasIngressRoute(req.App) {
		var c domain.ComponentSpec
		if len(req.App.Spec.Components) == 1 {
			c = req.App.Spec.Components[0]
		}
		addRoute(req.App.Name, c)
	}

	inst := &domain.EnvironmentInstance{
		AppName:     req.App.Name,
		ProjectName: req.App.ProjectName,
		EnvType:     domain.AppEnvPreview,
		EnvName:     req.PreviewName,
		Namespace:   ns,
		Status:      domain.AppRuntimeStatus{Phase: domain.StatusNotDeployed},
	}

	if len(urls) > 0 {
		inst.URL = urls[0]
	}

	argoApp := gitops.BuildArgoApplicationFromInstance(req.App, inst, req.BuildOpts)

	return &PreviewResult{
		Instance: inst,
		URLs:     urls,
		ArgoApp:  argoApp,
	}, nil
}
