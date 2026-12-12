package promql

import (
	"reflect"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestRefs(t *testing.T) {
	tests := []struct {
		name    string
		expr    string
		want    []graph.Ref
		wantErr bool
	}{
		// 1. Selector metric names
		{
			name: "simple metric selector",
			expr: "http_requests_total",
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					AllLabels: true,
				},
			},
		},
		{
			name: "metric name via __name__ matcher",
			expr: `{__name__="http_requests_total"}`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					AllLabels: true,
				},
			},
		},
		{
			name: "regex metric name",
			expr: `{__name__=~"http_.*"}`,
			want: []graph.Ref{
				{
					Signal:      graph.SignalMetric,
					NamePattern: "http_.*",
					AllLabels:   true,
				},
			},
		},
		{
			name: "anonymous selector matches all metrics",
			expr: `{job="api"}`,
			want: []graph.Ref{
				{
					Signal:      graph.SignalMetric,
					NamePattern: ".+",
					Labels:      []string{"job"},
					AllLabels:   true,
				},
			},
		},
		{
			name: "negative metric name matcher matches all metrics",
			expr: `{__name__!="up", job="api"}`,
			want: []graph.Ref{
				{
					Signal:      graph.SignalMetric,
					NamePattern: ".+",
					Labels:      []string{"job"},
					AllLabels:   true,
				},
			},
		},

		// 2. Selectors with label matchers
		{
			name: "selector with multiple label matchers",
			expr: `http_requests_total{job="api", env="prod", status=~"5.."}`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"env", "job", "status"},
					AllLabels: true,
				},
			},
		},

		// 3. Aggregations: by vs without vs plain
		{
			name: "sum by (status)",
			expr: `sum by (status) (rate(http_requests_total{job="api"}[5m]))`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job", "status"},
					AllLabels: false,
				},
			},
		},
		{
			name: "sum without (instance)",
			expr: `sum without (instance) (rate(http_requests_total{job="api"}[5m]))`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"instance", "job"},
					AllLabels: true,
				},
			},
		},
		{
			name: "plain sum aggregates all labels away",
			expr: `sum(http_requests_total{job="api"})`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: false,
				},
			},
		},
		{
			name: "topk preserves all series labels",
			expr: `topk(5, http_requests_total{job="api"})`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: true,
				},
			},
		},
		{
			name: "topk by (job) preserves all series labels and records group",
			expr: `topk by (job) (5, http_requests_total)`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: true,
				},
			},
		},
		{
			name: "bottomk preserves all series labels",
			expr: `bottomk(3, node_cpu_seconds_total)`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "node_cpu_seconds_total",
					AllLabels: true,
				},
			},
		},
		{
			name: "count_values records parameter label even with parentheses",
			expr: `count_values(("version"), build_info{job="api"})`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "build_info",
					Labels:    []string{"job", "version"},
					AllLabels: true,
				},
			},
		},
		{
			name: "plain count depends on every label",
			expr: `count(kube_pod_info)`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "kube_pod_info", AllLabels: true},
			},
		},
		{
			name: "count by depends on every label",
			expr: `count by (namespace) (kube_pod_info)`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "kube_pod_info", Labels: []string{"namespace"}, AllLabels: true},
			},
		},
		{
			name: "avg by depends on every label",
			expr: `avg by (job) (node_load1)`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "node_load1", Labels: []string{"job"}, AllLabels: true},
			},
		},
		{
			name: "max by depends on every label",
			expr: `max by (job) (node_load1)`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "node_load1", Labels: []string{"job"}, AllLabels: true},
			},
		},
		{
			name: "quantile by depends on every label",
			expr: `quantile by (job) (0.9, node_load1)`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "node_load1", Labels: []string{"job"}, AllLabels: true},
			},
		},
		{
			name: "group by narrows like sum",
			expr: `group by (job) (up)`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "up", Labels: []string{"job"}, AllLabels: false},
			},
		},
		{
			name: "limitk keeps every label",
			expr: `limitk(2, http_requests_total)`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "http_requests_total", AllLabels: true},
			},
		},
		{
			name: "info without a selector reads target_info",
			expr: `info(rate(http_requests_total[5m]))`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "http_requests_total", AllLabels: true},
				{Signal: graph.SignalMetric, Name: "target_info", AllLabels: true},
			},
		},
		{
			name: "quoted UTF-8 metric name",
			expr: `sum by (job) ({"k8s.pod.cpu.usage"})`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "k8s.pod.cpu.usage", Labels: []string{"job"}},
			},
		},
		{
			name: "sum over count keeps every label of the input",
			expr: `sum by (job) (count by (job, instance) (up))`,
			want: []graph.Ref{
				{Signal: graph.SignalMetric, Name: "up", Labels: []string{"instance", "job"}, AllLabels: true},
			},
		},

		// 4. Binary operations: on, ignoring, group_left, group_right
		{
			name: "binary op with on and group_left",
			expr: `rate(http_requests_total[5m]) / on (job, instance) group_left(version) node_info`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"instance", "job", "version"},
					AllLabels: true,
				},
				{
					Signal:    graph.SignalMetric,
					Name:      "node_info",
					Labels:    []string{"instance", "job", "version"},
					AllLabels: true,
				},
			},
		},
		{
			name: "binary op with ignoring does not record ignored labels",
			expr: `http_requests_total / ignoring (instance) node_cpu_seconds_total`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					AllLabels: true,
				},
				{
					Signal:    graph.SignalMetric,
					Name:      "node_cpu_seconds_total",
					AllLabels: true,
				},
			},
		},
		{
			name: "binary join without on inside aggregation retains all labels",
			expr: `sum by (job) (rate(http_requests_total[5m]) / rate(node_cpu_seconds_total[5m]))`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: true,
				},
				{
					Signal:    graph.SignalMetric,
					Name:      "node_cpu_seconds_total",
					Labels:    []string{"job"},
					AllLabels: true,
				},
			},
		},
		{
			name: "binary join with ignoring inside aggregation retains all labels",
			expr: `sum by (job) (http_requests_total / ignoring (instance) node_cpu_seconds_total)`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: true,
				},
				{
					Signal:    graph.SignalMetric,
					Name:      "node_cpu_seconds_total",
					Labels:    []string{"job"},
					AllLabels: true,
				},
			},
		},
		{
			name: "binary join with on inside aggregation restricts labels",
			expr: `sum by (job) (rate(http_requests_total[5m]) / on (job) rate(node_cpu_seconds_total[5m]))`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: false,
				},
				{
					Signal:    graph.SignalMetric,
					Name:      "node_cpu_seconds_total",
					Labels:    []string{"job"},
					AllLabels: false,
				},
			},
		},
		{
			name: "binary op with scalar",
			expr: `http_requests_total{job="api"} > 10`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: true,
				},
			},
		},

		// 5. Functions: label_replace, label_join, histogram_quantile
		{
			name: "label_replace extracts destination and source labels with parenthesized arguments",
			expr: `label_replace(http_requests_total{job="api"}, ("service"), "$1", ("app"), "(.*)")`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"app", "job", "service"},
					AllLabels: true,
				},
			},
		},
		{
			name: "label_join extracts destination and all source labels with parenthesized arguments",
			expr: `label_join(http_requests_total, ("endpoint"), "-", ("method"), "path", "proto")`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"endpoint", "method", "path", "proto"},
					AllLabels: true,
				},
			},
		},
		{
			name: "histogram_quantile captures le label",
			expr: `histogram_quantile(0.95, sum by (le, job) (rate(http_request_duration_seconds_bucket[5m])))`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_request_duration_seconds_bucket",
					Labels:    []string{"job", "le"},
					AllLabels: false,
				},
			},
		},

		// 6. Subqueries and nested functions
		{
			name: "subquery unaggregated",
			expr: `rate(http_requests_total[5m])[30m:1m]`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					AllLabels: true,
				},
			},
		},
		{
			name: "subquery with aggregation",
			expr: `sum by (job) (rate(http_requests_total[5m]))[30m:1m]`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job"},
					AllLabels: false,
				},
			},
		},
		{
			name: "nested functions and subquery over time",
			expr: `avg_over_time(rate(http_requests_total{env="prod"}[5m])[1h:5m])`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"env"},
					AllLabels: true,
				},
			},
		},

		// 7. Merging multiple selectors for the same metric
		{
			name: "same metric referenced multiple times is merged cleanly",
			expr: `rate(http_requests_total{status="500"}[5m]) / rate(http_requests_total{job="api"}[5m])`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job", "status"},
					AllLabels: true,
				},
			},
		},
		{
			name: "same metric in aggregated and unaggregated branches preserves all labels",
			expr: `http_requests_total{job="api"} + sum by (status) (http_requests_total{status="500"})`,
			want: []graph.Ref{
				{
					Signal:    graph.SignalMetric,
					Name:      "http_requests_total",
					Labels:    []string{"job", "status"},
					AllLabels: true,
				},
			},
		},

		// 8. Expressions with no telemetry
		{
			name: "arithmetic constant expression",
			expr: `1 + 1`,
			want: []graph.Ref{},
		},
		{
			name: "time function",
			expr: `time()`,
			want: []graph.Ref{},
		},

		// 9. Error cases
		{
			name:    "empty expression",
			expr:    "",
			wantErr: true,
		},
		{
			name:    "invalid syntax",
			expr:    `rate(http_requests_total)`,
			wantErr: true,
		},
		{
			name:    "unclosed brace",
			expr:    `http_requests_total{job="api"`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Refs(tt.expr)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Refs(%q) error = %v, wantErr = %v", tt.expr, err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Refs(%q):\n got: %#v\nwant: %#v", tt.expr, got, tt.want)
			}
		})
	}
}
