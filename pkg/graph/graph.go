// Package graph holds the usage graph: the telemetry that exists (producers)
// and the consumers that depend on it.
//
// The graph only records facts. Deciding what is safe to cut is the job of
// package recommend.
package graph

import (
	"fmt"
	"regexp"
	"sort"
)

// Signal is the kind of telemetry a reference points at.
type Signal string

// Supported signals. Only metrics are handled in the MVP.
const (
	SignalMetric Signal = "metric"
	SignalLog    Signal = "log"
	SignalTrace  Signal = "trace"
)

// ConsumerKind describes what sort of thing reads telemetry.
type ConsumerKind string

// Known consumer kinds.
const (
	KindDashboard     ConsumerKind = "dashboard"
	KindAlertRule     ConsumerKind = "alert_rule"
	KindRecordingRule ConsumerKind = "recording_rule"
	KindSLO           ConsumerKind = "slo"
	KindQuery         ConsumerKind = "query"
)

// Ref is a reference from a consumer to a piece of telemetry.
//
// Exactly one of Name or NamePattern should be set. Scanners that cannot
// resolve a reference exactly (for example a PromQL selector such as
// {__name__=~"http_.*"}) must set NamePattern and AllLabels rather than guess.
// When in doubt, a scanner should over-report usage: a missed saving is fine,
// a silenced alert is not.
type Ref struct {
	Signal Signal `json:"signal"`
	// Name is the exact metric name.
	Name string `json:"name,omitempty"`
	// NamePattern is an RE2 regular expression matched against the whole
	// metric name. An invalid pattern matches every metric.
	NamePattern string `json:"namePattern,omitempty"`
	// Labels are the labels the consumer reads (filters, group-by, legends).
	Labels []string `json:"labels,omitempty"`
	// AllLabels means the consumer may depend on any label, for example a
	// panel that shows raw series.
	AllLabels bool `json:"allLabels,omitempty"`
}

// matches reports whether the reference points at the named metric.
func (r Ref) matches(metric string) bool {
	if r.Name != "" {
		return r.Name == metric
	}
	if r.NamePattern == "" {
		return false
	}
	re, err := regexp.Compile("^(?:" + r.NamePattern + ")$")
	if err != nil {
		// Golden rule: if we cannot tell, count it as used.
		return true
	}
	return re.MatchString(metric)
}

// Consumer is anything that reads telemetry.
type Consumer struct {
	// ID is unique across the graph, e.g. "grafana:dashboard/abc123/panel/4".
	ID   string       `json:"id"`
	Kind ConsumerKind `json:"kind"`
	// Source is the name of the scanner that found the consumer.
	Source string `json:"source"`
	Refs   []Ref  `json:"refs"`
}

// MetricType is the kind of a metric, as its exporter declares it.
type MetricType string

// Metric types. An empty MetricType means the type is unknown.
const (
	TypeCounter   MetricType = "counter"
	TypeGauge     MetricType = "gauge"
	TypeHistogram MetricType = "histogram"
	TypeSummary   MetricType = "summary"
)

// Metric is one metric as seen by the producer inventory.
type Metric struct {
	Name string `json:"name"`
	// Type is the metric's type, or empty when the inventory doesn't know it.
	Type MetricType `json:"type,omitempty"`
	// Series is the number of active series.
	Series int64 `json:"series"`
	// Labels maps each label name to its number of distinct values.
	Labels map[string]int64 `json:"labels,omitempty"`
}

// Graph links metrics to the consumers that reference them.
// It is not safe for concurrent use.
type Graph struct {
	metrics   map[string]Metric
	consumers map[string]Consumer
}

// New returns an empty graph.
func New() *Graph {
	return &Graph{
		metrics:   map[string]Metric{},
		consumers: map[string]Consumer{},
	}
}

// AddMetric records a metric. A later call with the same name replaces it.
func (g *Graph) AddMetric(m Metric) {
	g.metrics[m.Name] = m
}

// AddConsumer records a consumer. Consumer IDs must be unique.
func (g *Graph) AddConsumer(c Consumer) error {
	if c.ID == "" {
		return fmt.Errorf("graph: consumer has empty ID")
	}
	if _, ok := g.consumers[c.ID]; ok {
		return fmt.Errorf("graph: duplicate consumer ID %q", c.ID)
	}
	g.consumers[c.ID] = c
	return nil
}

// Metrics returns all metrics sorted by name.
func (g *Graph) Metrics() []Metric {
	out := make([]Metric, 0, len(g.metrics))
	for _, m := range g.metrics {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Consumers returns all consumers sorted by ID.
func (g *Graph) Consumers() []Consumer {
	out := make([]Consumer, 0, len(g.consumers))
	for _, c := range g.consumers {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ConsumersOf returns the consumers that reference the metric, sorted by ID.
func (g *Graph) ConsumersOf(metric string) []Consumer {
	var out []Consumer
	for _, c := range g.Consumers() {
		if c.References(metric) {
			out = append(out, c)
		}
	}
	return out
}

// LabelsUsed returns the set of labels of the metric that any consumer reads.
// all is true when at least one consumer may depend on every label; in that
// case the set is not meaningful.
func (g *Graph) LabelsUsed(metric string) (labels map[string]bool, all bool) {
	labels = map[string]bool{}
	for _, c := range g.consumers {
		ls, cAll := c.LabelsFor(metric)
		if cAll {
			return labels, true
		}
		for _, l := range ls {
			labels[l] = true
		}
	}
	return labels, false
}

// Metric returns the metric with the given name, if the inventory saw it.
func (g *Graph) Metric(name string) (Metric, bool) {
	m, ok := g.metrics[name]
	return m, ok
}

// References reports whether the consumer references the metric.
func (c Consumer) References(metric string) bool {
	for _, r := range c.Refs {
		if r.Signal == SignalMetric && r.matches(metric) {
			return true
		}
	}
	return false
}

// LabelsFor returns the sorted labels of the metric that this consumer reads.
// all is true when the consumer may depend on every label (an AllLabels or
// pattern reference); the list is then not meaningful.
func (c Consumer) LabelsFor(metric string) (labels []string, all bool) {
	seen := map[string]bool{}
	for _, r := range c.Refs {
		if r.Signal != SignalMetric || !r.matches(metric) {
			continue
		}
		if r.AllLabels || r.NamePattern != "" {
			return nil, true
		}
		for _, l := range r.Labels {
			if !seen[l] {
				seen[l] = true
				labels = append(labels, l)
			}
		}
	}
	sort.Strings(labels)
	return labels, false
}
