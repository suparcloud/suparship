package servicemigration

import (
	"context"
	"errors"

	"github.com/suparcloud/suparship/internal/project"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// ImportedCatalog reads only non-secret identity metadata. Callers executing
// promotions must use LoadShadow to revalidate the complete source inventory.
func ImportedCatalog(ctx context.Context, client dynamic.Interface, name string) (*Plan, error) {
	if client == nil {
		return nil, nil
	}
	cm, err := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(project.Namespace).Get(ctx, recordName(name), metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var typed core.ConfigMap
	if err = runtime.DefaultUnstructuredConverter.FromUnstructured(cm.Object, &typed); err != nil {
		return nil, err
	}
	record, err := parseRecord(&typed)
	if err != nil {
		return nil, err
	}
	if typed.Immutable == nil || !*typed.Immutable || record.State != "shadow" || record.Plan.Project != name || record.Generation == "" {
		return nil, errors.New("invalid imported project")
	}
	if record.Plan.MappingGeneration != "" {
		current, err := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}).Namespace(project.Namespace).Get(ctx, ProjectMappingsConfigMap, metav1.GetOptions{})
		if err != nil {
			return nil, errors.New("imported logical project mapping is unavailable")
		}
		var mapped core.ConfigMap
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(current.Object, &mapped); err != nil {
			return nil, err
		}
		plan, err := parseProjectMappings(&mapped)
		if err != nil || plan.Generation != record.Plan.MappingGeneration {
			return nil, errors.New("imported logical project mapping changed")
		}
		found := false
		for _, m := range plan.Mappings {
			if m.Name == name && m.SourceProject == record.Plan.SourceProject && m.SourceApp == record.Plan.SourceApp {
				found = true
			}
		}
		if !found {
			return nil, errors.New("imported logical project mapping changed")
		}
	}
	return &record.Plan, nil
}
