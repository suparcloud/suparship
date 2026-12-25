package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/suparcloud/suparship/internal/envconfig"
	"github.com/suparcloud/suparship/internal/rbac"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

var metricLabel = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")
var metricRanges = map[string]int64{"15m": 900, "1h": 3600, "6h": 21600, "24h": 86400}

func metricsConfig(org *rbac.Org) rbac.MetricsSettings {
	if org != nil && org.Metrics != nil {
		return *org.Metrics
	}
	b := rbac.MetricsBackend{Provider: "rolling"}
	if endpoint := os.Getenv("SUPARSHIP_PROMETHEUS_URL"); endpoint != "" {
		b.Provider = "prometheus"
		b.URL = strings.TrimRight(endpoint, "/")
	}
	return rbac.MetricsSettings{Default: b, Interval: 15, Range: "1h"}
}

func backendFor(cfg rbac.MetricsSettings, cluster string) rbac.MetricsBackend {
	if b, ok := cfg.Overrides[cluster]; ok {
		return b
	}
	return cfg.Default
}

func validateBackend(b rbac.MetricsBackend) error {
	switch b.Provider {
	case "rolling":
		return nil
	case "last9", "prometheus", "grafana", "victoriametrics", "mimir", "thanos":
	default:
		return errors.New("Unknown metrics provider")
	}
	u, err := url.Parse(b.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || (u.Scheme != "https" && (u.Scheme != "http" || b.Secret != "")) {
		return errors.New("Enter a query base URL without credentials or parameters. Authentication requires HTTPS")
	}
	if b.Provider == "last9" && strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "app.last9.io") && strings.HasPrefix(u.Path, "/api/v4/organizations/") {
		return errors.New("Use the Last9 cluster Read URL from Control Plane → Read Data instead of the organization API URL")
	}
	if b.Provider == "last9" && b.Secret == "" {
		return errors.New("Last9 requires a read credential")
	}
	if b.Secret != "" && len(validation.IsDNS1123Subdomain(b.Secret)) != 0 {
		return errors.New("Invalid credential Secret name")
	}
	seen := map[string]bool{"pod": true, "container": true}
	for _, l := range []string{fallbackLabel(b.ClusterLabel, "cluster"), fallbackLabel(b.NamespaceLabel, "namespace"), fallbackLabel(b.WorkloadLabel, "label_app_kubernetes_io_instance")} {
		if !metricLabel.MatchString(l) || strings.HasPrefix(l, "__") || seen[l] {
			return errors.New("Use distinct Prometheus label names")
		}
		seen[l] = true
	}
	return nil
}

func fallbackLabel(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

type metricsReader struct {
	transport http.RoundTripper
	backend   rbac.MetricsBackend
	headers   http.Header
}

func newMetricsReader(ctx context.Context, client kubernetes.Interface, b rbac.MetricsBackend) (metricsReader, error) {
	m := metricsReader{backend: b, headers: http.Header{}}
	if err := validateBackend(b); err != nil {
		return m, err
	}
	if b.Secret == "" || b.Provider == "rolling" {
		return m, nil
	}
	invalid := errors.New("Check the read Secret, endpoint annotation and credential keys")
	if client == nil {
		return m, invalid
	}
	secret, err := client.CoreV1().Secrets(envconfig.SystemNamespace).Get(ctx, b.Secret, metav1.GetOptions{})
	if err != nil || secret.Annotations["suparship.io/metrics-endpoint"] != b.URL {
		return m, invalid
	}
	data := secret.Data
	req := http.Request{Header: m.headers}
	if len(data["token"]) > 0 {
		m.headers.Set("Authorization", "Bearer "+string(data["token"]))
	} else if len(data["username"]) > 0 && len(data["password"]) > 0 {
		req.SetBasicAuth(string(data["username"]), string(data["password"]))
	} else {
		return m, invalid
	}
	if len(data["tenant"]) > 0 {
		m.headers.Set("X-Scope-OrgID", string(data["tenant"]))
	}
	return m, nil
}

type metricsHealth struct {
	Backend rbac.MetricsBackend `json:"-"`
	Attempt int64               `json:"attempt"`
	Success int64               `json:"success"`
	Error   string              `json:"error,omitempty"`
}

func (h *resourceHistory) observe(cluster string, b rbac.MetricsBackend, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.health == nil {
		h.health = map[string]metricsHealth{}
	}
	v := h.health[cluster]
	if v.Backend != b {
		v = metricsHealth{Backend: b}
	}
	v.Attempt = time.Now().Unix()
	if err != nil {
		v.Error = err.Error()
	} else {
		v.Error = ""
		v.Success = v.Attempt
	}
	h.health[cluster] = v
}

func (rh *rbacHandler) metricsSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method == http.MethodGet {
		org, err := rh.orgStore.GetOrg(ctx)
		if err != nil {
			writeJSON(w, 500, errorResponse{Error: "Could not load metrics settings"})
			return
		}
		cfg := metricsConfig(org)
		health := map[string]metricsHealth{}
		if rh.appHandler != nil {
			h := &rh.appHandler.resources
			h.mu.Lock()
			for c, v := range h.health {
				if v.Backend == backendFor(cfg, c) {
					health[c] = v
				}
			}
			h.mu.Unlock()
		}
		writeJSON(w, 200, map[string]any{"settings": cfg, "health": health})
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	dec.DisallowUnknownFields()
	bad := func(s string) { writeJSON(w, 400, errorResponse{Error: s}) }
	if r.Method == http.MethodPost {
		var test struct {
			Backend                      rbac.MetricsBackend
			Cluster, Namespace, Instance string
		}
		if dec.Decode(&test) != nil || dec.Decode(new(any)) != io.EOF || test.Cluster == "" || test.Namespace == "" || test.Instance == "" || test.Backend.Provider == "rolling" {
			bad("Choose a backend and enter cluster, namespace and workload")
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		m, err := newMetricsReader(ctx, rh.kubeClient, test.Backend)
		if err != nil {
			bad(err.Error())
			return
		}
		points, err := m.series(ctx, resourceKey{cluster: test.Cluster, namespace: test.Namespace, instance: test.Instance}, time.Now().Unix(), 900, 15)
		if err != nil {
			bad(err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"samples": len(points), "restarts": points[len(points)-1].Restarts != nil})
		return
	}
	var cfg rbac.MetricsSettings
	if dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || metricRanges[cfg.Range] == 0 || (cfg.Interval != 15 && cfg.Interval != 30 && cfg.Interval != 60) {
		bad("Invalid metrics settings")
		return
	}
	if err := validateBackend(cfg.Default); err != nil {
		bad(err.Error())
		return
	}
	for c, b := range cfg.Overrides {
		if len(validation.IsDNS1123Subdomain(c)) > 0 {
			bad("Invalid cluster name")
			return
		}
		if err := validateBackend(b); err != nil {
			bad(err.Error())
			return
		}
	}
	if err := rbac.MutateOrg(ctx, rh.orgStore, func(o *rbac.Org) error { o.Metrics = &cfg; return nil }); err != nil {
		writeJSON(w, 500, errorResponse{Error: "Could not save metrics settings"})
		return
	}
	writeJSON(w, 200, cfg)
}
