package recommend

import (
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

func TestSeriesSaved(t *testing.T) {
	saved, ok := SeriesSaved(100, 40)
	if !ok || saved != 60 {
		t.Fatalf("saving: %d %v", saved, ok)
	}
	saved, ok = SeriesSaved(100, 100)
	if !ok || saved != 0 {
		t.Fatalf("no saving: %d %v", saved, ok)
	}
	if _, ok := SeriesSaved(100, 101); ok {
		t.Fatal("remaining above current was accepted")
	}
	if _, ok := SeriesSaved(0, 0); ok {
		t.Fatal("unknown current series was accepted")
	}
	if _, ok := SeriesSaved(10, -1); ok {
		t.Fatal("negative remaining was accepted")
	}
}

func TestApplySeriesSaved(t *testing.T) {
	g := graph.New()
	g.AddMetric(graph.Metric{Name: "http_requests_total", Series: 100, Labels: map[string]int64{"pod": 50, "code": 4}})
	g.AddMetric(graph.Metric{Name: "unused_metric", Series: 7})
	recs := []Recommendation{
		{ID: "drop-label-http-requests-total-pod", Kind: KindDropLabel, Metric: "http_requests_total", Label: "pod"},
		{ID: "drop-label-http-requests-total-code", Kind: KindDropLabel, Metric: "http_requests_total", Label: "code"},
		{ID: "drop-metric-unused-metric", Kind: KindDropMetric, Metric: "unused_metric", SeriesSaved: 7},
	}
	got := ApplySeriesSaved(recs, g, map[SeriesKey]int64{
		{Metric: "http_requests_total", Label: "pod"}:  40,
		{Metric: "http_requests_total", Label: "code"}: 1000,
	})
	if recs[0].SeriesSaved != 0 {
		t.Fatal("input recommendation was modified")
	}
	if got[0].SeriesSaved != 60 {
		t.Fatalf("pod saving: %+v", got[0])
	}
	if got[1].SeriesSaved != 0 {
		t.Fatalf("impossible saving was stored: %+v", got[1])
	}
	if got[2].SeriesSaved != 7 {
		t.Fatalf("metric saving changed: %+v", got[2])
	}

	missing := ApplySeriesSaved(recs, g, nil)
	if missing[0].SeriesSaved != 0 || missing[2].SeriesSaved != 7 {
		t.Fatalf("missing estimates: %+v", missing)
	}
}

func TestDropLabelQuery(t *testing.T) {
	q, err := DropLabelQuery("http_requests_total", "pod")
	if err != nil || q != `count(count without (pod) ({__name__="http_requests_total"}))` {
		t.Fatalf("query: %s %v", q, err)
	}
	q, err = DropLabelQuery("job:requests:rate5m", "le")
	if err != nil || q == "" {
		t.Fatalf("recording rule: %s %v", q, err)
	}
	if _, err := DropLabelQuery("up;drop", "pod"); err == nil {
		t.Fatal("bad metric name was accepted")
	}
	if _, err := DropLabelQuery("up", "pod-name"); err == nil {
		t.Fatal("bad label name was accepted")
	}
}
