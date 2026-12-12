package recommend

import (
	"fmt"
	"regexp"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// SeriesKey identifies one label on one metric.
type SeriesKey struct {
	Metric string
	Label  string
}

// SeriesSaved is current series minus the series left after dropping label.
// remaining is the result of count(count without (label) (metric)).
// ok is false when the saving cannot be computed. Callers leave SeriesSaved
// at 0 in that case, and the report prints "not estimated".
func SeriesSaved(current, remaining int64) (saved int64, ok bool) {
	if current <= 0 || remaining < 0 || remaining > current {
		return 0, false
	}
	return current - remaining, true
}

// ApplySeriesSaved fills SeriesSaved on drop_label recommendations.
// remaining maps a metric and label to count(count without (label) (metric)).
// A missing pair, or a pair that cannot be computed, stays 0.
// The input slice is not modified.
//
// The query is not run here. A scan should run DropLabelQuery only for
// labels that are already safe to drop, so Prometheus is not asked about
// every label of every metric.
func ApplySeriesSaved(recs []Recommendation, g *graph.Graph, remaining map[SeriesKey]int64) []Recommendation {
	series := map[string]int64{}
	if g != nil {
		for _, m := range g.Metrics() {
			series[m.Name] = m.Series
		}
	}
	out := make([]Recommendation, len(recs))
	for i, rec := range recs {
		out[i] = rec
		if rec.Kind != KindDropLabel {
			continue
		}
		n, ok := remaining[SeriesKey{Metric: rec.Metric, Label: rec.Label}]
		if !ok {
			continue
		}
		saved, ok := SeriesSaved(series[rec.Metric], n)
		if !ok {
			continue
		}
		out[i].SeriesSaved = saved
	}
	return out
}

// DropLabelQuery is the Prometheus query for the series left after dropping
// label from metric: count(count without (label) ({__name__="metric"})).
func DropLabelQuery(metric, label string) (string, error) {
	if !metricName.MatchString(metric) || !labelName.MatchString(label) {
		return "", fmt.Errorf("recommend: %q or %q is not a prometheus name", metric, label)
	}
	return fmt.Sprintf("count(count without (%s) ({__name__=%q}))", label, metric), nil
}

var (
	metricName = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
	labelName  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)
