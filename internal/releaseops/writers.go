package releaseops

import (
	"context"
	"fmt"
	"slices"

	"github.com/suparcloud/suparship/internal/gitops"
	"github.com/suparcloud/suparship/internal/projectrelease"
	"github.com/suparcloud/suparship/internal/servicemigration"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

func physicalProject(plan servicemigration.Plan) string {
	if plan.SourceProject != "" {
		return plan.SourceProject
	}
	return plan.Project
}

func kargoResource(client dynamic.Interface, namespace, name string) dynamic.ResourceInterface {
	return client.Resource(schema.GroupVersionResource{Group: "kargo.akuity.io", Version: "v1alpha1", Resource: name}).Namespace(namespace)
}

// Require retirement of all legacy delivery stages for the adopted target.
// A removed Stage can still have pending Promotions with embedded steps.
func (a Approval) checkWriters(ctx context.Context, client dynamic.Interface, plan servicemigration.Plan) error {
	physicalNS := gitops.KargoNamespaceForProject(physicalProject(plan))
	logicalNS := gitops.KargoNamespaceForProject(plan.Project)
	legacy := map[string]bool{}
	for _, service := range servicemigration.DeliveryCatalog(plan) {
		if (service.Stateful && !slices.Contains(a.Destination.Retained, service.ID)) || len(a.Destination.Bindings[service.ID]) == 0 {
			return fmt.Errorf("unsupported or incomplete bindings for service %s", service.ID)
		}
		legacy[gitops.KargoStageName(service.App, a.Environment)] = true
	}
	for name := range legacy {
		_, err := kargoResource(client, physicalNS, "stages").Get(ctx, name, metav1.GetOptions{})
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("cannot confirm retirement of stage %s/%s", physicalNS, name)
		}
	}
	namespaces := []string{physicalNS}
	if logicalNS != physicalNS {
		namespaces = append(namespaces, logicalNS)
	}
	for _, ns := range namespaces {
		list, err := kargoResource(client, ns, "promotions").List(ctx, metav1.ListOptions{})
		if err != nil {
			return err
		}
		for _, item := range list.Items {
			stage, _, _ := unstructured.NestedString(item.Object, "spec", "stage")
			if !(ns == physicalNS && legacy[stage]) && !(ns == logicalNS && stage == a.Stage) {
				continue
			}
			if ns == logicalNS && stage == a.Stage && a.ownsPromotionName(item.GetName()) {
				continue
			}
			phase, _, _ := unstructured.NestedString(item.Object, "status", "phase")
			if !terminal(phase) {
				return fmt.Errorf("competing promotion %s/%s is still active", ns, item.GetName())
			}
		}
	}
	return nil
}

// checkMappedArgoTargets requires the mapped project's Stage to name only
// existing Applications for its adopted physical workloads. Kargo checks its
// authorization at sync time; check it before the Git write as well.
func (a Approval) checkMappedArgoTargets(ctx context.Context, client dynamic.Interface, plan servicemigration.Plan) error {
	logicalNS := gitops.KargoNamespaceForProject(plan.Project)
	stage, err := kargoResource(client, logicalNS, "stages").Get(ctx, a.Stage, metav1.GetOptions{})
	if err != nil {
		return err
	}
	steps, _, _ := unstructured.NestedSlice(stage.Object, "spec", "promotionTemplate", "spec", "steps")
	if len(steps) != 2 {
		return fmt.Errorf("mapped release stage must publish and reconcile explicit Applications")
	}
	sync, ok := steps[1].(map[string]any)
	if !ok || sync["uses"] != "argocd-update" {
		return fmt.Errorf("mapped release stage has no Argo CD reconciliation")
	}
	apps, _, _ := unstructured.NestedSlice(sync, "config", "apps")
	if len(apps) == 0 {
		return fmt.Errorf("mapped release stage has no explicit Applications")
	}
	expected := map[string]bool{}
	bindings := map[string]string{}
	split, shared := false, false
	for _, service := range servicemigration.DeliveryCatalog(plan) {
		expected[service.App] = true
		for _, b := range a.Destination.Bindings[service.ID] {
			bindings["$appvalues/"+b.Path] = service.App + "/" + service.Component
		}
	}
	argo := schema.GroupVersionResource{Group: "argoproj.io", Version: "v1alpha1", Resource: "applications"}
	seen := map[string]bool{}
	observed := map[string]bool{}
	defaultBranch := ""
	for _, target := range apps {
		ref, ok := target.(map[string]any)
		if !ok {
			return fmt.Errorf("invalid mapped Application reference")
		}
		name, _ := ref["name"].(string)
		namespace, _ := ref["namespace"].(string)
		if name == "" || namespace == "" || seen[namespace+"/"+name] {
			return fmt.Errorf("invalid or duplicate mapped Application reference")
		}
		seen[namespace+"/"+name] = true
		updates, _, _ := unstructured.NestedSlice(ref, "sources")
		if len(updates) != 1 {
			return fmt.Errorf("mapped release Application %s/%s requires one matching Git source update", namespace, name)
		}
		update, ok := updates[0].(map[string]any)
		if !ok || update["repoURL"] != a.Destination.Repo || update["desiredRevision"] != "${{ outputs['publish-release'].commit }}" {
			return fmt.Errorf("mapped release Application %s/%s must check the published commit", namespace, name)
		}
		for key, value := range update {
			switch key {
			case "repoURL", "desiredRevision":
			case "updateTargetRevision":
				if value != false {
					return fmt.Errorf("mapped release cannot change an Application source revision")
				}
			default:
				return fmt.Errorf("mapped release cannot mutate an Application source")
			}
		}
		app, err := client.Resource(argo).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		labels := app.GetLabels()
		physicalApp := labels["suparship.io/app"]
		project, _, _ := unstructured.NestedString(app.Object, "spec", "project")
		expectedProject := physicalProject(plan)
		if native := labels[gitops.NativeProjectLabel]; native != "" {
			if native != plan.Project || name != native+"-"+labels["suparship.io/cluster"]+"-"+labels["suparship.io/service"] {
				return fmt.Errorf("unexpected native release target %s", name)
			}
			expectedProject = native
		}
		if project != expectedProject || labels["suparship.io/project"] != physicalProject(plan) ||
			!expected[physicalApp] || labels["suparship.io/env"] != a.Environment ||
			app.GetAnnotations()["kargo.akuity.io/authorized-stage"] != logicalNS+":"+a.Stage {
			return fmt.Errorf("Application %s/%s is outside mapped release authority", namespace, name)
		}
		source, single, _ := unstructured.NestedMap(app.Object, "spec", "source")
		sources, multiple, _ := unstructured.NestedSlice(app.Object, "spec", "sources")
		if single == multiple {
			return fmt.Errorf("Application %s/%s has ambiguous sources", namespace, name)
		}
		if single {
			sources = []any{source}
		}
		if service := labels["suparship.io/service"]; service != "" {
			split = true
			if len(sources) != 2 {
				return fmt.Errorf("unexpected service sources for %s", name)
			}
			src, _ := sources[1].(map[string]any)
			paths, _, _ := unstructured.NestedStringSlice(src, "helm", "valueFiles")
			if len(paths) != 1 || bindings[paths[0]] != physicalApp+"/"+service {
				return fmt.Errorf("unexpected service values for %s", name)
			}
			delete(bindings, paths[0])
		} else {
			shared = true
		}
		matched := 0
		for _, raw := range sources {
			src, ok := raw.(map[string]any)
			if !ok || src["repoURL"] != a.Destination.Repo {
				continue
			}
			revision, _ := src["targetRevision"].(string)
			if revision == "HEAD" {
				if defaultBranch == "" {
					defaultBranch, err = projectrelease.RemoteDefaultBranch(ctx, a.Destination.Repo)
					if err != nil {
						return err
					}
				}
				revision = defaultBranch
			}
			if revision != a.Destination.Branch && revision != "refs/heads/"+a.Destination.Branch {
				return fmt.Errorf("Application %s/%s tracks an unexpected Git revision", namespace, name)
			}
			matched++
		}
		if matched == 0 {
			return fmt.Errorf("Application %s/%s does not bind destination Git sources", namespace, name)
		}
		observed[physicalApp] = true
	}
	if split && (shared || len(bindings) > 0) {
		return fmt.Errorf("incomplete service Application coverage")
	}
	for app := range expected {
		if !observed[app] {
			return fmt.Errorf("mapped service workload %s has no release Application", app)
		}
	}
	return nil
}
