package recommend

import (
	"fmt"
	"regexp"
)

// DefaultProtect lists metrics that are never recommended for cuts, even when
// no dashboard, rule, SLO or query references them.
//
//   - up: the scrape health of every target. Prometheus generates it, and
//     people check it by hand during incidents.
//   - ALERTS, ALERTS_FOR_STATE: series Prometheus writes for active alerts.
//     Alertmanager integrations and dashboards built later depend on them.
//   - scrape_.*: per-target scrape statistics (duration, samples, series
//     added) that Prometheus generates. They are cheap and are the first
//     thing used to debug cardinality problems.
var DefaultProtect = []string{
	"up",
	"ALERTS",
	"ALERTS_FOR_STATE",
	"scrape_.*",
}

// Options configure the recommender.
type Options struct {
	// Protect lists metrics that are never recommended for cuts: neither
	// dropping the metric nor dropping any of its labels. Each entry is an
	// RE2 regular expression matched against the whole metric name, so a
	// plain name such as "up" matches exactly that metric.
	Protect []string
}

// DefaultOptions returns the options used by Recommend.
func DefaultOptions() Options {
	return Options{Protect: append([]string(nil), DefaultProtect...)}
}

// protector reports whether a metric is protected.
type protector []*regexp.Regexp

func newProtector(entries []string) (protector, error) {
	p := make(protector, 0, len(entries))
	for _, e := range entries {
		if e == "" {
			return nil, fmt.Errorf("recommend: empty protect entry")
		}
		re, err := regexp.Compile("^(?:" + e + ")$")
		if err != nil {
			return nil, fmt.Errorf("recommend: invalid protect entry %q: %w", e, err)
		}
		p = append(p, re)
	}
	return p, nil
}

func (p protector) matches(metric string) bool {
	for _, re := range p {
		if re.MatchString(metric) {
			return true
		}
	}
	return false
}
