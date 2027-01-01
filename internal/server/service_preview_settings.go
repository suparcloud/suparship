package server

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"

	"github.com/suparcloud/suparship/internal/audit"
	"github.com/suparcloud/suparship/internal/domain"
)

// Save only future preview eligibility. No stable or preview publication is
// needed and existing leases keep their original membership.
func (ah *appHandler) handleServicePreviewSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Enabled == nil {
		writeJSON(w, 400, errorResponse{Error: "enabled must be a boolean"})
		return
	}
	ctx := r.Context()
	project, name := r.PathValue("project"), r.PathValue("app")
	app, err := ah.appStore.GetApp(ctx, project, name)
	if err != nil {
		writeJSON(w, 404, errorResponse{Error: "project unavailable"})
		return
	}
	next := *app
	if !setPreviewEligibility(&next.Spec, r.PathValue("sourceComponent"), *req.Enabled) {
		writeJSON(w, 409, errorResponse{Error: "service changed, reload the project"})
		return
	}
	if err := ah.appStore.SaveApp(ctx, project, &next); err != nil {
		writeJSON(w, 409, errorResponse{Error: "could not save preview settings, reload the project"})
		return
	}
	recordAudit(ctx, ah.auditor, "service.preview-settings", project, name, audit.ResultSuccess, map[string]string{"service": r.PathValue("serviceID")})
	writeJSON(w, 200, req)
}

func setPreviewEligibility(spec *domain.AppSpec, source string, enabled bool) bool {
	if source == "" && !spec.IsComposed() {
		if len(spec.Components) == 0 {
			// Without an explicit service record, the legacy flag is the only setting.
			spec.PreviewsEnabled = enabled
			return true
		}
		source = spec.Components[0].Name
	}
	i := slices.IndexFunc(spec.Components, func(c domain.ComponentSpec) bool { return c.Name == source })
	if i < 0 || spec.Components[i].IsPVC() {
		return false
	}
	spec.Components = slices.Clone(spec.Components)
	if !spec.PreviewsEnabled && enabled {
		// Migrate a disabled project on its first opt-in. Default-on siblings
		// must not become eligible as a side effect of lifting the old gate.
		for j := range spec.Components {
			spec.Components[j].PreviewEnabled = new(bool)
		}
		spec.PreviewsEnabled = true
	}
	spec.Components[i].PreviewEnabled = &enabled
	return true
}
