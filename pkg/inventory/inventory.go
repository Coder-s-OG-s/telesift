// Package inventory defines the interface for producer inventories.
//
// An inventory reports what telemetry exists and how much of it there is:
// series per metric and distinct values per label. Concrete inventories live
// in sub-packages, for example inventory/prometheus.
package inventory

import (
	"context"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// Inventory lists the metrics a backend currently holds.
type Inventory interface {
	// Name is a short, unique identifier such as "prometheus".
	Name() string
	// Collect returns every metric with its series and label counts.
	Collect(ctx context.Context) ([]graph.Metric, error)
}
