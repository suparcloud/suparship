package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/suparcloud/suparship/internal/domain"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
)

type resourceTotals struct {
	CPU    int64 `json:"cpuMilli"`
	Memory int64 `json:"memoryBytes"`
}
type clusterResources struct {
	Interval int64           `json:"interval,omitempty"`
	Window   string          `json:"window,omitempty"`
	Restarts *int64          `json:"restarts,omitempty"`
	History  []resourcePoint `json:"history,omitempty"`
	Source   string          `json:"source,omitempty"`
	Cluster  string          `json:"cluster"`
	Pods     int             `json:"pods"`
	Requests *resourceTotals `json:"requests,omitempty"`
	Usage    *resourceTotals `json:"usage,omitempty"`
}

func (ah *appHandler) serviceResources(w http.ResponseWriter, r *http.Request) {
	project, name := r.PathValue("project"), r.PathValue("app")
	environment, component := r.URL.Query().Get("environment"), r.URL.Query().Get("component")
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	app, err := ah.appStore.GetApp(ctx, project, name)
	if err != nil || app == nil {
		writeJSON(w, 404, errorResponse{Error: "Project not found"})
		return
	}
	instance := name
	if component != "" {
		instance = app.InstanceForComponent(component)
	}
	if instance == "" || (component == "" && len(app.Spec.Components) > 0) {
		writeJSON(w, 404, errorResponse{Error: "Service not found"})
		return
	}
	env, err := ah.appStore.GetAppEnvironment(ctx, project, name, environment)
	if err != nil || env == nil || env.Namespace == "" {
		writeJSON(w, 404, errorResponse{Error: "Environment not found"})
		return
	}
	scope := resourceKey{project: project, app: name, environment: environment, namespace: env.Namespace, instance: instance}
	if env.EnvType == domain.AppEnvPreview && env.BaseEnv != "" {
		environment = env.BaseEnv
	}
	clients, missing, routed := ah.workloadClustersForEnv(ctx, project, name, environment)
	if !routed && ah.kubeClient != nil {
		clients = []namedClient{{name: "local", client: ah.kubeClient}}
	}
	result := []clusterResources{}
	for _, c := range clients {
		result = append(result, readResources(ctx, c, env.Namespace, instance))
	}
	for _, n := range missing {
		result = append(result, clusterResources{Cluster: n})
	}
	if window := r.URL.Query().Get("range"); window == "default" || metricRanges[window] > 0 {
		ah.attachHistory(ctx, scope, result, window)
	}
	writeJSON(w, 200, result)
}

func readResources(ctx context.Context, c namedClient, namespace, instance string) clusterResources {
	out := clusterResources{Cluster: c.name}
	selector := labels.Set{"app.kubernetes.io/instance": instance}.AsSelector().String()
	pods, err := c.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return out
	}
	pending := map[string]bool{}
	requests := resourceTotals{}
	var restarts int64
	for _, pod := range pods.Items {
		if pod.Status.Phase != core.PodRunning || pod.DeletionTimestamp != nil {
			continue
		}
		out.Pods++
		for _, status := range pod.Status.ContainerStatuses {
			restarts += int64(status.RestartCount)
		}
		for _, container := range pod.Spec.Containers {
			pending[pod.Name+"/"+container.Name] = true
			requests.CPU += container.Resources.Requests.Cpu().MilliValue()
			requests.Memory += container.Resources.Requests.Memory().Value()
		}
	}
	out.Requests = &requests
	out.Restarts = &restarts
	rest := c.client.CoreV1().RESTClient()
	if out.Pods == 0 || rest == nil {
		return out
	}
	raw, err := rest.Get().AbsPath("/apis/metrics.k8s.io/v1beta1/namespaces", namespace, "pods").Param("labelSelector", selector).Timeout(3 * time.Second).DoRaw(ctx)
	var metrics struct {
		Items []struct {
			Metadata   metav1.ObjectMeta
			Containers []struct {
				Name  string
				Usage core.ResourceList
			}
		}
	}
	if err != nil || json.Unmarshal(raw, &metrics) != nil {
		return out
	}
	total := resourceTotals{}
	for _, pod := range metrics.Items {
		for _, container := range pod.Containers {
			key := pod.Metadata.Name + "/" + container.Name
			if !pending[key] {
				continue
			}
			if _, ok := container.Usage[core.ResourceCPU]; !ok {
				return out
			}
			if _, ok := container.Usage[core.ResourceMemory]; !ok {
				return out
			}
			delete(pending, key)
			total.CPU += container.Usage.Cpu().MilliValue()
			total.Memory += container.Usage.Memory().Value()
		}
	}
	if len(pending) == 0 {
		out.Usage = &total
	}
	return out
}
