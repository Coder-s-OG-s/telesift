package recommend

import (
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// protectGraph has unused metrics, plus one used metric with an unread label.
func protectGraph(t *testing.T) *graph.Graph {
	t.Helper()
	g := graph.New()
	for _, m := range []graph.Metric{
		{Name: "up", Series: 10},
		{Name: "ALERTS", Series: 3},
		{Name: "scrape_duration_seconds", Series: 10},
		{Name: "team_cache_hits_total", Series: 40},
		{Name: "team_cache_misses_total", Series: 40},
		{Name: "unused_metric", Series: 7},
		{Name: "http_requests_total", Series: 100, Labels: map[string]int64{"pod": 50, "code": 5}},
	} {
		g.AddMetric(m)
	}
	if err := g.AddConsumer(graph.Consumer{ID: "alert/HighErrorRate", Kind: graph.KindAlertRule, Refs: []graph.Ref{
		{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}},
	}}); err != nil {
		t.Fatal(err)
	}
	return g
}

func recommendedMetrics(recs []Recommendation) map[string]bool {
	out := map[string]bool{}
	for _, r := range recs {
		out[r.Metric] = true
	}
	return out
}

func TestDefaultProtect(t *testing.T) {
	got := recommendedMetrics(Recommend(protectGraph(t)))

	for _, name := range []string{"up", "ALERTS", "scrape_duration_seconds"} {
		if got[name] {
			t.Errorf("%s is protected by default but was recommended", name)
		}
	}
	if !got["unused_metric"] {
		t.Error("unused_metric is not protected and should be recommended")
	}
}

func TestProtectByNameAndPattern(t *testing.T) {
	recs, err := WithOptions(protectGraph(t), Options{
		Protect: []string{"unused_metric", "team_cache_.*", "http_requests_total"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := recommendedMetrics(recs)

	for _, name := range []string{"unused_metric", "team_cache_hits_total", "team_cache_misses_total"} {
		if got[name] {
			t.Errorf("%s is protected but was recommended", name)
		}
	}
	// Protecting a metric also protects its labels.
	if got["http_requests_total"] {
		t.Error("http_requests_total is protected, but a label drop was recommended for it")
	}
	// Defaults are replaced, not merged, when Protect is set.
	if !got["up"] {
		t.Error("up is not in this protect list and should be recommended")
	}
}

func TestProtectMatchesWholeName(t *testing.T) {
	recs, err := WithOptions(protectGraph(t), Options{Protect: []string{"unused"}})
	if err != nil {
		t.Fatal(err)
	}
	if !recommendedMetrics(recs)["unused_metric"] {
		t.Error(`"unused" must not match "unused_metric": entries match the whole name`)
	}
}

func TestProtectInvalidEntry(t *testing.T) {
	for _, entry := range []string{"", "(unclosed"} {
		if _, err := WithOptions(protectGraph(t), Options{Protect: []string{entry}}); err == nil {
			t.Errorf("protect entry %q: want error", entry)
		}
	}
}

func TestDefaultOptionsCopiesList(t *testing.T) {
	opts := DefaultOptions()
	opts.Protect[0] = "changed"
	if DefaultProtect[0] == "changed" {
		t.Error("changing DefaultOptions().Protect must not change DefaultProtect")
	}
}
