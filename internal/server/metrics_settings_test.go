package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/suparcloud/suparship/internal/envconfig"
	"github.com/suparcloud/suparship/internal/rbac"
	core "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestLast9OrganizationURL(t *testing.T) {
	b := rbac.MetricsBackend{Provider: "last9", URL: "https://app.last9.io/api/v4/organizations/example", Secret: "read"}
	if _, err := newMetricsReader(t.Context(), nil, b); err == nil || !strings.Contains(err.Error(), "cluster Read URL") {
		t.Fatalf("expected Last9 URL guidance before Secret lookup, got %v", err)
	}
}

func TestLast9Read(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, ok := r.BasicAuth()
		if !ok || user != "reader" || password != "example" || r.URL.Path != "/tenant/api/v1/query_range" {
			t.Error("incorrect Last9 request")
		}
		q := r.URL.Query().Get("query")
		if r.URL.Query().Get("end") != "3600" || !strings.Contains(q, "max_over_time(kube_pod_labels") ||
			!(strings.Contains(q, "rate(container_cpu_usage_seconds_total") && strings.Contains(q, "[5m]) * 1000") ||
				strings.Contains(q, "last_over_time(container_memory_working_set_bytes") ||
				strings.Contains(q, "last_over_time(kube_pod_container_status_restarts_total")) {
			t.Errorf("unexpected Last9 request %s", r.URL)
		}
		for _, part := range []string{`region="east"`, `ns="staging"`, `workload="shipnotes-api"`} {
			if !strings.Contains(r.URL.Query().Get("query"), part) {
				t.Errorf("missing %s", part)
			}
		}
		fmt.Fprint(w, `{"status":"success","data":{"result":[{"values":[[3600,"3"]]}]}}`)
	}))
	defer server.Close()
	b := rbac.MetricsBackend{Provider: "last9", URL: server.URL + "/tenant", Secret: "read", ClusterLabel: "region", NamespaceLabel: "ns", WorkloadLabel: "workload"}
	client := fake.NewSimpleClientset(&core.Secret{ObjectMeta: metav1.ObjectMeta{Name: "read", Namespace: envconfig.SystemNamespace, Annotations: map[string]string{"suparship.io/metrics-endpoint": b.URL}}, Data: map[string][]byte{"username": []byte("reader"), "password": []byte("example")}})
	reader, err := newMetricsReader(t.Context(), client, b)
	if err != nil {
		t.Fatal(err)
	}
	reader.transport = server.Client().Transport
	pts, err := reader.series(t.Context(), resourceKey{cluster: "east", namespace: "staging", instance: "shipnotes-api"}, 3607, 900, 15)
	if err != nil || len(pts) != 1 {
		t.Fatalf("%v %v", pts, err)
	}
	b.URL += "/other"
	if _, err = newMetricsReader(t.Context(), client, b); err == nil {
		t.Error("credential reused at another endpoint")
	}
	b.ClusterLabel = "bad label"
	if validateBackend(b) == nil {
		t.Error("invalid mapping accepted")
	}
}

func TestMetricsClusterFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down/api/v1/query_range" {
			http.Error(w, "private failure", 503)
			return
		}
		fmt.Fprintf(w, `{"status":"success","data":{"result":[{"values":[[%s,"5"]]}]}}`, r.URL.Query().Get("end"))
	}))
	defer server.Close()
	cfg := rbac.MetricsSettings{Default: rbac.MetricsBackend{Provider: "prometheus", URL: server.URL}, Overrides: map[string]rbac.MetricsBackend{"east": {Provider: "prometheus", URL: server.URL + "/down"}}, Range: "6h", Interval: 30}
	ah := appHandler{orgProvider: &staticOrgProvider{org: &rbac.Org{Metrics: &cfg}}}
	rows := []clusterResources{{Cluster: "west"}, {Cluster: "east"}}
	ah.attachHistory(t.Context(), resourceKey{namespace: "staging", instance: "shipnotes-api"}, rows, "default")
	if rows[0].Source != "prometheus" || rows[1].Source != "rolling" || rows[0].Window != "6h" || rows[0].Interval != 30 || ah.resources.health["west"].Success == 0 || ah.resources.health["east"].Error != "Metrics query returned HTTP 503" {
		t.Fatalf("%+v %+v", rows, ah.resources.health)
	}
}
