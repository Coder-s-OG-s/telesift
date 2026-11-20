package prometheus

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestCollect_Success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/label/__name__/values":
			_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
				Status: "success",
				Data:   []string{"http_requests_total", "node_cpu_seconds_total"},
			})

		case "/api/v1/status/tsdb":
			_ = json.NewEncoder(w).Encode(apiResponse[tsdbStatusData]{
				Status: "success",
				Data: tsdbStatusData{
					SeriesCountByMetricName: []struct {
						Name  string `json:"name"`
						Value int64  `json:"value"`
					}{
						{Name: "http_requests_total", Value: 2},
						{Name: "node_cpu_seconds_total", Value: 800},
					},
				},
			})

		case "/api/v1/series":
			match := r.URL.Query().Get("match[]")
			if strings.Contains(match, "http_requests_total") {
				_ = json.NewEncoder(w).Encode(apiResponse[[]map[string]string]{
					Status: "success",
					Data: []map[string]string{
						{"__name__": "http_requests_total", "job": "api", "status": "200"},
						{"__name__": "http_requests_total", "job": "api", "status": "500"},
					},
				})
			} else {
				w.WriteHeader(http.StatusNotFound)
			}

		case "/api/v1/labels":
			match := r.URL.Query().Get("match[]")
			if strings.Contains(match, "node_cpu_seconds_total") {
				_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
					Status: "success",
					Data:   []string{"__name__", "cpu", "mode"},
				})
			} else {
				w.WriteHeader(http.StatusNotFound)
			}

		case "/api/v1/query":
			q := r.URL.Query().Get("query")
			val := "0"
			if strings.Contains(q, "count by (cpu)") {
				val = "8.0" // PromQL float string format
			} else if strings.Contains(q, "count by (mode)") {
				val = "4"
			}
			_ = json.NewEncoder(w).Encode(apiResponse[queryResultData]{
				Status: "success",
				Data: queryResultData{
					ResultType: "vector",
					Result: []struct {
						Metric map[string]string `json:"metric"`
						Value  [2]any            `json:"value"`
					}{
						{
							Metric: map[string]string{},
							Value:  [2]any{1609459200, val},
						},
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	inv, err := New(ts.URL, WithSeriesThreshold(500), WithConcurrency(2))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	metrics, err := inv.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}

	want := []graph.Metric{
		{
			Name:   "http_requests_total",
			Series: 2,
			Labels: map[string]int64{"job": 1, "status": 2},
		},
		{
			Name:   "node_cpu_seconds_total",
			Series: 800,
			Labels: map[string]int64{"cpu": 8, "mode": 4},
		},
	}

	if !reflect.DeepEqual(metrics, want) {
		t.Errorf("Collect() metrics:\n got: %#v\nwant: %#v", metrics, want)
	}
}

func TestCollect_TSDBFallbackToQuery(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/label/__name__/values":
			_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
				Status: "success",
				Data:   []string{"app_errors_total"},
			})

		case "/api/v1/status/tsdb":
			// Simulate endpoint not supported or disabled
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(apiResponse[any]{
				Status:    "error",
				ErrorType: "not_found",
				Error:     "404 not found",
			})

		case "/api/v1/query":
			q := r.URL.Query().Get("query")
			if strings.Contains(q, `count by (__name__)`) {
				_ = json.NewEncoder(w).Encode(apiResponse[queryResultData]{
					Status: "success",
					Data: queryResultData{
						ResultType: "vector",
						Result: []struct {
							Metric map[string]string `json:"metric"`
							Value  [2]any            `json:"value"`
						}{
							{
								Metric: map[string]string{"__name__": "app_errors_total"},
								Value:  [2]any{1609459200, "5.0"}, // Float string format
							},
						},
					},
				})
			}

		case "/api/v1/series":
			_ = json.NewEncoder(w).Encode(apiResponse[[]map[string]string]{
				Status: "success",
				Data: []map[string]string{
					{"__name__": "app_errors_total", "env": "prod"},
					{"__name__": "app_errors_total", "env": "dev"},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	metrics, err := inv.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect() with fallback error = %v", err)
	}

	want := []graph.Metric{
		{
			Name:   "app_errors_total",
			Series: 5,
			Labels: map[string]int64{"env": 2},
		},
	}

	if !reflect.DeepEqual(metrics, want) {
		t.Errorf("Collect() with fallback:\n got: %#v\nwant: %#v", metrics, want)
	}
}

func TestCollect_Authentication(t *testing.T) {
	tests := []struct {
		name      string
		opts      []Option
		checkAuth func(r *http.Request) bool
	}{
		{
			name: "bearer token header",
			opts: []Option{WithBearerToken("secret-token-123")},
			checkAuth: func(r *http.Request) bool {
				return r.Header.Get("Authorization") == "Bearer secret-token-123"
			},
		},
		{
			name: "basic auth header",
			opts: []Option{WithBasicAuth("admin", "pass456")},
			checkAuth: func(r *http.Request) bool {
				user, pass, ok := r.BasicAuth()
				return ok && user == "admin" && pass == "pass456"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authenticated := false
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if tt.checkAuth(r) {
					authenticated = true
				}
				_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
					Status: "success",
					Data:   []string{},
				})
			}))
			defer ts.Close()

			inv, err := New(ts.URL, tt.opts...)
			if err != nil {
				t.Fatalf("New() error = %v", err)
			}

			_, err = inv.Collect(context.Background())
			if err != nil {
				t.Fatalf("Collect() error = %v", err)
			}

			if !authenticated {
				t.Error("expected request to contain configured authentication credentials")
			}
		})
	}
}

func TestCollect_EmptyMetrics(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
			Status: "success",
			Data:   []string{},
		})
	}))
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	metrics, err := inv.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if len(metrics) != 0 {
		t.Errorf("expected 0 metrics, got %d", len(metrics))
	}
}

func TestCollect_ContextCancellation(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
			Status: "success",
			Data:   []string{"m1"},
		})
	}))
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	_, err = inv.Collect(ctx)
	if err == nil {
		t.Error("expected error on cancelled context, got nil")
	}
}

func TestCollect_ServerError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(apiResponse[any]{
			Status:    "error",
			ErrorType: "internal",
			Error:     "database failure",
		})
	}))
	defer ts.Close()

	inv, err := New(ts.URL)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	_, err = inv.Collect(context.Background())
	if err == nil {
		t.Error("expected error on server 500, got nil")
	}
}

func TestNew_Validation(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"valid http", "http://localhost:9090", false},
		{"valid https", "https://prometheus.example.com", false},
		{"empty url", "", true},
		{"missing scheme", "localhost:9090", true},
		{"ftp scheme", "ftp://localhost:9090", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv, err := New(tt.url, WithName("custom-prom"))
			if (err != nil) != tt.wantErr {
				t.Fatalf("New(%q) error = %v, wantErr = %v", tt.url, err, tt.wantErr)
			}
			if !tt.wantErr && inv.Name() != "custom-prom" {
				t.Errorf("inv.Name() = %q, want %q", inv.Name(), "custom-prom")
			}
		})
	}
}

func TestCollect_RecordingRuleWithColons(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/label/__name__/values":
			_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
				Status: "success",
				Data:   []string{"job:http_requests:rate5m"},
			})

		case "/api/v1/status/tsdb":
			_ = json.NewEncoder(w).Encode(apiResponse[tsdbStatusData]{
				Status: "success",
				Data: tsdbStatusData{
					SeriesCountByMetricName: []struct {
						Name  string `json:"name"`
						Value int64  `json:"value"`
					}{
						{Name: "job:http_requests:rate5m", Value: 600},
					},
				},
			})

		case "/api/v1/labels":
			// Verify match[] has valid syntax {__name__="job:http_requests:rate5m"}
			match := r.URL.Query().Get("match[]")
			if !strings.Contains(match, "job:http_requests:rate5m") {
				http.Error(w, "invalid match param", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(apiResponse[[]string]{
				Status: "success",
				Data:   []string{"__name__", "job"},
			})

		case "/api/v1/query":
			q := r.URL.Query().Get("query")
			// Verify query uses valid {__name__="job:http_requests:rate5m"} syntax without unquoted colon syntax errors
			if !strings.Contains(q, `{__name__="job:http_requests:rate5m"}`) {
				http.Error(w, "invalid PromQL query syntax", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(apiResponse[queryResultData]{
				Status: "success",
				Data: queryResultData{
					ResultType: "vector",
					Result: []struct {
						Metric map[string]string `json:"metric"`
						Value  [2]any            `json:"value"`
					}{
						{
							Metric: map[string]string{},
							Value:  [2]any{1609459200, "10.0"},
						},
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	inv, err := New(ts.URL, WithSeriesThreshold(500))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	metrics, err := inv.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect() with colons error = %v", err)
	}

	if len(metrics) != 1 {
		t.Fatalf("expected 1 metric, got %d", len(metrics))
	}
	if metrics[0].Name != "job:http_requests:rate5m" {
		t.Errorf("metric Name = %q, want 'job:http_requests:rate5m'", metrics[0].Name)
	}
	if metrics[0].Series != 600 {
		t.Errorf("metric Series = %d, want 600", metrics[0].Series)
	}
	if metrics[0].Labels["job"] != 10 {
		t.Errorf("metric Labels[job] = %d, want 10", metrics[0].Labels["job"])
	}
}
