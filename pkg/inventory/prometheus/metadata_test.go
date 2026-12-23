package prometheus

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestMetricType(t *testing.T) {
	types := map[string]graph.MetricType{
		"http_requests_total":           graph.TypeCounter,
		"http_request_duration_seconds": graph.TypeHistogram,
		"rpc_latency_seconds":           graph.TypeSummary,
		"node_load1":                    graph.TypeGauge,
		"om_requests":                   graph.TypeCounter, // OpenMetrics family name
	}
	tests := map[string]graph.MetricType{
		"http_requests_total":                  graph.TypeCounter,
		"http_request_duration_seconds_bucket": graph.TypeHistogram,
		"http_request_duration_seconds_sum":    graph.TypeHistogram,
		"http_request_duration_seconds_count":  graph.TypeHistogram,
		"rpc_latency_seconds_sum":              graph.TypeSummary,
		"rpc_latency_seconds_count":            graph.TypeSummary,
		"node_load1":                           graph.TypeGauge,
		"om_requests_total":                    graph.TypeCounter,
		"om_requests_created":                  graph.TypeCounter,
		// A _bucket suffix on a gauge family is not a histogram series.
		"node_load1_bucket": "",
		"no_metadata":       "",
	}
	for name, want := range tests {
		if got := metricType(name, types); got != want {
			t.Errorf("metricType(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestKnownType(t *testing.T) {
	for in, want := range map[string]graph.MetricType{
		"counter": graph.TypeCounter, "gauge": graph.TypeGauge,
		"histogram": graph.TypeHistogram, "summary": graph.TypeSummary,
		"unknown": "", "info": "", "stateset": "", "": "",
	} {
		if got := knownType(in); got != want {
			t.Errorf("knownType(%q) = %q, want %q", in, got, want)
		}
	}
}

// metadataServer serves one counter with two series, metadata from meta,
// and whatever status metaStatus says for /api/v1/metadata.
func metadataServer(t *testing.T, metaStatus int, meta map[string][]metadataEntry) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/label/__name__/values":
			_ = json.NewEncoder(w).Encode(apiResponse[[]string]{Status: "success", Data: []string{"http_requests_total"}})
		case "/api/v1/status/tsdb":
			_ = json.NewEncoder(w).Encode(apiResponse[tsdbStatusData]{Status: "success", Data: tsdbStatusData{
				SeriesCountByMetricName: []struct {
					Name  string `json:"name"`
					Value int64  `json:"value"`
				}{{Name: "http_requests_total", Value: 2}},
			}})
		case "/api/v1/series":
			_ = json.NewEncoder(w).Encode(apiResponse[[]map[string]string]{Status: "success", Data: []map[string]string{
				{"__name__": "http_requests_total", "code": "200"},
				{"__name__": "http_requests_total", "code": "500"},
			}})
		case "/api/v1/metadata":
			if metaStatus != http.StatusOK {
				w.WriteHeader(metaStatus)
				return
			}
			_ = json.NewEncoder(w).Encode(apiResponse[map[string][]metadataEntry]{Status: "success", Data: meta})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestCollectSetsMetricType(t *testing.T) {
	ts := metadataServer(t, http.StatusOK, map[string][]metadataEntry{"http_requests_total": {{Type: "counter"}}})
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := inv.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(metrics) != 1 || metrics[0].Type != graph.TypeCounter {
		t.Fatalf("metrics = %+v, want one counter", metrics)
	}
}

func TestCollectSurvivesMetadataFailure(t *testing.T) {
	ts := metadataServer(t, http.StatusInternalServerError, nil)
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := inv.Collect(context.Background())
	if err != nil {
		t.Fatalf("a metadata failure must not fail the inventory: %v", err)
	}
	if len(metrics) != 1 || metrics[0].Type != "" || metrics[0].Series != 2 {
		t.Fatalf("metrics = %+v, want one metric with an unknown type", metrics)
	}
}
