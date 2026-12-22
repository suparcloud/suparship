package kube

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
)

func TestDedicatedDeliveryRoute(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleDynamicClient(runtime.NewScheme())
	s := NewKargoStore(client)
	add := func(kind, ns, name string, annotations, labels map[string]string) {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(kargoStageGVR.GroupVersion().WithKind(kind))
		obj.SetName(name)
		obj.SetNamespace(ns)
		obj.SetAnnotations(annotations)
		obj.SetLabels(labels)
		if err := client.Tracker().Add(obj); err != nil {
			t.Fatal(err)
		}
	}
	add("Project", "", "kargo-voiceai", map[string]string{"suparship.io/delivery-routes": `{"telephony":"telephony"}`}, nil)
	if _, err := s.deliveryNamespace(ctx, "voiceai", "telephony", ""); err == nil {
		t.Fatal("accepted missing destination")
	}
	if got, err := s.deliveryNamespace(ctx, "voiceai", "sibling", ""); err != nil || got != "kargo-voiceai" {
		t.Fatalf("sibling affected by unavailable destination %q %v", got, err)
	}
	add("Project", "", "kargo-telephony", map[string]string{"suparship.io/source-application": "voiceai/telephony"}, nil)
	add("Stage", "kargo-telephony", "telephony-production", nil, map[string]string{"suparship.io/project": "voiceai", "suparship.io/app": "telephony"})
	for _, tc := range [][3]string{{"telephony", "", "kargo-telephony"}, {"", "telephony-production", "kargo-telephony"}, {"voiceai-lk-sh", "", "kargo-voiceai"}, {"", "telephony-other-staging", "kargo-voiceai"}} {
		if got, err := s.deliveryNamespace(ctx, "voiceai", tc[0], tc[1]); err != nil || got != tc[2] {
			t.Fatalf("%v got %q %v", tc, got, err)
		}
	}

	add("Project", "", "kargo-original", map[string]string{"suparship.io/delivery-routes": `{"api":"phone"}`}, nil)
	add("Project", "", "kargo-phone", map[string]string{"suparship.io/source-application": "original/api", "suparship.io/delivery-hold": "true"}, nil)
	if _, err := s.deliveryNamespace(ctx, "original", "api", ""); err == nil {
		t.Fatal("accepted held delivery")
	}
	if routes, err := s.DeliveryRoutes(ctx, "original"); err != nil || routes["api"] != "phone" {
		t.Fatal("credential provisioning blocked during hold")
	}
}
