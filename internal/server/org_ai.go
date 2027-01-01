package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/suparcloud/suparship/internal/rbac"
	"github.com/suparcloud/suparship/internal/secrets"
)

func (h *secretsHandler) handleAI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	org, err := h.orgStore.GetOrg(ctx)
	if err != nil || org == nil {
		writeJSON(w, 500, errorResponse{Error: "Failed to load organization"})
		return
	}
	// Use the dynamic selector's strict platform methods when available.
	store := platformStore(h.vault)
	if r.Method == http.MethodGet {

		configured := false
		if org.AI != nil {
			data, err := store.LoadPlatformCredentials(ctx, org.AI.CredentialRef)
			configured = err == nil && len(data["apiKey"]) > 0
		}
		writeJSON(w, 200, map[string]any{"ai": org.AI, "configured": configured})
		return
	}
	var input struct {
		Model    string `json:"model"`
		Provider string `json:"provider"`
		APIKey   string `json:"apiKey"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&input) != nil || strings.TrimSpace(input.APIKey) == "" {
		writeJSON(w, 400, errorResponse{Error: "A provider and API key are required"})
		return
	}
	switch input.Provider {
	case "openai", "claude":
	default:
		writeJSON(w, 400, errorResponse{Error: "Unsupported AI provider"})
		return
	}
	if !assistantID.MatchString(input.Model) {
		writeJSON(w, 400, errorResponse{Error: "Enter a valid model ID"})
		return
	}
	ai := &rbac.AIConfig{Model: input.Model, Provider: input.Provider, CredentialRef: "ai-" + input.Provider}
	if err := store.SavePlatformCredentials(ctx, ai.CredentialRef, map[string][]byte{"apiKey": []byte(strings.TrimSpace(input.APIKey))}); err != nil {
		writeJSON(w, 502, errorResponse{Error: "Could not save AI credentials to the configured secrets backend"})
		return
	}
	if org.AI == nil || *org.AI != *ai {
		updated := *org
		updated.AI = ai
		if err := h.orgStore.SaveOrg(ctx, &updated); err != nil {
			writeJSON(w, 500, errorResponse{Error: "Key stored, but organization settings could not be saved"})
			return
		}
	}
	writeJSON(w, 200, map[string]any{"ai": ai, "configured": true})
}

func platformStore(v secrets.VaultStore) secrets.PlatformCredentialStore {
	if store, ok := v.(secrets.PlatformCredentialStore); ok {
		return store
	}
	return secrets.NewPlatformCredentialStore(v)
}
