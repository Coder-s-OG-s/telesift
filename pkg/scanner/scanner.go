// Package scanner defines the interface for consumer scanners.
//
// A consumer scanner reads one source of telemetry usage (dashboards, alert
// rules, recording rules, SLO specs, query logs) and reports each consumer
// with the telemetry it references. Concrete scanners live in sub-packages,
// one per source, for example scanner/promrules or scanner/grafana.
//
// The golden rule for every scanner: when in doubt, count it as used. If a
// reference cannot be resolved exactly, report a pattern or AllLabels rather
// than leaving it out.
package scanner

import (
	"context"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// Scanner finds consumers and reports what telemetry each one references.
type Scanner interface {
	// Name is a short, unique identifier such as "promrules" or "grafana".
	Name() string
	// Scan returns every consumer found. Consumer IDs must be unique and
	// should be prefixed with the scanner name.
	Scan(ctx context.Context) ([]graph.Consumer, error)
}
