#!/usr/bin/env bash
# Local single-node Kind only. Pass kubectl context flags after the cluster label.
set -euo pipefail
label=${1:?cluster label required}
shift
[[ $label =~ ^[a-z0-9-]+$ && $# -gt 0 ]]
node=$(kubectl "$@" get nodes -o jsonpath='{.items[*].metadata.name}')
[[ $node == suparship-dev-control-plane || $node == shipnotes-east-control-plane ]]
ip=$(kubectl "$@" get node "$node" -o jsonpath='{.status.addresses[?(@.type=="InternalIP")].address}')
kubectl "$@" apply -f - <<YAML
apiVersion: v1
kind: Namespace
metadata: {name: ship-metrics}
---
apiVersion: v1
kind: ServiceAccount
metadata: {name: collector, namespace: ship-metrics}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: ship-metrics}
rules:
- {apiGroups: [""], resources: [nodes/metrics], verbs: [get]}
- {apiGroups: [""], resources: [pods], verbs: [list, watch]}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: ship-metrics}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: ship-metrics}
subjects: [{kind: ServiceAccount, name: collector, namespace: ship-metrics}]
---
apiVersion: v1
kind: ConfigMap
metadata: {name: collector, namespace: ship-metrics}
data:
  prometheus.yml: |
    global: {scrape_interval: 15s}
    scrape_configs:
    - job_name: kubelet
      scheme: https
      metrics_path: /metrics/cadvisor
      tls_config: {insecure_skip_verify: true}
      bearer_token_file: /var/run/secrets/kubernetes.io/serviceaccount/token
      static_configs:
      - targets: ['$ip:10250']
        labels: {cluster: '$label'}
      metric_relabel_configs:
      - {source_labels: [__name__], regex: 'container_cpu_usage_seconds_total|container_memory_working_set_bytes', action: keep}
    - job_name: pods
      static_configs:
      - targets: ['localhost:8080']
        labels: {cluster: '$label'}
      metric_relabel_configs:
      - {source_labels: [__name__], regex: 'kube_pod_labels|kube_pod_container_status_restarts_total', action: keep}
---
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: history, namespace: ship-metrics}
spec:
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 2Gi}}
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: collector, namespace: ship-metrics}
spec:
  strategy: {type: Recreate}
  selector: {matchLabels: {app: collector}}
  template:
    metadata:
      labels: {app: collector}
      annotations: {target: '$ip-$label'}
    spec:
      serviceAccountName: collector
      securityContext: {fsGroup: 65534}
      containers:
      - name: prometheus
        image: prom/prometheus:v3.5.0
        args: [--config.file=/config/prometheus.yml, --storage.tsdb.path=/prometheus, --storage.tsdb.retention.time=2d]
        readinessProbe:
          httpGet: {path: /-/ready, port: 9090}
        volumeMounts:
        - {name: config, mountPath: /config}
        - {name: data, mountPath: /prometheus}
      - name: pod-labels
        image: registry.k8s.io/kube-state-metrics/kube-state-metrics:v2.17.0
        args: [--resources=pods, '--metric-labels-allowlist=pods=[app.kubernetes.io/instance]']
      volumes:
      - {name: config, configMap: {name: collector}}
      - {name: data, persistentVolumeClaim: {claimName: history}}
---
apiVersion: v1
kind: Service
metadata: {name: prometheus, namespace: ship-metrics}
spec:
  type: NodePort
  selector: {app: collector}
  ports: [{port: 9090, nodePort: 30090}]
YAML
kubectl "$@" -n ship-metrics rollout status deployment/collector --timeout=120s
