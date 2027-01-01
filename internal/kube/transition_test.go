package kube

import (
	"encoding/json"
	"github.com/suparcloud/suparship/internal/domain"
	"github.com/suparcloud/suparship/internal/project"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	"reflect"
	"testing"
)

func TestTransitionPreservesCurrentProjection(t *testing.T) {
	ctx := t.Context()
	client := fake.NewSimpleClientset(&core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: project.Namespace, Name: appConfigMapName("demo", "notes"), ResourceVersion: "7", Labels: map[string]string{"suparship.io/project": "demo", "suparship.io/app": "notes"}}, Data: map[string]string{appConfigMapKey: `{"name":"notes","projectName":"demo","spec":{"components":[{"name":"api","enabled":true,"values":{"flag":false,"count":0,"empty":""}},{"name":"db","enabled":true}],"secretRefs":[{"name":"db","secretRef":"shared.password"}],"environmentDefaults":{"staging":{"clusterOverrides":{"east":{"componentValues":{"api":{"replicaCount":3}}}}}}}}`}})
	store := NewK8sAppStore(client)
	move := func(action string) {
		t.Helper()
		if _, err := store.Transition(ctx, "demo", "notes", action, "7", "snapshot"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Transition(ctx, "demo", "notes", "stage", "6", "snapshot"); err == nil {
		t.Fatal("accepted stale review")
	}
	move("stage")
	if store.CheckWriter(WorkspaceWrite(ctx), "demo", "notes") == nil {
		t.Fatal("stage must freeze writes")
	}
	if _, err := store.Transition(ctx, "demo", "notes", "activate", "7", "drift"); err == nil {
		t.Fatal("dependency drift accepted")
	}
	move("activate")
	workspace := WorkspaceWrite(ctx)
	stable := &domain.AppEnvironment{AppName: "notes", EnvName: "staging", EnvType: domain.AppEnvStaging}
	if err := store.SaveAppEnvironment(workspace, "demo", stable); err != nil {
		t.Fatal(err)
	}
	preview := &domain.AppEnvironment{AppName: "notes", EnvName: "pr-42", EnvType: domain.AppEnvPreview, BaseEnv: "staging"}
	for _, tag := range []string{"first", "second"} {
		preview.Release = &domain.AppReleaseRef{Tag: tag}
		if err := store.SaveAppEnvironment(workspace, "demo", preview); err != nil {
			t.Fatal(err)
		}
	}
	if store.DeleteAppEnvironment(ctx, "demo", "notes", "pr-42") == nil || store.DeleteAppEnvironment(workspace, "demo", "notes", "staging") == nil {
		t.Fatal("ownership guard bypassed")
	}
	if err := store.DeleteAppEnvironment(workspace, "demo", "notes", "pr-42"); err != nil {
		t.Fatal(err)
	}
	if items, err := store.ListAppPreviews(workspace, "demo", "notes"); err != nil || len(items) != 0 {
		t.Fatalf("after deletion: %v %v", items, err)
	}
	preview.EnvName = "staging"
	if store.SaveAppEnvironment(workspace, "demo", preview) == nil {
		t.Fatal("overwrote stable environment")
	}

	load := func() *domain.App {
		a, err := store.GetApp(ctx, "demo", "notes")
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := load()
	if store.SaveApp(ctx, "demo", a) == nil || store.DeleteApp(ctx, "demo", "notes") == nil {
		t.Fatal("Classic write escaped fence")
	}
	a.Spec.Components[0].Values["count"] = 4
	if err := store.SaveApp(TrackPublication(WorkspaceWrite(ctx), "7"), "demo", a); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Transition(ctx, "demo", "notes", "rollback", "7", "snapshot"); err == nil {
		t.Fatal("allowed rollback during publication")
	}
	if err := store.FinishPublication(ctx, "demo", "notes", "7"); err != nil {
		t.Fatal(err)
	}
	move("rollback")
	a = load()
	values := a.Spec.Components[0].Values
	if values["count"] != float64(4) || values["flag"] != false || values["empty"] != "" || a.Spec.SecretRefs[0].SecretRef != "shared.password" || a.Spec.EnvironmentDefaults["staging"].ClusterOverrides["east"].ComponentValues["api"]["replicaCount"] != float64(3) {
		t.Fatal("projection lost configuration")
	}
	if err := store.SaveApp(ctx, "demo", a); err != nil {
		t.Fatal(err)
	}
	move("stage")
	move("activate")
	cms := client.CoreV1().ConfigMaps(project.Namespace)
	cm, _ := cms.Get(ctx, appConfigMapName("demo", "notes"), metav1.GetOptions{})
	cm.Data[nativeKey] = "{}"
	if _, err := cms.Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Transition(ctx, "demo", "notes", "rollback", "7", "snapshot"); err == nil {
		t.Fatal("rolled back corrupt data")
	}
}

func TestStandaloneTransition(t *testing.T) {
	raw := `{"name":"notes","projectName":"demo","spec":{"values":{"flag":false},"envConfig":{"secretRefs":[{"provider":"1password","name":"private","key":"field","envKey":"TOKEN"}]},"rawValues":{"count":0}}}`
	p, err := splitProject(raw, "demo", "notes")
	if err != nil || !p.Standalone || len(p.Order) != 1 {
		t.Fatalf("standalone conversion: %v", err)
	}
	projected, err := p.project()
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal([]byte(raw), &a) != nil || json.Unmarshal([]byte(projected), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("standalone projection lost secret reference or override")
	}
}

func TestLayoutTransferLease(t *testing.T) {
	ctx := t.Context()
	cm := &core.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: project.Namespace, Name: appConfigMapName("demo", "notes"), ResourceVersion: "7", Labels: map[string]string{"suparship.io/project": "demo", "suparship.io/app": "notes"}}, Data: map[string]string{appConfigMapKey: `{"name":"notes","projectName":"demo","spec":{"components":[{"name":"api"}]}}`}}
	store := NewK8sAppStore(fake.NewSimpleClientset(cm))
	first, cancel := LayoutTransfer(ctx)
	defer cancel()
	second, stop := LayoutTransfer(ctx)
	defer stop()
	if _, err := store.Transition(first, "demo", "notes", "stage", "7", "deps"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Transition(second, "demo", "notes", "freeze", "7", "deps"); err == nil {
		t.Fatal("second replica took active lease")
	}
	if _, err := store.Transition(first, "demo", "notes", "activate", "7", "deps"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Transition(ctx, "demo", "notes", "rollback", "7", "deps"); err == nil {
		t.Fatal("bypassed Git rollback")
	}
	for _, action := range []string{"freeze", "rollback"} {
		if _, err := store.Transition(second, "demo", "notes", action, "7", "deps"); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.CheckWriter(ctx, "demo", "notes"); err != nil {
		t.Fatal(err)
	}
}
