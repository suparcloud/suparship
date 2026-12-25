package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/suparcloud/suparship/internal/rbac"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type resourcePoint struct {
	At       int64           `json:"at"`
	Usage    *resourceTotals `json:"usage,omitempty"`
	Restarts *int64          `json:"restarts,omitempty"`
}

type resourceKey struct{ project, app, environment, namespace, instance, cluster string }
type resourceHistory struct {
	mu     sync.Mutex
	health map[string]metricsHealth
	series map[resourceKey][]resourcePoint
}

// Retain only observed samples, with a hard bound on both scope count and
// sample frequency. Return a copy so encoding never races another reader.
func (h *resourceHistory) record(key resourceKey, point resourcePoint, seconds int64) []resourcePoint {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.series == nil {
		h.series = make(map[resourceKey][]resourcePoint)
	}
	samples := h.series[key]
	if len(samples) == 0 && len(h.series) >= 128 {
		var oldest resourceKey
		var last int64 = math.MaxInt64
		for k, s := range h.series {
			if t := s[len(s)-1].At; t < last {
				last = t
				oldest = k
			}
		}
		delete(h.series, oldest)
	}
	for len(samples) > 0 && samples[0].At < point.At-86400 {
		samples = samples[1:]
	}
	if n := len(samples); n > 0 && samples[n-1].At/15 == point.At/15 {
		samples[n-1] = point
	} else {
		samples = append(samples, point)
	}
	h.series[key] = samples
	result := []resourcePoint{}
	for _, s := range samples {
		if s.At >= point.At-seconds {
			result = append(result, s)
		}
	}
	return result
}

func (ah *appHandler) attachHistory(ctx context.Context, key resourceKey, rows []clusterResources, window string) {
	cfg := metricsConfig(nil)
	if ah.orgProvider != nil {
		org, err := ah.orgProvider.GetOrg(ctx)
		if err == nil {
			cfg = metricsConfig(org)
		} else {
			cfg.Default = rbac.MetricsBackend{Provider: "rolling"}
		}
	}
	if window == "default" {
		window = cfg.Range
	}
	seconds := metricRanges[window]
	if seconds == 0 {
		return
	}
	now := time.Now().Unix()
	step := max(int64(15), cfg.Interval, seconds/360)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for i := range rows {
		row := &rows[i]
		row.Interval = cfg.Interval
		row.Window = window
		k := key
		k.cluster = row.Cluster
		row.History = ah.resources.record(k, resourcePoint{At: now - now%15, Usage: row.Usage, Restarts: row.Restarts}, seconds)
		row.Source = "rolling"
		b := backendFor(cfg, k.cluster)
		if b.Provider == "rolling" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := newMetricsReader(ctx, ah.kubeClient, b)
			if err == nil {
				var points []resourcePoint
				points, err = m.series(ctx, k, now-now%15, seconds, step)
				if err == nil {
					row.Source = b.Provider
					row.History = points
				}
			}
			ah.resources.observe(k.cluster, b, err)
		}()
	}
	wg.Wait()
}

func (m metricsReader) series(ctx context.Context, k resourceKey, now, seconds, step int64) ([]resourcePoint, error) {
	client := http.Client{Transport: m.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	b := m.backend
	ns := fallbackLabel(b.NamespaceLabel, "namespace")
	scope := fmt.Sprintf("%s=%q,%s=%q", fallbackLabel(b.ClusterLabel, "cluster"), fallbackLabel(b.ClusterValue, k.cluster), ns, k.namespace)
	join := ns + ",pod"
	labels := fmt.Sprintf("kube_pod_labels{%s,%s=%q}", scope, fallbackLabel(b.WorkloadLabel, "label_app_kubernetes_io_instance"), k.instance)
	endpoint := strings.TrimRight(b.URL, "/")
	filters := scope + `,container!="",container!="POD"`
	expressions := []string{
		"rate(container_cpu_usage_seconds_total{" + filters + "}[2m]) * 1000",
		"container_memory_working_set_bytes{" + filters + "}",
		"kube_pod_container_status_restarts_total{" + scope + "}",
	}

	if b.Provider == "last9" {
		// Last9 can return sparse, independently timed scrapes on step boundaries.
		// Evaluate labels and gauges on the same grid without summing old samples.
		now -= now % step
		labels = "max_over_time(" + labels + "[5m])"
		expressions[0] = "rate(container_cpu_usage_seconds_total{" + filters + "}[5m]) * 1000"
		for i := 1; i < len(expressions); i++ {
			expressions[i] = "last_over_time(" + expressions[i] + "[5m])"
		}
	}
	pods := fmt.Sprintf("max by (%s) (%s)", join, labels)
	points := map[int64]*resourcePoint{}
	cpu := map[int64]int64{}
	for i, expr := range expressions {
		query := "sum((" + expr + ") and on(" + join + ") " + pods + ")"
		params := url.Values{"query": {query}, "start": {fmt.Sprint(now - seconds)}, "end": {fmt.Sprint(now)}, "step": {fmt.Sprint(step)}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/v1/query_range?"+params.Encode(), nil)
		if err != nil {
			return nil, errors.New("Metrics endpoint unreachable or timed out")
		}
		req.Header = m.headers.Clone()
		res, err := client.Do(req)
		if err != nil {
			return nil, errors.New("Metrics endpoint unreachable or timed out")
		}
		var body struct {
			Status string
			Data   struct {
				Result []struct{ Values [][2]json.RawMessage }
			}
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body)
		res.Body.Close()
		if res.StatusCode != 200 {
			return nil, fmt.Errorf("Metrics query returned HTTP %d", res.StatusCode)
		}
		if err != nil || body.Status != "success" || len(body.Data.Result) > 1 {
			return nil, errors.New("Metrics endpoint unreachable or timed out")
		}
		if len(body.Data.Result) == 0 {
			continue
		}
		for _, pair := range body.Data.Result[0].Values {
			var at int64
			var raw string
			if json.Unmarshal(pair[0], &at) != nil || json.Unmarshal(pair[1], &raw) != nil || at < now-seconds || at > now {
				continue
			}
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
				continue
			}
			n := int64(math.Round(value))
			if points[at] == nil {
				points[at] = &resourcePoint{At: at}
			}
			switch i {
			case 0:
				cpu[at] = n
			case 1:
				if v, ok := cpu[at]; ok {
					points[at].Usage = &resourceTotals{CPU: v, Memory: n}
				}
			case 2:
				points[at].Restarts = &n
			}
		}
	}
	result := []resourcePoint{}
	for at := now - seconds; at <= now; at += step {
		if p := points[at]; p != nil && p.Usage != nil {
			result = append(result, *p)
		}
	}
	if len(result) == 0 {
		return nil, errors.New("No matching CPU and memory samples. Check labels and scrape targets")
	}
	return result, nil
}
