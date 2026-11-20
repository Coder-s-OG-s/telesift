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
