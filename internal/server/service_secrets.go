package server

import (
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/secrets"
	"net/http"
	"regexp"
	"strings"
)

var serviceSecretKey = regexp.MustCompile("^[a-zA-Z_][a-zA-Z_0-9]*$")

func (h *secretsHandler) handleServiceSecrets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	project, name, service, env := r.PathValue("project"), r.PathValue("app"), r.PathValue("service"), r.PathValue("env")
	fail := func(status int) { writeJSON(w, status, errorResponse{Error: "Service secret operation failed"}) }
	if h.appStore == nil || h.vault == nil {
		fail(503)
		return
	}
	app, err := h.appStore.GetApp(ctx, project, name)
	if err != nil || app == nil {
		fail(404)
		return
	}
	found := false
	for _, c := range app.Spec.Components {
		if service != "" && service == c.Name {
			found = true
		}
	}
	if !found || strings.ContainsAny(project+name+service, "./") {
		fail(404)
		return
	}
	scope := secrets.GlobalScope()
	if env != "" {
		e, err := h.appStore.GetAppEnvironment(ctx, project, name, env)
		if err != nil || e == nil || e.EnvType == domain.AppEnvPreview || env == domain.ManagedValidationEnv {
			fail(404)
			return
		}
		scope = secrets.EnvScope(env)
	}
	scope.Project = project
	scope.Service = service
	const tier = secrets.TierApp
	if r.Method == "GET" {
		entries, err := h.vault.ListKeys(ctx, scope, tier, name)
		if err != nil {
			fail(503)
			return
		}
		writeJSON(w, 200, secretKeysResponseFromEntries(entries, secrets.ItemName(scope, tier, name)))
		return
	}
	if !strings.HasSuffix(r.Pattern, "/sync") {
		if r.Method == "DELETE" {
			key := r.PathValue("key")
			if !serviceSecretKey.MatchString(key) {
				fail(400)
				return
			}
			if h.vault.DeleteKey(ctx, scope, tier, name, key) != nil {
				fail(503)
				return
			}
			h.audit(r, secrets.AuditActionDelete, scope, tier, name, []string{key})
		} else {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			req, ok := h.decodeUpsertRequest(w, r)
			if !ok {
				return
			}
			for k := range req.Entries {
				if !serviceSecretKey.MatchString(k) || len(k) > 253 {
					fail(400)
					return
				}
			}
			if h.vault.Upsert(ctx, scope, tier, name, toByteMap(req.Entries)) != nil {
				fail(503)
				return
			}
			h.audit(r, secrets.AuditActionUpsert, scope, tier, name, keysOf(req.Entries))
		}
		if h.onAppSecretsChanged != nil {
			h.onAppSecretsChanged(r, scope)
		}
	}
	latest, err := h.appStore.GetApp(ctx, project, name)
	pending := err != nil || latest == nil || h.republish == nil || h.republish(ctx, latest) != nil
	writeJSON(w, 200, map[string]bool{"publishPending": pending})
}
