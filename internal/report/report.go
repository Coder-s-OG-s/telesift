// Package report turns a usage graph and its recommendations into the scan
// report: human-readable text for terminals, or JSON for scripts.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
)

// Format is an output format for the report.
type Format string

// Supported formats.
const (
	Text Format = "text"
	JSON Format = "json"
)

// ParseFormat validates a format name such as the value of a --format flag.
func ParseFormat(s string) (Format, error) {
	switch f := Format(strings.ToLower(s)); f {
	case Text, JSON:
		return f, nil
	default:
		return "", fmt.Errorf("report: unknown format %q (want %q or %q)", s, Text, JSON)
	}
}

// Report is the result of a scan.
type Report struct {
	Summary       Summary        `json:"summary"`
	UnusedMetrics []UnusedMetric `json:"unusedMetrics"`
	UnusedLabels  []UnusedLabel  `json:"unusedLabels"`
}

// Summary describes what was scanned.
type Summary struct {
	Metrics int   `json:"metrics"`
	Series  int64 `json:"series"`
	// Consumers counts consumers by kind.
	Consumers map[graph.ConsumerKind]int `json:"consumers"`
}

// UnusedMetric is a metric no consumer references.
type UnusedMetric struct {
	Metric string `json:"metric"`
	Series int64  `json:"series"`
}

// UnusedLabel is a label that no consumer of a used metric reads.
type UnusedLabel struct {
	Metric string `json:"metric"`
	Label  string `json:"label"`
	// Consumers is the number of consumers of the metric.
	Consumers int `json:"consumers"`
	// SeriesSaved is the estimated saving; 0 means not estimated.
	SeriesSaved int64 `json:"seriesSaved"`
}

// Build assembles a report from a graph and the recommendations made for it.
func Build(g *graph.Graph, recs []recommend.Recommendation) Report {
	r := Report{
		Summary:       Summary{Consumers: map[graph.ConsumerKind]int{}},
		UnusedMetrics: []UnusedMetric{},
		UnusedLabels:  []UnusedLabel{},
	}
	for _, m := range g.Metrics() {
		r.Summary.Metrics++
		r.Summary.Series += m.Series
	}
	for _, c := range g.Consumers() {
		r.Summary.Consumers[c.Kind]++
	}

	for _, rec := range recs {
		switch rec.Kind {
		case recommend.KindDropMetric:
			r.UnusedMetrics = append(r.UnusedMetrics, UnusedMetric{Metric: rec.Metric, Series: rec.SeriesSaved})
		case recommend.KindDropLabel:
			r.UnusedLabels = append(r.UnusedLabels, UnusedLabel{
				Metric:      rec.Metric,
				Label:       rec.Label,
				Consumers:   len(g.ConsumersOf(rec.Metric)),
				SeriesSaved: rec.SeriesSaved,
			})
		}
	}

	// Biggest savings first.
	sort.SliceStable(r.UnusedMetrics, func(i, j int) bool {
		a, b := r.UnusedMetrics[i], r.UnusedMetrics[j]
		if a.Series != b.Series {
			return a.Series > b.Series
		}
		return a.Metric < b.Metric
	})
	sort.SliceStable(r.UnusedLabels, func(i, j int) bool {
		a, b := r.UnusedLabels[i], r.UnusedLabels[j]
		if a.Metric != b.Metric {
			return a.Metric < b.Metric
		}
		return a.Label < b.Label
	})
	return r
}

// Write renders the report in the given format.
func Write(w io.Writer, r Report, f Format) error {
	switch f {
	case Text:
		return writeText(w, r)
	case JSON:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	default:
		return fmt.Errorf("report: unknown format %q", f)
	}
}

func writeText(w io.Writer, r Report) error {
	var b strings.Builder

	fmt.Fprintf(&b, "Scanned %s %s (%s active series)\n",
		commas(int64(r.Summary.Metrics)), plural(r.Summary.Metrics, "metric", "metrics"), commas(r.Summary.Series))
	fmt.Fprintf(&b, "Consumers found: %s\n", consumerSummary(r.Summary.Consumers))

	b.WriteString("\nUNUSED METRICS (no consumer found)\n")
	metrics := [][]string{{"METRIC", "SERIES"}}
	for _, m := range r.UnusedMetrics {
		metrics = append(metrics, []string{m.Metric, commas(m.Series)})
	}
	if err := writeTable(&b, metrics); err != nil {
		return err
	}

	b.WriteString("\nUNUSED LABELS (metric is used, label is not)\n")
	labels := [][]string{{"METRIC", "LABEL", "CONSUMERS", "SERIES SAVED"}}
	for _, l := range r.UnusedLabels {
		saved := "not estimated"
		if l.SeriesSaved > 0 {
			saved = commas(l.SeriesSaved)
		}
		labels = append(labels, []string{l.Metric, l.Label, strconv.Itoa(l.Consumers), saved})
	}
	if err := writeTable(&b, labels); err != nil {
		return err
	}

	_, err := io.WriteString(w, b.String())
	return err
}

// writeTable writes an indented, aligned table whose first row is the
// header. A table with no data rows prints "none" instead.
func writeTable(b *strings.Builder, rows [][]string) error {
	if len(rows) <= 1 {
		b.WriteString("  none\n")
		return nil
	}
	tw := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	for _, row := range rows {
		if _, err := io.WriteString(tw, "  "+strings.Join(row, "\t")+"\n"); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// kindOrder is the order consumer kinds are listed in; unknown kinds follow
// alphabetically.
var kindOrder = []graph.ConsumerKind{
	graph.KindDashboard, graph.KindAlertRule, graph.KindRecordingRule, graph.KindSLO, graph.KindQuery,
}

var kindNames = map[graph.ConsumerKind][2]string{
	graph.KindDashboard:     {"dashboard", "dashboards"},
	graph.KindAlertRule:     {"alert rule", "alert rules"},
	graph.KindRecordingRule: {"recording rule", "recording rules"},
	graph.KindSLO:           {"SLO", "SLOs"},
	graph.KindQuery:         {"query", "queries"},
}

func consumerSummary(counts map[graph.ConsumerKind]int) string {
	var kinds []graph.ConsumerKind
	seen := map[graph.ConsumerKind]bool{}
	for _, k := range kindOrder {
		if counts[k] > 0 {
			kinds = append(kinds, k)
			seen[k] = true
		}
	}
	var other []graph.ConsumerKind
	for k, n := range counts {
		if n > 0 && !seen[k] {
			other = append(other, k)
		}
	}
	sort.Slice(other, func(i, j int) bool { return other[i] < other[j] })
	kinds = append(kinds, other...)

	if len(kinds) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(kinds))
	for _, k := range kinds {
		names, ok := kindNames[k]
		if !ok {
			names = [2]string{string(k), string(k)}
		}
		parts = append(parts, fmt.Sprintf("%s %s", commas(int64(counts[k])), plural(counts[k], names[0], names[1])))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// commas formats n with thousands separators, for example 61200 as "61,200".
func commas(n int64) string {
	s := strconv.FormatInt(n, 10)
	sign := ""
	if n < 0 {
		sign, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return sign + s
}
