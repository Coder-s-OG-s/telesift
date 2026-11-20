package promrules

import (
	"regexp"
	"strings"
)

var (
	labelsDot    = regexp.MustCompile(`\$labels\.([A-Za-z_][A-Za-z0-9_]*)`)
	labelsIndex  = regexp.MustCompile(`index\s+\$labels\s+["']([^"']+)["']`)
	externalDot  = regexp.MustCompile(`\$externalLabels\.([A-Za-z_][A-Za-z0-9_]*)`)
	dotLabelsDot = regexp.MustCompile(`\.Labels\.([A-Za-z_][A-Za-z0-9_]*)`)
	// query, graphLink and tableLink are Prometheus alert template functions.
	// Their argument is PromQL, which the rule reads even when expr does not.
	templateCall = regexp.MustCompile(`(?:^|[^.\w$])(query|graphLink|tableLink)\b`)
)

// templateLabels reads label names out of Prometheus alert templates.
// all is true when a template mentions the label set without naming every
// label, for example {{ $labels }}.
func templateLabels(texts ...string) (labels []string, all bool) {
	seen := map[string]struct{}{}
	for _, text := range texts {
		if text == "" {
			continue
		}
		for _, re := range []*regexp.Regexp{labelsDot, labelsIndex, externalDot, dotLabelsDot} {
			for _, match := range re.FindAllStringSubmatch(text, -1) {
				seen[match[1]] = struct{}{}
			}
		}
		stripped := labelsDot.ReplaceAllString(text, "")
		stripped = labelsIndex.ReplaceAllString(stripped, "")
		stripped = externalDot.ReplaceAllString(stripped, "")
		stripped = dotLabelsDot.ReplaceAllString(stripped, "")
		if strings.Contains(stripped, "$labels") || strings.Contains(stripped, ".Labels") {
			all = true
		}
	}
	labels = make([]string, 0, len(seen))
	for label := range seen {
		labels = append(labels, label)
	}
	return labels, all
}

// templateQueries returns PromQL passed to query, graphLink, or tableLink.
// all is true when a call is present but its argument is not a string literal,
// so the expression cannot be read exactly.
func templateQueries(texts ...string) (exprs []string, all bool) {
	seen := map[string]struct{}{}
	for _, text := range texts {
		for _, action := range templateActions(text) {
			rest := action
			for {
				loc := templateCall.FindStringSubmatchIndex(rest)
				if loc == nil {
					break
				}
				after := strings.TrimLeft(rest[loc[1]:], " \t\r\n")
				expr, ok := takeString(after)
				if !ok {
					all = true
				} else if _, dup := seen[expr]; !dup {
					seen[expr] = struct{}{}
					exprs = append(exprs, expr)
				}
				rest = rest[loc[1]:]
			}
		}
	}
	return exprs, all
}

func templateActions(text string) []string {
	var out []string
	for {
		i := strings.Index(text, "{{")
		if i < 0 {
			break
		}
		text = text[i+2:]
		j := strings.Index(text, "}}")
		if j < 0 {
			out = append(out, text)
			break
		}
		out = append(out, text[:j])
		text = text[j+2:]
	}
	return out
}

func takeString(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	switch s[0] {
	case '`':
		end := strings.IndexByte(s[1:], '`')
		if end < 0 {
			return "", false
		}
		return s[1 : 1+end], true
	case '"':
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			switch s[i] {
			case '\\':
				if i+1 >= len(s) {
					return "", false
				}
				b.WriteByte(s[i+1])
				i++
			case '"':
				return b.String(), true
			default:
				b.WriteByte(s[i])
			}
		}
	}
	return "", false
}
