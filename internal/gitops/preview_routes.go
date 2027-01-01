package gitops

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
)

// PreviewServiceValues resolves only preview overrides. Stable routes must never
// be automatically attached to a shared listener. The API uses the same hosts
// for the links stored on the preview.
func PreviewServiceValues(app *domain.App, c domain.ComponentSpec, spec PreviewPublishSpec) (map[string]any, []string) {
	var values map[string]any
	for _, layer := range app.PreviewLayers(c, spec.BaseEnv) {
		values = deepMerge(values, deepCopyMap(layer.Values))
	}
	routes, _ := values["routes"].([]any)
	var hosts []string
	for _, raw := range routes {
		route, _ := raw.(map[string]any)
		tier, _ := route["name"].(string)
		if (tier != "internal" && tier != "external") || route["host"] != "((platform.routingHost))" {
			continue
		}
		profile := spec.ClusterProfiles[tier]
		if profile.BaseDomain == "" {
			continue
		}
		gateway, _ := route["gateway"].(map[string]any)
		if _, explicit := route["gateway"]; !explicit && profile.Gateway != nil && profile.Gateway.Name != "" && profile.Gateway.Namespace != "" {
			ref := profile.Gateway
			gateway = map[string]any{"create": false, "name": ref.Name, "namespace": ref.Namespace, "sectionName": ref.SectionName}
			route["gateway"] = gateway
		}
		if gateway["create"] != false {
			continue
		}
		// A wildcard certificate covers one DNS label below its routing zone.
		service := app.Name
		if app.Spec.IsComposed() {
			service = app.ComponentRouteName(c)
		}
		label := spec.PreviewName + "-" + service
		if len(label) > 63 {
			sum := sha256.Sum256([]byte(label))
			label = fmt.Sprintf("%.50s-%x", label, sum[:6])
		}
		host := label + "." + strings.TrimSuffix(profile.BaseDomain, ".")
		route["host"] = host
		hosts = append(hosts, host)
	}
	return values, hosts
}
