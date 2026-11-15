// Package recommend turns a usage graph into suggested cuts.
//
// Every recommendation must be backed by evidence from the graph. The
// recommender never suggests cutting telemetry that any consumer references.
package recommend

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// Kind is the type of change being recommended.
type Kind string

// Recommendation kinds.
const (
	// KindDropMetric drops a metric that no consumer references.
	KindDropMetric Kind = "drop_metric"
	// KindDropLabel aggregates away a label that no consumer of a used
	// metric reads.
	KindDropLabel Kind = "drop_label"
)

// Recommendation is one suggested cut.
type Recommendation struct {
	// ID is stable for the same input and safe to use in file names.
	ID     string `json:"id"`
	Kind   Kind   `json:"kind"`
	Metric string `json:"metric"`
	Label  string `json:"label,omitempty"`
	// SeriesSaved is the estimated number of series removed. Zero means the
	// saving has not been estimated yet.
	SeriesSaved int64 `json:"seriesSaved"`
	// Reason explains, in plain words, why the cut is considered safe.
	Reason string `json:"reason"`
}

// Recommend returns the safe cuts for g with DefaultOptions, sorted by kind,
// metric and label.
func Recommend(g *graph.Graph) []Recommendation {
	recs, err := WithOptions(g, DefaultOptions())
	if err != nil {
		// DefaultProtect is fixed and covered by tests, so this cannot happen.
		panic(err)
	}
	return recs
}

// WithOptions returns the safe cuts for g, sorted by kind, metric and label.
// It returns an error if a protect entry is not a valid pattern, rather than
// running without it.
func WithOptions(g *graph.Graph, opts Options) ([]Recommendation, error) {
	protected, err := newProtector(opts.Protect)
	if err != nil {
		return nil, err
	}

	var out []Recommendation
	for _, m := range g.Metrics() {
		if protected.matches(m.Name) {
			continue
		}
		if len(g.ConsumersOf(m.Name)) == 0 {
			out = append(out, Recommendation{
				ID:          "drop-metric-" + slug(m.Name),
				Kind:        KindDropMetric,
				Metric:      m.Name,
				SeriesSaved: m.Series,
				Reason:      "no dashboard, rule, SLO or query references this metric",
			})
			continue
		}

		used, all := g.LabelsUsed(m.Name)
		if all {
			continue
		}
		for label := range m.Labels {
			if used[label] {
				continue
			}
			out = append(out, Recommendation{
				ID:     fmt.Sprintf("drop-label-%s-%s", slug(m.Name), slug(label)),
				Kind:   KindDropLabel,
				Metric: m.Name,
				Label:  label,
				Reason: fmt.Sprintf("the metric is used, but none of its %d consumers read the %q label", len(g.ConsumersOf(m.Name)), label),
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Metric != b.Metric {
			return a.Metric < b.Metric
		}
		return a.Label < b.Label
	})
	return out, nil
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug lower-cases s and replaces runs of other characters with a dash.
func slug(s string) string {
	return strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
}
