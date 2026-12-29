package gitops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/suparcloud/suparship/internal/domain"
)

// RenderReviewValues runs the normal values writer against an isolated tree.
// It neither clones/pushes Git nor invokes the publisher's reconciliation guard.
// Seeding the current values preserves CD-managed tags exactly as direct save does.
func (p *Publisher) RenderReviewValues(ctx context.Context, app *domain.App, env AppPublishEnv, valuesPath string, current []byte) ([]byte, error) {
	clean := filepath.Clean(valuesPath)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("invalid review values path")
	}
	dir, err := os.MkdirTemp("", "suparship-review-values-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// The isolated review render has no checkout to supply its layout marker.
	target := app.TargetProject
	if target == "" {
		target = app.Name
	}
	if strings.HasPrefix(filepath.ToSlash(clean), p.relativeOutputPath("envs", env.EnvName, target, "services")+"/") {
		data, err := json.Marshal(layoutIdentity{Target: target, Scope: app.ProjectName, Name: app.Name, Standalone: !app.Spec.IsComposed()})
		if err != nil {
			return nil, err
		}
		if err = p.writeFile(p.layoutFile(dir, app.Name), data); err != nil {
			return nil, err
		}
	}
	dest := filepath.Join(dir, clean)
	if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return nil, err
	}
	seed := append(append([]byte{}, current...), []byte("\n# review-render-seed\n")...)
	if err = os.WriteFile(dest, seed, 0600); err != nil {
		return nil, err
	}
	// Disposable validation uses Helm to check chart-rendered storage. Fetch
	// those charts locally just as publication does; never apply resources.
	for _, c := range app.Spec.ComposedComponents() {
		if c.DisposableInValidation(app.Spec.CD, env.EnvName) {
			ref := c.Template
			if ref == nil {
				ref = &app.Spec.Template
			}
			if err = p.syncChart(ctx, dir, ref.Name, ref.Version); err != nil {
				return nil, err
			}
		}
	}
	if app.Spec.IsComposed() {
		err = p.publishComposedAppFiles(ctx, dir, app, []AppPublishEnv{env})
	} else {
		err = p.publishAppFiles(ctx, dir, app, []AppPublishEnv{env})
	}
	if err != nil {
		return nil, err
	}
	result, err := os.ReadFile(dest)
	if err != nil {
		return nil, err
	}
	if bytes.Equal(result, seed) {
		return nil, fmt.Errorf("configured review values path was not rendered for this environment")
	}
	return result, nil
}
