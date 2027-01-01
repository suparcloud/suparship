package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type timelineReader struct {
	*fakeArgoAppGate
	items []unstructured.Unstructured
}

func (r *timelineReader) EnvironmentApplications(context.Context, string, string, string) ([]unstructured.Unstructured, error) {
	return r.items, nil
}

func TestPreviewTimelineObservesSelectedServices(t *testing.T) {
	ctx := t.Context()
	start := time.Now().UTC().Add(-time.Minute)
	published := start.Add(12 * time.Second)
	synced := start.Add(30 * time.Second)
	app := previewTestAppForProject(testProject)
	env := &domain.AppEnvironment{ProjectName: testProject, AppName: app.Name, EnvName: "pr-42", EnvType: domain.AppEnvPreview, PreviewLease: &domain.PreviewLease{Services: []string{"web", "worker"}, Timeline: &domain.PreviewTimeline{RequestedAt: start, PublishedAt: &published}}}
	env.Status.Phase = domain.StatusHealthy
	env.Status.Components = []domain.ComponentRuntimeStatus{{Component: "web", Phase: domain.StatusHealthy}, {Component: "worker", Phase: domain.StatusHealthy}}
	obj := func(service string, at time.Time, phase string) unstructured.Unstructured {
		item := unstructured.Unstructured{Object: map[string]any{"status": map[string]any{"sync": map[string]any{"status": "Synced"}, "operationState": map[string]any{"phase": phase, "finishedAt": at.Format(time.RFC3339Nano)}}}}
		item.SetName(app.Name + "-pr-42-" + service)
		return item
	}
	store := newMemAppStore()
	store.addApp(app)
	if err := store.SaveAppEnvironment(ctx, testProject, env); err != nil {
		t.Fatal(err)
	}
	reader := &timelineReader{items: []unstructured.Unstructured{obj("web", synced, "Succeeded"), obj("worker", start.Add(-time.Hour), "Succeeded")}}
	ah := &appHandler{appStore: store, argoAppGate: reader}
	observe := func() {
		t.Helper()
		if err := ah.observePreviewTimeline(ctx, app, env); err != nil {
			t.Fatal(err)
		}
	}
	observe()
	if previewTimeline(env).ReadyAt != nil {
		t.Fatal("accepted stale worker")
	}
	reader.items[1] = obj("worker", synced, "Failed")
	observe()
	if previewTimeline(env).FailedAt == nil {
		t.Fatal("sync failure missing")
	}
	reader.items[1] = obj("worker", synced, "Succeeded")
	observe()
	saved, err := store.GetAppEnvironment(ctx, testProject, app.Name, env.EnvName)
	if err != nil {
		t.Fatal(err)
	}
	timeline := previewTimeline(saved)
	if timeline.ReadyAt == nil || timeline.FailedAt != nil || !timeline.SyncedAt.Equal(synced) {
		t.Fatal(timeline)
	}
	event := runtimeCDObservation(app, saved).event
	slack := slackPayload(app, event, "C1")
	for _, body := range []string{githubNotification(app, event), slack["text"].(string)} {
		for _, want := range []string{"GitOps publication", "12s", "Argo CD sync", "18s", "Workloads ready", "Total deployment"} {
			if !strings.Contains(body, want) {
				t.Fatal(body)
			}
		}
	}
}

func TestPreviewRemovalCommentRetry(t *testing.T) {
	created := time.Now().UTC()
	app := &domain.App{Name: "demo", ProjectName: "org"}
	event := cdNotification{Kind: "preview-published", PreviewCreatedAt: &created, Environment: "pr-1", PullRequest: 1, URLs: []string{"https://preview.example.org"}}
	var comments []map[string]any
	var writes []string
	client := &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/user" {
			return notificationResponse(200, `{"id":42}`), nil
		}
		if r.Method == "GET" {
			data, _ := json.Marshal(comments)
			return notificationResponse(200, string(data)), nil
		}
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		writes = append(writes, r.Method)
		if r.Method == "POST" {
			comments = append(comments, map[string]any{"id": len(comments) + 1, "user": map[string]int{"id": 42}, "body": payload["body"]})
		} else {
			if !strings.HasSuffix(r.URL.Path, "/1") {
				t.Fatal(r.URL.Path)
			}
			comments[0]["body"] = payload["body"]
		}
		return notificationResponse(200, "{}"), nil
	})}
	send := func() {
		t.Helper()
		if err := upsertPreviewComment(t.Context(), client, "org/repo", "token", app, event); err != nil {
			t.Fatal(err)
		}
	}
	send()
	original := comments[0]["body"].(string)
	event.Kind = "preview-deleted"
	event.Actor = "alice"
	event.Removal = &previewRemoval{Started: created.Add(time.Hour), Finished: created.Add(time.Hour + 14*time.Second), Services: []string{"web"}}
	send()
	send()
	if fmt.Sprint(writes) != "[POST POST]" || len(comments) != 2 || comments[0]["body"] != original || !strings.Contains(original, "preview.example.org") || strings.Contains(comments[1]["body"].(string), "preview.example.org") {
		t.Fatal(writes, comments)
	}
	body := comments[1]["body"].(string)
	for _, want := range []string{"suparship-removed:", "14s", "1h0m14s", "alice", "web"} {
		if !strings.Contains(body, want) {
			t.Fatal(body)
		}
	}
}
