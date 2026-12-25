package server

import (
	"fmt"
	"github.com/suparcloud/suparship/internal/rbac"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResourceHistoryScopeAndRetention(t *testing.T) {
	var history resourceHistory
	key := resourceKey{cluster: "east", environment: "staging", instance: "shipnotes-api"}
	record := func(at, seconds int64) []resourcePoint { return history.record(key, resourcePoint{At: at}, seconds) }
	first := record(30, 900)
	if samples := record(31, 900); len(samples) != 1 || samples[0].At != 31 || first[0].At != 30 {
		t.Fatal("duplicate sample or mutated snapshot")
	}
	if samples := record(960, 900); len(samples) != 1 {
		t.Fatal("range filter")
	}
	if samples := record(970, 3600); len(samples) != 2 {
		t.Fatal("range change lost history")
	}
	if samples := record(86432, 86400); len(samples) != 2 || samples[0].At != 970 {
		t.Fatal("retention")
	}
	key.cluster = "west"
	if len(record(86433, 86400)) != 1 {
		t.Fatal("cluster mixing")
	}
	key.environment = "prod"
	if len(record(86433, 86400)) != 1 {
		t.Fatal("environment mixing")
	}
}

func TestPrometheusResourceHistory(t *testing.T) {
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		for _, filter := range []string{`cluster="east"`, `namespace="demo"`, `label_app_kubernetes_io_instance="shipnotes-api"`} {
			if !strings.Contains(q, filter) {
				t.Errorf("missing scope %s in %s", filter, q)
			}
		}
		v := "2.4"
		if strings.Contains(q, "working_set") {
			v = "1048576"
		}
		if strings.Contains(q, "restarts") {
			v = "0"
		}
		fmt.Fprintf(w, `{"status":"success","data":{"result":[{"values":[[3600,"%s"],[3585,"NaN"]]}]}}`, v)
	}))
	defer endpoint.Close()
	k := resourceKey{cluster: "east", namespace: "demo", instance: "shipnotes-api"}
	points, err := (metricsReader{backend: rbac.MetricsBackend{URL: endpoint.URL}}).series(t.Context(), k, 3600, 900, 15)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 || points[0].Usage.CPU != 2 || points[0].Usage.Memory != 1<<20 || points[0].Restarts == nil || *points[0].Restarts != 0 {
		t.Fatalf("bad series %+v", points)
	}
}
