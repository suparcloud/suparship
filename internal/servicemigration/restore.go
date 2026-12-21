package servicemigration

import (
	"context"
	"fmt"
	"maps"
	"reflect"

	"github.com/suparcloud/suparship/internal/project"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

const restoreGenerationAnnotation = "suparship.io/restore-generation"

type RestoreResult struct {
	Namespace  string   `json:"namespace"`
	Project    string   `json:"project"`
	Generation string   `json:"generation"`
	Created    []string `json:"created"`
	Existing   []string `json:"existing"`
}

// RestoreIsolated exercises the migration backup in a dedicated namespace.
// It creates ConfigMaps exclusively and never updates or deletes anything.
func RestoreIsolated(ctx context.Context, client kubernetes.Interface, namespace string, snapshot *Snapshot) (RestoreResult, error) {
	out := RestoreResult{Namespace: namespace, Created: []string{}, Existing: []string{}}
	if namespace == "" || namespace == project.Namespace || namespace == "default" || namespace == "kube-system" || namespace == "kube-public" || namespace == "kube-node-lease" || snapshot == nil {
		return out, fmt.Errorf("an existing isolated, non-system namespace and backup are required")
	}
	out.Project = snapshot.Plan.Project
	out.Generation = snapshot.Plan.Fingerprint
	source, err := inventoryFromConfigMaps(out.Project, snapshot.ConfigMaps)
	if err != nil {
		return out, err
	}
	if !reflect.DeepEqual(source.Plan, snapshot.Plan) || len(source.ConfigMaps) != len(snapshot.ConfigMaps) {
		return out, fmt.Errorf("backup inventory and source ConfigMaps differ")
	}
	if _, err := client.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{}); err != nil {
		return out, err
	}
	pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return out, err
	}
	if len(pods.Items) > 0 {
		return out, fmt.Errorf("isolated restore namespace contains workloads")
	}
	deployments, err := client.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return out, err
	}
	statefulsets, err := client.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return out, err
	}
	daemonsets, err := client.AppsV1().DaemonSets(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return out, err
	}
	replicasets, err := client.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return out, err
	}
	jobs, err := client.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return out, err
	}
	cronjobs, err := client.BatchV1().CronJobs(namespace).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil {
		return out, err
	}
	if len(deployments.Items)+len(statefulsets.Items)+len(daemonsets.Items)+len(replicasets.Items)+len(jobs.Items)+len(cronjobs.Items) > 0 {
		return out, fmt.Errorf("isolated restore namespace contains workload controllers")
	}
	cms := client.CoreV1().ConfigMaps(namespace)
	current, err := cms.List(ctx, metav1.ListOptions{})
	if err != nil {
		return out, err
	}
	wanted := map[string]*corev1.ConfigMap{}
	for _, cm := range source.ConfigMaps {
		if wanted[cm.Name] != nil {
			return out, fmt.Errorf("duplicate backup record")
		}
		restore := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: cm.Name, Namespace: namespace, Labels: cm.Labels, Annotations: restoreAnnotations(cm.Annotations, out.Generation)},
			Data:       cm.Data, BinaryData: cm.BinaryData, Immutable: cm.Immutable,
		}
		wanted[cm.Name] = restore
	}
	for _, cm := range current.Items {
		if cm.Name == "kube-root-ca.crt" {
			continue
		}
		want := wanted[cm.Name]
		if want == nil || !sameRestoredRecord(&cm, want) {
			return out, fmt.Errorf("restore target contains an existing unrelated or modified configmap %q", cm.Name)
		}
		out.Existing = append(out.Existing, cm.Name)
		delete(wanted, cm.Name)
	}
	for _, cm := range source.ConfigMaps {
		want := wanted[cm.Name]
		if want == nil {
			continue
		}
		if _, err := cms.Create(ctx, want, metav1.CreateOptions{}); err != nil {
			return out, fmt.Errorf("restore stopped after %d creates: %w", len(out.Created), err)
		}
		out.Created = append(out.Created, cm.Name)
	}
	// Verify the restored contents using the original resource metadata for
	// fingerprint calculation; Kubernetes assigns fresh resource identities.
	for _, cm := range source.ConfigMaps {
		actual, err := cms.Get(ctx, cm.Name, metav1.GetOptions{})
		if err != nil {
			return out, err
		}
		expected := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Labels: cm.Labels, Annotations: restoreAnnotations(cm.Annotations, out.Generation)}, Data: cm.Data, BinaryData: cm.BinaryData, Immutable: cm.Immutable}
		if !sameRestoredRecord(actual, expected) {
			return out, fmt.Errorf("restored record %q differs from backup", cm.Name)
		}
	}
	return out, nil
}

func sameRestoredRecord(a, b *corev1.ConfigMap) bool {
	return maps.Equal(a.Annotations, b.Annotations) &&
		maps.Equal(a.Labels, b.Labels) && reflect.DeepEqual(a.Data, b.Data) && reflect.DeepEqual(a.BinaryData, b.BinaryData) && reflect.DeepEqual(a.Immutable, b.Immutable)
}

func restoreAnnotations(original map[string]string, generation string) map[string]string {
	out := map[string]string{restoreGenerationAnnotation: generation}
	for k, v := range original {
		if k != restoreGenerationAnnotation {
			out[k] = v
		}
	}
	return out
}
