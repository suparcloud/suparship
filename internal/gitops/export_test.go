package gitops

import (
	"context"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
)

// SyncChartForTest exposes syncChart's local-disk + cluster-bundle resolution
// to white-box tests that don't want to spin up a real git clone.
func (p *Publisher) SyncChartForTest(ctx context.Context, repoDir, templateName, version string) error {
	return p.syncChart(ctx, repoDir, templateName, version)
}

// RemoveAppEnvFilesForTest exposes removeAppEnvFiles for white-box unit testing.
func (p *Publisher) RemoveAppEnvFilesForTest(repoDir, projectName, appName, envName string) (bool, error) {
	return p.removeAppEnvFiles(repoDir, projectName, appName, envName)
}

// CleanupKargoCRsForTest exposes cleanupKargoCRs for white-box unit testing.
func (p *Publisher) CleanupKargoCRsForTest(repoDir string, app *domain.App) error {
	return p.cleanupKargoCRs(repoDir, app)
}

// PublishKargoCRsForTest exposes publishKargoCRs for white-box unit testing.
// It writes Kargo Namespace, Warehouse, and Stage files into repoDir/gitops-output/_infra/kargo/
// without any git operations so tests can assert on the generated YAML without
// needing a real git repository.
func (p *Publisher) PublishKargoCRsForTest(repoDir string, app *domain.App, envs []AppPublishEnv) error {
	return p.publishKargoCRs(repoDir, app, envs)
}

// PublishAppFilesForTest exposes the per-env file writing loop of PublishApp
// for white-box unit testing without git operations.
func (p *Publisher) PublishAppFilesForTest(repoDir string, app *domain.App, envs []AppPublishEnv) error {
	return p.publishAppFiles(context.Background(), repoDir, app, envs)
}

// WriteComposedAppTreeForTest exposes writeComposedAppTree — the composed-app
// rendering path (per-component values + rendered multi-source Application +
// per-env App-of-Apps) — to white-box tests without git operations.
func (p *Publisher) WriteComposedAppTreeForTest(ctx context.Context, repoDir string, app *domain.App, envs []AppPublishEnv) error {
	return p.writeComposedAppTree(ctx, repoDir, app, envs)
}

// PublishComposedAppEnvForTest exposes publishComposedAppEnv — the composed
// promote path that materializes a single env's tree — to tests, without git.
func (p *Publisher) PublishComposedAppEnvForTest(ctx context.Context, repoDir string, app *domain.App, env AppPublishEnv) error {
	return p.publishComposedAppEnv(ctx, repoDir, app, env)
}

// PublishEnvFilesForTest exposes the per-env routing writer (composed vs
// single-source) behind PublishAppEnv and the batched focus-env loops (the pin /
// unpin / batch-publish path), for white-box tests without git.
func (p *Publisher) PublishEnvFilesForTest(ctx context.Context, repoDir string, app *domain.App, env AppPublishEnv) error {
	return p.publishEnvFiles(ctx, repoDir, app, env)
}

// UnpublishAppFilesForTest exposes UnpublishApp's file-removal (including preview
// trees across all open preview names) to white-box tests, without git.
func (p *Publisher) UnpublishAppFilesForTest(repoDir, projectName, appName string) (bool, error) {
	return p.unpublishAppFiles(context.Background(), repoDir, projectName, appName)
}

// CollectComponentImagesForTest exposes collectComponentImages — the composed
// per-component Kargo image resolver — to white-box tests.
func CollectComponentImagesForTest(app *domain.App, resolved map[string][]KargoImage) []KargoImage {
	return collectComponentImages(app, resolved)
}

// WriteAppTreeForTest exposes writeAppTree — the mode-branching entry that picks
// single vs composed and prunes the stale-mode tree on a transition — to tests.
func (p *Publisher) WriteAppTreeForTest(ctx context.Context, repoDir string, app *domain.App, envs []AppPublishEnv) error {
	return p.writeAppTree(ctx, repoDir, app, envs)
}

// PublishAppEnvForTest exposes PublishAppEnv's inner publishAppFiles call for
// white-box unit testing without git operations.
func (p *Publisher) PublishAppEnvForTest(repoDir string, app *domain.App, env AppPublishEnv) error {
	return p.publishAppFiles(context.Background(), repoDir, app, []AppPublishEnv{env})
}

// PublishPreviewForTest exposes PublishPreview's inner file generation for
// white-box unit testing without git operations. Dispatches composed vs
// single-source, mirroring PublishPreview.
func (p *Publisher) PublishPreviewForTest(repoDir string, app *domain.App, preview PreviewPublishSpec) error {
	return p.publishOnePreview(context.Background(), repoDir, app, preview)
}

// DeletePreviewForTest exposes DeletePreview's inner file removal for white-box
// unit testing without git operations. Returns whether anything was removed.
func (p *Publisher) DeletePreviewForTest(repoDir, projectName, previewName, appName, baseEnv string) (bool, error) {
	return p.deletePreviewFiles(repoDir, projectName, previewName, appName, baseEnv)
}

// FirstDeployEnvsForTest exposes firstDeployEnvs for unit testing.
func FirstDeployEnvsForTest(envs []AppPublishEnv) []AppPublishEnv {
	return firstDeployEnvs(envs)
}

// EnabledDeployEnvsForTest exposes enabledDeployEnvs for unit testing.
func EnabledDeployEnvsForTest(app *domain.App, envs []AppPublishEnv) []AppPublishEnv {
	return enabledDeployEnvs(app, envs)
}

// ChartVersionDirForTest / ChartPathForTest expose the version-scoped chart
// path helpers to white-box tests.
func ChartVersionDirForTest(version string) string     { return chartVersionDir(version) }
func ChartPathForTest(template, version string) string { return chartPathFor(template, version) }

func (p *Publisher) InventoryForTest(t *testing.T, repo string) {
	t.Helper()
	ctx := context.Background()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}} {
		if err := p.git(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.updateInventory(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if err := p.git(ctx, repo, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-qm", "publish"); err != nil {
		t.Fatal(err)
	}
}

func (p *Publisher) WriteForTest(path string, data []byte) error { return p.writeFile(path, data) }
