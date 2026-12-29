package kube_test

import (
	"context"
	"testing"

	"github.com/suparcloud/suparship/internal/domain"
	devfake "github.com/suparcloud/suparship/internal/fake"
	"github.com/suparcloud/suparship/internal/kube"
	"k8s.io/client-go/kubernetes/fake"
)

func TestPreviewPullRequestPersistence(t *testing.T) {
	ctx := context.Background()
	for name, store := range map[string]domain.AppStore{
		"kubernetes":  kube.NewK8sAppStore(fake.NewSimpleClientset()),
		"development": devfake.NewSeededDevRuntime(),
	} {
		t.Run(name, func(t *testing.T) {
			env := &domain.AppEnvironment{AppName: "api", EnvName: "pr-42", EnvType: domain.AppEnvPreview, PullRequest: 42}
			if err := store.SaveAppEnvironment(ctx, "demo", env); err != nil {
				t.Fatal(err)
			}
			loaded, err := store.GetAppEnvironment(ctx, "demo", "api", "pr-42")
			if err != nil || loaded.PullRequest != 42 {
				t.Fatalf("load PR = %v, error %v", loaded, err)
			}
			previews, err := store.ListAppPreviews(ctx, "demo", "api")
			if err != nil || len(previews) != 1 || previews[0].PullRequest != 42 {
				t.Fatalf("list previews = %v, error %v", previews, err)
			}
			loaded.PullRequest = 43
			if err := store.SaveAppEnvironment(ctx, "demo", loaded); err != nil {
				t.Fatal(err)
			}
			reloaded, err := store.GetAppEnvironment(ctx, "demo", "api", "pr-42")
			if err != nil || reloaded.PullRequest != 43 {
				t.Fatalf("updated PR = %v, error %v", reloaded, err)
			}
		})
	}
}
