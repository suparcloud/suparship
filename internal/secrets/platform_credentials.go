package secrets

import (
	"context"
	"encoding/json"
	"fmt"
)

// PlatformCredentialStore is the narrow value-returning interface used by
// control-plane integrations. It is deliberately separate from the value-blind
// VaultStore exposed to application-secret handlers.
type PlatformCredentialStore interface {
	SavePlatformCredentials(context.Context, string, map[string][]byte) error
	LoadPlatformCredentials(context.Context, string) (map[string][]byte, error)
}

type platformCredentialStore struct{ store VaultStore }

// NewPlatformCredentialStore adapts a concrete backend. Dynamic selectors must
// resolve their selected backend without fallback before constructing this.
func NewPlatformCredentialStore(store VaultStore) PlatformCredentialStore {
	return &platformCredentialStore{store: store}
}

func (s *platformCredentialStore) SavePlatformCredentials(ctx context.Context, name string, data map[string][]byte) error {
	if s.store == nil {
		return fmt.Errorf("platform credentials backend is not configured")
	}
	// One concealed field makes replacement atomic at the item level despite
	// VaultStore.Upsert's merge semantics (e.g. omitting a session token clears it).
	raw, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode platform credentials: %w", err)
	}
	return s.store.Upsert(ctx, GlobalScope(), TierPlatform, name, map[string][]byte{"credentials": raw})
}

func (s *platformCredentialStore) LoadPlatformCredentials(ctx context.Context, name string) (map[string][]byte, error) {
	exporter, ok := s.store.(ItemExporter)
	if !ok {
		return nil, fmt.Errorf("platform credentials backend does not support credential reads")
	}
	item, err := exporter.ExportItem(ctx, GlobalScope(), TierPlatform, name)
	if err != nil {
		return nil, err
	}
	if len(item["credentials"]) == 0 {
		return nil, fmt.Errorf("platform credential item %q not found", name)
	}
	var data map[string][]byte
	if err := json.Unmarshal(item["credentials"], &data); err != nil {
		return nil, fmt.Errorf("invalid platform credential item %q", name)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("platform credential item %q is empty", name)
	}
	return data, nil
}
