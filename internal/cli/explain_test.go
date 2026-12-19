package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// writeGraph saves a small graph to a temporary file and returns its path.
func writeGraph(t *testing.T) string {
	t.Helper()
	g := graph.New()
	g.AddMetric(graph.Metric{Name: "http_requests_total", Type: graph.TypeCounter, Series: 100, Labels: map[string]int64{"pod": 50, "code": 5}})
	g.AddMetric(graph.Metric{Name: "unused_metric", Series: 7})
	g.AddMetric(graph.Metric{Name: "up", Series: 3})
	for _, c := range []graph.Consumer{
		{ID: "promrules:alerts.yaml/http/HighErrorRate", Kind: graph.KindAlertRule, Source: "promrules", Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}},
		}},
		{ID: "grafana:http/panel/1", Kind: graph.KindDashboard, Source: "grafana", Refs: []graph.Ref{
			{Signal: graph.SignalMetric, NamePattern: "http_.*"},
		}},
		{ID: "grafana:recorded/panel/2", Kind: graph.KindDashboard, Source: "grafana", Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "job:requests:rate5m"},
		}},
	} {
		if err := g.AddConsumer(c); err != nil {
			t.Fatal(err)
		}
	}

	path := filepath.Join(t.TempDir(), "graph.json")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteJSON(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExplainUsedMetric(t *testing.T) {
	out, err := run(t, "explain", "http_requests_total", "--from", writeGraph(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Type:      counter",
		"Series:    100",
		"Consumers: 2",
		"promrules:alerts.yaml/http/HighErrorRate  alert_rule  promrules  code",
		"grafana:http/panel/1",
		"all",
		"telesift will keep it",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output is missing %q:\n%s", want, out)
		}
	}
}

func TestExplainUnusedMetric(t *testing.T) {
	out, err := run(t, "explain", "unused_metric", "--from", writeGraph(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Consumers: 0") || !strings.Contains(out, "drop-metric-unused-metric would drop it (7 series)") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestExplainProtectedMetric(t *testing.T) {
	out, err := run(t, "explain", "up", "--from", writeGraph(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "it is protected") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestExplainMetricOnlyConsumersKnow(t *testing.T) {
	out, err := run(t, "explain", "job:requests:rate5m", "--from", writeGraph(t))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "unknown (no inventory saw this metric)") || !strings.Contains(out, "Consumers: 1") {
		t.Errorf("unexpected output:\n%s", out)
	}
}

func TestExplainErrors(t *testing.T) {
	path := writeGraph(t)
	tests := map[string][]string{
		"unknown metric":   {"explain", "no_such_metric", "--from", path},
		"missing --from":   {"explain", "up"},
		"missing file":     {"explain", "up", "--from", filepath.Join(t.TempDir(), "nope.json")},
		"too many args":    {"explain", "a", "b", "--from", path},
		"missing argument": {"explain", "--from", path},
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := run(t, args...); err == nil {
				t.Errorf("telesift %s: want error", strings.Join(args, " "))
			}
		})
	}
}
