package server

import (
	"testing"

	"github.com/suparcloud/suparship/internal/changerequest"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestMigratedPreviewTarget(t *testing.T) {
	scope := changerequest.Scope{Project: "voiceai", App: "telephony", Component: "backend", Environment: "staging", ArgoApplication: "voiceai-telephony-staging-aks-01-scus", ValuesPath: "envs/staging/voiceai/telephony/components/backend/values.yaml"}
	path := "envs/staging/telephony/services/frontend/values.yaml"
	live := unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"project": "telephony", "sources": []any{
		map[string]any{"ref": "appvalues"},
		map[string]any{"helm": map[string]any{"releaseName": "telephony-frontend", "valueFiles": []any{"$appvalues/" + path}}},
	}}}}
	live.SetName("telephony-staging-aks-01-scus-frontend")
	live.SetLabels(map[string]string{"suparship.io/service": "frontend", "suparship.io/project": "voiceai", "suparship.io/app": "telephony", "suparship.io/env": "staging", "suparship.io/native-project": "telephony", "suparship.io/cluster": "staging-aks-01-scus"})
	resolve := func(items ...unstructured.Unstructured) (changerequest.Scope, error) {
		return migratedPreviewTarget(scope, "telephony", "frontend", items)
	}
	unconfigured := changerequest.Scope{Project: "voiceai", App: "telephony", Environment: "staging", Component: "frontend"}
	discovered, err := matchPreviewApplication(unconfigured, "telephony", "frontend", path, []unstructured.Unstructured{live})
	if err != nil || discovered.ArgoApplication != live.GetName() || discovered.ValuesPath != path {
		t.Fatalf("preview without reviews: %+v %v", discovered, err)
	}
	otherCluster := live.DeepCopy()
	otherCluster.SetName("telephony-other-frontend")
	labels := otherCluster.GetLabels()
	labels["suparship.io/cluster"] = "other"
	otherCluster.SetLabels(labels)
	if _, err = matchPreviewApplication(unconfigured, "telephony", "frontend", path, []unstructured.Unstructured{live, *otherCluster}); err == nil {
		t.Fatal("implicitly chose a cluster")
	}
	got, err := resolve(live)
	if err != nil || got.Project != "voiceai" || got.PreviewProject != "telephony" || got.Component != "frontend" || got.ValuesPath != path || got.SourcePosition != 1 || got.ArgoApplication != live.GetName() {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = resolve(live, live); err == nil {
		t.Fatal("accepted ambiguous destination")
	}
	for _, key := range []string{"cluster", "project", "app", "env", "native-project"} {
		other := live.DeepCopy()
		labels := other.GetLabels()
		labels["suparship.io/"+key] = "other"
		other.SetLabels(labels)
		if _, err = resolve(*other); err == nil {
			t.Fatalf("accepted wrong %s", key)
		}
	}
	if _, err = migratedPreviewTarget(scope, "telephony", "backend", []unstructured.Unstructured{live}); err == nil {
		t.Fatal("accepted another service")
	}
}
