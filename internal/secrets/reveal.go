package secrets

import (
	"context"
	"errors"
)

// ValueReader exposes one key to the explicitly authorized reveal handler.
// Listing APIs remain value-blind.
type ValueReader interface {
	ReadValue(context.Context, Scope, Tier, string, string) ([]byte, bool, error)
}

func ReadValue(ctx context.Context, store VaultStore, scope Scope, tier Tier, app, key string) ([]byte, bool, error) {
	if reader, ok := store.(ValueReader); ok {
		return reader.ReadValue(ctx, scope, tier, app, key)
	}
	exporter, ok := store.(ItemExporter)
	if !ok {
		return nil, false, errors.New("secret backend does not support reveal")
	}
	entries, err := exporter.ExportItem(ctx, scope, tier, app)
	if err != nil {
		return nil, false, err
	}
	value, found := entries[key]
	return value, found, nil
}
