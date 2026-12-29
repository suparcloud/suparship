# Native Project preview

The restarted branch exposes an authorized, read-only catalog over existing
Apps. The current deployment owner continues to handle changes. Staging
a migration does not enable native writers or change Argo CD ownership.

## Inspect a local installation

Build from the repository root and use an explicit Kubernetes context.

```sh
go build -o /tmp/suparship-preview ./cmd/suparship
/tmp/suparship-preview --context kind-suparship-dev project list demo
/tmp/suparship-preview --context kind-suparship-dev service get demo shipnotes api
/tmp/suparship-preview --context kind-suparship-dev project import demo
```

The import command above only plans the migration. To stage it, supply
`--stage-namespace` with a dedicated restricted namespace. Staged records
can contain configuration and access information. Limit ConfigMap reads
to migration administrators. Compare the inventory, aliases and access
bindings against the source. Repeating an identical plan preserves existing
records. A conflict requires reviewing changed inputs before proceeding.

The API exposes `GET /api/v2/projects`, individual Projects, nested
`services` collections and individual Services. Use stable IDs for links.
Source scope permissions still apply. A legacy client can continue to use
the original App routes.

## Delivery validation

Run `go test ./internal/product ./internal/gitops` for composition,
approval, evidence, ref publication and manifest tests. See the
[isolated kind comparison](evidence/independent-kargo-delivery.md) for
the exact boundaries of the controller proof.

The delivery library checks a reviewed tree and exact Service selection.
Before production use, connect it to the authenticated operation coordinator,
durable leases, trusted renderer and Kargo observation and recovery loops.
The preview does not offer live native deployment commands. Do not replace
an archived release runner or hand off a live Application on the strength
of the catalog or disposable proof alone. Follow the
[handoff and reversal gates](adr/0010-independent-services.md#handoff-reversal-and-release-gates).

See the [BiglySales transition plan](project-services-transition.md) for coexistence, adoption and rollback gates.

### Service resource history

Overview shows 15-minute sparklines for the selected environment. Metrics compares clusters over 15 minutes, 1 hour, 6 hours or 24 hours. CPU is measured in millicores and memory in MiB. Restarts count container restarts in currently running pods, so replacing a pod can lower the count. Environment totals require data from every target cluster.

By default the open page samples the Kubernetes Metrics API every 15 seconds. The server retains up to 24 hours in memory for the 128 most recently observed service, environment and cluster combinations per replica. A restart clears this history. Shorter lines and gaps indicate limited coverage. A single point means sampling has just started. The workload-cluster credentials need permission to list pods in the metrics.k8s.io API group.

For shared history, set the Helm value `prometheusURL` or the server environment variable `SUPARSHIP_PROMETHEUS_URL` to a trusted Prometheus base URL reachable by the server. This is the initial default until an administrator saves organization metrics settings. The backend uses the following series.

- `container_cpu_usage_seconds_total` with a two-minute rate
- `container_memory_working_set_bytes`
- `kube_pod_container_status_restarts_total`
- `kube_pod_labels` with `label_app_kubernetes_io_instance` enabled

All series need matching namespace, pod and cluster labels. The cluster label must match the Suparship cluster reference, or `local` for an unbound cluster. A target without matching CPU and memory history falls back independently to rolling samples. The capacity panels still use live pod specifications and Metrics API readings.

### Organization → Integrations → Metrics

Select a default provider and optionally override it for individual clusters. Metrics Server explicitly selects rolling samples. Historical providers use Prometheus range queries. Enter the base read URL up to, but excluding, `/api/v1/query_range`. Keep any tenant path. Last9 requires its Prometheus read URL and read credentials. Grafana Cloud, VictoriaMetrics, Mimir and Thanos use the same interface. Collectors must already be sending the above series to the provider.

For authenticated access, provision a dedicated Secret in `suparship-system` through your secret manager. Set its `suparship.io/metrics-endpoint` annotation to the exact HTTPS base URL. Use keys `username` and `password` for Basic authentication (including Last9), or `token` for Bearer. Optional `tenant` sets the X-Scope-OrgID header. Enter only the Secret name in the UI. Redirects are disabled. Limit server egress to trusted endpoints.

Use Label mappings to match your cluster and namespace labels and the workload label on kube_pod_labels. A cluster value override maps a logical target to the physical cluster label. Keep namespace and workload identities unique within that cluster. Test connection checks the supplied cluster, namespace and workload instance over 15 minutes. Save to persist settings. Health shows the latest chart query result and last success on the responding Suparship replica since startup. The query interval controls open chart refresh and minimum historical step. It does not change the collector scrape interval.

### Local Shipnotes demo

Run only on an isolated Kind network. This single-node demo uses a self-signed kubelet with certificate verification disabled, an unauthenticated NodePort 30090 and two days of Prometheus storage on a PVC. Do not publish the port externally.

```sh
bash hack/kind-metrics.sh staging-cluster --context kind-suparship-dev
bash hack/kind-metrics.sh shipnotes-east --kubeconfig /tmp/ship-east/config
```

Use `http://prometheus.ship-metrics.svc:9090` as the organization default. For shipnotes-east use the east node internal IP with HTTP port 30090. For prod-cluster on the same physical node as staging, use the default URL and set Cluster value to staging-cluster. The prod namespace separates its metrics. Test with shipnotes-staging and shipnotes-api. Allow at least two 15-second scrapes for CPU rates.
