// Package emit defines the interface for policy emitters.
//
// An emitter writes recommendations in a format an enforcer understands, such
// as OpenTelemetry Telemetry Policies (emit/otelpolicy) or Prometheus relabel
// rules. Emitters never apply changes themselves; their output is meant to be
// reviewed and merged through a pull request.
package emit

import (
	"context"
	"io"

	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
)

// Emitter writes recommendations to w.
type Emitter interface {
	// Name is a short, unique identifier such as "otelpolicy".
	Name() string
	// Emit writes the recommendations it supports and returns how many it
	// skipped because the output format cannot express them.
	Emit(ctx context.Context, recs []recommend.Recommendation, w io.Writer) (skipped int, err error)
}
