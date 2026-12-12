package perses

import (
	"sort"
	"strings"
	"unicode"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/promql"
)

// varMetric is a sentinel substituted for a variable that may be a metric
// name. It is not a real metric. After parsing, refs that use it become a
// name pattern so telesift never invents a metric from a template variable.
const varMetric = "telesift_var"

// builtinRange is a valid PromQL range. Perses fills $interval,
// $__interval, $__interval_ms and $__rate_interval at request time.
// Grafana also uses $__range. The concrete duration does not change which
// series the query reads.
const builtinRange = "5m"

// exprRefs parses a dashboard expression. Variables are substituted first.
// A variable in metric position becomes NamePattern ".+". A parse failure
// counts as every metric.
func exprRefs(expr string) []graph.Ref {
	prepared, metricVar := prepareExpr(expr)
	refs, err := promql.Refs(prepared)
	if err != nil {
		return []graph.Ref{everyMetric()}
	}
	if !metricVar {
		return refs
	}
	if len(refs) == 0 {
		return []graph.Ref{everyMetric()}
	}
	out := make([]graph.Ref, len(refs))
	for i, ref := range refs {
		if ref.Name == varMetric || strings.Contains(ref.Name, varMetric) || strings.Contains(ref.NamePattern, varMetric) {
			ref.Name = ""
			ref.NamePattern = ".+"
		}
		ref.AllLabels = true
		out[i] = ref
	}
	return mergeRefs(nil, out...)
}

// prepareExpr rewrites dashboard variables so PromQL can parse the expression.
// Built-in interval variables become 5m. Inside a string, other variables
// become ".*" so the label matcher is kept and the metric name is not
// guessed. Outside a string they become varMetric and metricVar is set.
// "$$" is an escaped dollar. ${name:format} and [[name]] are accepted, the
// same forms the Grafana scanner rewrites.
func prepareExpr(expr string) (string, bool) {
	var b strings.Builder
	b.Grow(len(expr))
	metricVar := false
	var quote byte
	for i := 0; i < len(expr); {
		c := expr[i]
		if c == '$' && i+1 < len(expr) && expr[i+1] == '$' {
			b.WriteByte('$')
			i += 2
			continue
		}
		if quote != 0 {
			if c == '\\' && quote != '`' && i+1 < len(expr) {
				b.WriteByte(c)
				b.WriteByte(expr[i+1])
				i += 2
				continue
			}
			if c == quote {
				quote = 0
				b.WriteByte(c)
				i++
				continue
			}
			if name, n, ok := takeVar(expr[i:]); ok {
				if isBuiltin(name) {
					b.WriteString(builtinRange)
				} else {
					b.WriteString(".*")
				}
				i += n
				continue
			}
			b.WriteByte(c)
			i++
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			b.WriteByte(c)
			i++
			continue
		}
		if name, n, ok := takeVar(expr[i:]); ok {
			if isBuiltin(name) {
				b.WriteString(builtinRange)
			} else {
				b.WriteString(varMetric)
				metricVar = true
			}
			i += n
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), metricVar
}

func takeVar(s string) (string, int, bool) {
	if strings.HasPrefix(s, "${") {
		end := strings.IndexByte(s, '}')
		if end <= 2 {
			return "", 0, false
		}
		name := varBase(s[2:end])
		if name == "" {
			return "", 0, false
		}
		return name, end + 1, true
	}
	if strings.HasPrefix(s, "[[") {
		end := strings.Index(s, "]]")
		if end <= 2 {
			return "", 0, false
		}
		name := varBase(s[2:end])
		if name == "" {
			return "", 0, false
		}
		return name, end + 2, true
	}
	if len(s) > 1 && s[0] == '$' && s[1] != '$' && isIdentByte(s[1], true) {
		j := 1
		for j < len(s) && isIdentByte(s[j], false) {
			j++
		}
		return s[1:j], j, true
	}
	return "", 0, false
}

func varBase(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.IndexByte(name, ':'); i >= 0 {
		name = strings.TrimSpace(name[:i])
	}
	return name
}

func isIdentByte(c byte, first bool) bool {
	if c == '_' || (c < 128 && unicode.IsLetter(rune(c))) {
		return true
	}
	return !first && c >= '0' && c <= '9'
}

func isBuiltin(name string) bool {
	switch name {
	case "__rate_interval", "__interval", "__interval_ms", "__range", "interval":
		return true
	default:
		return false
	}
}

func legendLabels(format string) []string {
	var labels []string
	for i := 0; i < len(format); {
		start := strings.Index(format[i:], "{{")
		if start < 0 {
			break
		}
		start += i
		rest := format[start+2:]
		end := strings.Index(rest, "}}")
		if end < 0 {
			break
		}
		name := strings.TrimSpace(rest[:end])
		if name != "" && isLegendName(name) {
			labels = append(labels, name)
		}
		i = start + 2 + end + 2
	}
	if len(labels) == 0 {
		return nil
	}
	return union(nil, labels)
}

func isLegendName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isIdentByte(name[i], i == 0) {
			return false
		}
	}
	return true
}

func applyLabels(refs []graph.Ref, labels []string) []graph.Ref {
	if len(refs) == 0 || len(labels) == 0 {
		return refs
	}
	out := make([]graph.Ref, len(refs))
	for i, ref := range refs {
		ref.Labels = union(ref.Labels, labels)
		out[i] = ref
	}
	return out
}

func mergeRefs(base []graph.Ref, more ...graph.Ref) []graph.Ref {
	type key struct {
		name    string
		pattern string
	}
	order := make([]key, 0, len(base)+len(more))
	acc := map[key]graph.Ref{}
	add := func(ref graph.Ref) {
		k := key{ref.Name, ref.NamePattern}
		old, ok := acc[k]
		if !ok {
			order = append(order, k)
			acc[k] = ref
			return
		}
		if ref.AllLabels {
			old.AllLabels = true
		}
		if len(ref.Labels) > 0 {
			old.Labels = union(old.Labels, ref.Labels)
		}
		acc[k] = old
	}
	for _, ref := range base {
		add(ref)
	}
	for _, ref := range more {
		add(ref)
	}
	out := make([]graph.Ref, 0, len(order))
	for _, k := range order {
		out = append(out, acc[k])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].NamePattern < out[j].NamePattern
	})
	return out
}

func union(a, b []string) []string {
	seen := map[string]struct{}{}
	for _, s := range a {
		if s != "" {
			seen[s] = struct{}{}
		}
	}
	for _, s := range b {
		if s != "" {
			seen[s] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
