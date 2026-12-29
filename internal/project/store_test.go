package project

import (
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCreateAndDeleteLegacyService(t *testing.T) {
	ctx := t.Context()
	store := NewK8sStore(fake.NewSimpleClientset())
	p := &Project{APIVersion: CurrentAPIVersion, Kind: ProjectKind, Metadata: ProjectMeta{Name: "demo", Connected: true}}
	for _, name := range []string{"api", "web"} {
		p.Spec.Services = append(p.Spec.Services, Service{Name: name, Template: TemplateRef{Name: "web"}})
	}
	if err := store.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Metadata.Connected = false
	if err := store.Create(ctx, p); !apierrors.IsAlreadyExists(err) {
		t.Fatalf("expected duplicate, got %v", err)
	}
	if err := DeleteService(ctx, store, "demo", "api"); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, "demo")
	if err != nil || !got.Metadata.Connected || len(got.Spec.Services) != 1 || got.Spec.Services[0].Name != "web" {
		t.Fatalf("unexpected project %+v: %v", got, err)
	}
}
