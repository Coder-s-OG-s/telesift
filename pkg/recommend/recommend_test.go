package recommend

import (
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestRecommend(t *testing.T) {
	g := graph.New()
	g.AddMetric(graph.Metric{Name: "http_requests_total", Series: 100, Labels: map[string]int64{"pod": 50, "code": 5}})
	g.AddMetric(graph.Metric{Name: "node_cpu_seconds_total", Series: 30, Labels: map[string]int64{"cpu": 8}})
	g.AddMetric(graph.Metric{Name: "unused_metric", Series: 7})

	consumers := []graph.Consumer{
		{ID: "alert/HighErrorRate", Kind: graph.KindAlertRule, Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}},
		}},
		{ID: "dash/nodes", Kind: graph.KindDashboard, Refs: []graph.Ref{
			{Signal: graph.SignalMetric, Name: "node_cpu_seconds_total", AllLabels: true},
		}},
	}
	for _, c := range consumers {
		if err := g.AddConsumer(c); err != nil {
			t.Fatal(err)
		}
	}

	got := Recommend(g)
	want := []Recommendation{
		{ID: "drop-label-http-requests-total-pod", Kind: KindDropLabel, Metric: "http_requests_total", Label: "pod"},
		{ID: "drop-metric-unused-metric", Kind: KindDropMetric, Metric: "unused_metric", SeriesSaved: 7},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d recommendations, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.ID != w.ID || g.Kind != w.Kind || g.Metric != w.Metric || g.Label != w.Label || g.SeriesSaved != w.SeriesSaved {
			t.Errorf("recommendation %d = %+v, want %+v", i, g, w)
		}
		if g.Reason == "" {
			t.Errorf("recommendation %d has no reason", i)
		}
	}
}

func TestRecommendNeverCutsReferencedMetrics(t *testing.T) {
	g := graph.New()
	g.AddMetric(graph.Metric{Name: "slo_metric", Series: 10})
	if err := g.AddConsumer(graph.Consumer{ID: "slo/checkout", Kind: graph.KindSLO, Refs: []graph.Ref{
		{Signal: graph.SignalMetric, Name: "slo_metric"},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, r := range Recommend(g) {
		if r.Kind == KindDropMetric {
			t.Errorf("recommended dropping a referenced metric: %+v", r)
		}
	}
}

func TestSlug(t *testing.T) {
	tests := map[string]string{
		"http_requests_total": "http-requests-total",
		"Weird..Name__":       "weird-name",
		"k8s.pod.cpu":         "k8s-pod-cpu",
	}
	for in, want := range tests {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}
