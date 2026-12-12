package report

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
)

var update = flag.Bool("update", false, "rewrite golden files in testdata/")

func sampleGraph(t *testing.T) *graph.Graph {
	t.Helper()
	g := graph.New()
	for _, m := range []graph.Metric{
		{Name: "http_requests_total", Series: 41200, Labels: map[string]int64{"pod": 400, "code": 5, "method": 4}},
		{Name: "http_client_request_size_bytes_bucket", Series: 61200},
		{Name: "go_gc_pauses_seconds_bucket", Series: 18400},
		{Name: "node_cpu_seconds_total", Series: 640},
	} {
		g.AddMetric(m)
	}
	consumers := []graph.Consumer{
		{ID: "promrules:alerts.yaml/http/HighErrorRate", Kind: graph.KindAlertRule, Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}},
		}},
		{ID: "grafana:http/panel/1", Kind: graph.KindDashboard, Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"method"}},
		}},
		{ID: "grafana:nodes/panel/2", Kind: graph.KindDashboard, Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "node_cpu_seconds_total", AllLabels: true},
		}},
		{ID: "sloth:checkout/availability", Kind: graph.KindSLO, Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}},
		}},
	}
	for _, c := range consumers {
		if err := g.AddConsumer(c); err != nil {
			t.Fatal(err)
		}
	}
	return g
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run `go test ./internal/report -update` to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from golden file:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestWriteGolden(t *testing.T) {
	g := sampleGraph(t)
	r := Build(g, recommend.Recommend(g))

	for _, tt := range []struct {
		format Format
		file   string
	}{
		{Text, "sample.txt"},
		{JSON, "sample.json"},
	} {
		t.Run(string(tt.format), func(t *testing.T) {
			var buf bytes.Buffer
			if err := Write(&buf, r, tt.format); err != nil {
				t.Fatal(err)
			}
			golden(t, tt.file, buf.Bytes())
		})
	}
}

func TestWriteEmptyGolden(t *testing.T) {
	g := graph.New()
	var buf bytes.Buffer
	if err := Write(&buf, Build(g, recommend.Recommend(g)), Text); err != nil {
		t.Fatal(err)
	}
	golden(t, "empty.txt", buf.Bytes())
}

func TestSeriesSavedText(t *testing.T) {
	g := graph.New()
	g.AddMetric(graph.Metric{Name: "http_requests_total", Series: 100, Labels: map[string]int64{"pod": 40, "code": 4}})
	if err := g.AddConsumer(graph.Consumer{
		ID:   "grafana:http/panel/1",
		Kind: graph.KindDashboard,
		Refs: []graph.Ref{{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"method"}}},
	}); err != nil {
		t.Fatal(err)
	}
	recs := recommend.ApplySeriesSaved(recommend.Recommend(g), g, map[recommend.SeriesKey]int64{
		{Metric: "http_requests_total", Label: "pod"}: 40,
	})
	var buf bytes.Buffer
	if err := Write(&buf, Build(g, recs), Text); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	if !strings.Contains(text, "http_requests_total  pod") || !strings.Contains(text, "60") {
		t.Fatalf("estimated saving missing:\n%s", text)
	}
	if !strings.Contains(text, "not estimated") {
		t.Fatalf("missing estimate was not labeled:\n%s", text)
	}
}

func TestWriteIsStable(t *testing.T) {
	g := sampleGraph(t)
	r := Build(g, recommend.Recommend(g))
	var a, b bytes.Buffer
	for _, buf := range []*bytes.Buffer{&a, &b} {
		if err := Write(buf, r, Text); err != nil {
			t.Fatal(err)
		}
	}
	if a.String() != b.String() {
		t.Error("two renders of the same report differ")
	}
}

func TestBuildOrdersUnusedMetricsBySeries(t *testing.T) {
	g := sampleGraph(t)
	r := Build(g, recommend.Recommend(g))
	if len(r.UnusedMetrics) != 2 {
		t.Fatalf("got %d unused metrics, want 2: %+v", len(r.UnusedMetrics), r.UnusedMetrics)
	}
	if r.UnusedMetrics[0].Series < r.UnusedMetrics[1].Series {
		t.Errorf("unused metrics not sorted by series, largest first: %+v", r.UnusedMetrics)
	}
}

func TestParseFormat(t *testing.T) {
	for in, want := range map[string]Format{"text": Text, "JSON": JSON} {
		got, err := ParseFormat(in)
		if err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseFormat("yaml"); err == nil {
		t.Error(`ParseFormat("yaml"): want error`)
	}
}

func TestCommas(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 61200: "61,200", 1234567: "1,234,567", -4500: "-4,500"} {
		if got := commas(n); got != want {
			t.Errorf("commas(%d) = %q, want %q", n, got, want)
		}
	}
}
