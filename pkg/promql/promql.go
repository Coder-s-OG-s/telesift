// Package promql extracts telemetry references (metrics and labels) from
// PromQL expressions.
//
// Scanners for dashboards, alerting rules, recording rules, SLOs and query logs
// use package promql to turn PromQL expressions into graph.Ref values.
package promql

import (
	"sort"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// Refs returns the telemetry an expression depends on.
//
// For each metric selector in the expression, it determines:
//   - The metric name (Ref.Name) or pattern (Ref.NamePattern).
//   - The labels read by matchers, aggregations (by/without), binary operations
//     (on/ignoring/group_left/group_right), and functions (label_replace/label_join).
//   - Whether unaggregated labels are retained (Ref.AllLabels).
//
// When in doubt, it follows the golden rule: count it as used.
// If the expression cannot be parsed, an error is returned so callers can treat
// the consumer as depending on everything.
func Refs(expr string) ([]graph.Ref, error) {
	parsed, err := NewParser().ParseExpr(expr)
	if err != nil {
		return nil, err
	}

	builder := newRefBuilder()
	v := &astVisitor{builder: builder}
	if err := parser.Walk(v, parsed, nil); err != nil {
		return nil, err
	}

	return builder.build(), nil
}

// NewParser returns the PromQL parser telesift uses everywhere. It accepts
// every feature a Prometheus server can be configured to allow, such as
// limitk and info(). telesift only reads expressions, so a query that only
// parses with a feature flag should still be understood rather than fall
// back to "uses everything". Scanners that parse PromQL through another
// library, such as rulefmt, pass this parser in.
func NewParser() parser.Parser {
	return parser.NewParser(parser.Options{
		EnableExperimentalFunctions:  true,
		ExperimentalDurationExpr:     true,
		EnableExtendedRangeSelectors: true,
		EnableBinopFillModifiers:     true,
	})
}

type metricRefKey struct {
	name        string
	namePattern string
}

type refAccumulator struct {
	name        string
	namePattern string
	labels      map[string]bool
	allLabels   bool
}

type refBuilder struct {
	refs map[metricRefKey]*refAccumulator
}

func newRefBuilder() *refBuilder {
	return &refBuilder{
		refs: make(map[metricRefKey]*refAccumulator),
	}
}

func (b *refBuilder) add(name, namePattern string, lbls []string, allLabels bool) {
	key := metricRefKey{name: name, namePattern: namePattern}
	acc, ok := b.refs[key]
	if !ok {
		acc = &refAccumulator{
			name:        name,
			namePattern: namePattern,
			labels:      make(map[string]bool),
		}
		b.refs[key] = acc
	}
	if allLabels {
		acc.allLabels = true
	}
	for _, l := range lbls {
		acc.labels[l] = true
	}
}

func (b *refBuilder) build() []graph.Ref {
	out := make([]graph.Ref, 0, len(b.refs))
	for _, acc := range b.refs {
		var lbls []string
		for l := range acc.labels {
			lbls = append(lbls, l)
		}
		sort.Strings(lbls)

		ref := graph.Ref{
			Signal:      graph.SignalMetric,
			Name:        acc.name,
			NamePattern: acc.namePattern,
			Labels:      lbls,
			AllLabels:   acc.allLabels,
		}
		out = append(out, ref)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].NamePattern < out[j].NamePattern
	})

	return out
}

type astVisitor struct {
	builder *refBuilder
}

func (v *astVisitor) Visit(node parser.Node, path []parser.Node) (parser.Visitor, error) {
	if node == nil {
		return nil, nil
	}

	// info(v) with no selector joins labels from target_info, a metric the
	// expression never names. It must still count as used.
	if call, ok := node.(*parser.Call); ok && call.Func != nil && call.Func.Name == "info" && len(call.Args) == 1 {
		v.builder.add("target_info", "", nil, true)
	}

	vs, ok := node.(*parser.VectorSelector)
	if !ok {
		return v, nil
	}

	var (
		metricName  string
		namePattern string
		readLabels  []string
	)

	// 1. Extract metric name or pattern, and selector matchers.
	for _, m := range vs.LabelMatchers {
		if m.Name == model.MetricNameLabel {
			switch m.Type {
			case labels.MatchEqual:
				metricName = m.Value
			case labels.MatchRegexp:
				namePattern = m.Value
			default:
				// Negative matchers (!= or !~) can match any metric.
				// By the golden rule, match everything.
				namePattern = ".+"
			}
		} else {
			readLabels = append(readLabels, m.Name)
		}
	}

	// If no __name__ matcher was provided, use vs.Name if present.
	if metricName == "" && namePattern == "" {
		if vs.Name != "" {
			metricName = vs.Name
		} else {
			// A selector with no name at all ({job="api"}) matches every metric.
			namePattern = ".+"
		}
	}

	// Exactly one of Name or NamePattern must be set.
	if namePattern != "" {
		metricName = ""
	}

	// 2. Walk ancestor path to collect labels and check aggregation status.
	// path runs from the root down to the selector's parent, so the last
	// aggregation seen is the one closest to the selector. That one decides:
	// in sum by (job) (count by (job, instance) (x)), x is read by count.
	isAggregated := false
	joinRequiresAllLabels := false
	for _, ancestor := range path {
		switch n := ancestor.(type) {
		case *parser.AggregateExpr:
			readLabels = append(readLabels, n.Grouping...)
			if n.Op == parser.COUNT_VALUES {
				if val := extractStringLiteral(n.Param); val != "" {
					readLabels = append(readLabels, val)
				}
			}
			// Only sum and group give the same result when other labels are
			// aggregated away first, so only they narrow the labels read to
			// their by (...) list. count, avg, min, max, stddev, stdvar,
			// quantile and count_values depend on how many series are in each
			// group; topk, bottomk and limitk keep every label; without (...)
			// keeps all other labels. Anything not listed here, including
			// aggregations added to PromQL later, reads every label.
			isAggregated = !n.Without && (n.Op == parser.SUM || n.Op == parser.GROUP)

		case *parser.BinaryExpr:
			if n.VectorMatching != nil {
				if n.VectorMatching.On {
					readLabels = append(readLabels, n.VectorMatching.MatchingLabels...)
				} else {
					// A vector join without on(...) or with ignoring(...) matches on
					// all (or all other) labels of both sides. The join itself
					// requires all labels to pair series correctly.
					joinRequiresAllLabels = true
				}
				readLabels = append(readLabels, n.VectorMatching.Include...)
			}

		case *parser.Call:
			if n.Func != nil {
				switch n.Func.Name {
				case "label_replace":
					if len(n.Args) >= 4 {
						if dst := extractStringLiteral(n.Args[1]); dst != "" {
							readLabels = append(readLabels, dst)
						}
						if src := extractStringLiteral(n.Args[3]); src != "" {
							readLabels = append(readLabels, src)
						}
					}
				case "label_join":
					if len(n.Args) >= 4 {
						if dst := extractStringLiteral(n.Args[1]); dst != "" {
							readLabels = append(readLabels, dst)
						}
						for _, arg := range n.Args[3:] {
							if src := extractStringLiteral(arg); src != "" {
								readLabels = append(readLabels, src)
							}
						}
					}
				case "histogram_quantile":
					readLabels = append(readLabels, "le")
				}
			}
		}
	}

	allLabels := !isAggregated || joinRequiresAllLabels || namePattern != ""

	v.builder.add(metricName, namePattern, readLabels, allLabels)
	return v, nil
}

// extractStringLiteral unwraps any parenthesized expressions to find the
// underlying string literal value.
func extractStringLiteral(expr parser.Expr) string {
	for {
		switch e := expr.(type) {
		case *parser.ParenExpr:
			expr = e.Expr
		case *parser.StringLiteral:
			return e.Val
		default:
			return ""
		}
	}
}
