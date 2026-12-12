// Package scan builds a usage graph from one inventory and the configured
// scanners, then writes the report.
//
// A failed inventory or a failed scanner stops the run. The partial result
// is not recommended from, and the graph file is not written. A scanner
// error means some consumer may be missing, and a missing consumer looks
// the same as telemetry nobody uses.
package scan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/Coder-s-OG-s/telesift/internal/report"
	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/inventory"
	"github.com/Coder-s-OG-s/telesift/pkg/recommend"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
)

// SourceError is a failure from one inventory or scanner. Source is its name.
type SourceError struct {
	Source string
	Err    error
}

// Error returns the source name and the underlying error.
func (e *SourceError) Error() string {
	if e.Source == "" {
		return e.Err.Error()
	}
	return e.Source + ": " + e.Err.Error()
}

// Unwrap returns the underlying error.
func (e *SourceError) Unwrap() error { return e.Err }

// Input is one scan.
// Protect is the recommender list from the config. An empty list uses
// recommend.DefaultProtect. GraphOut is optional.
type Input struct {
	Inventory inventory.Inventory
	Scanners  []scanner.Scanner
	Protect   []string
	GraphOut  string
}

// Run collects metrics and consumers, recommends cuts, and writes the report
// to out. It returns an error without writing a report or a graph file when
// any source fails, or when an inventory is set and no scanner is.
func Run(ctx context.Context, in Input, out io.Writer, format report.Format) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if in.Inventory == nil && len(in.Scanners) == 0 {
		return errors.New("scan: no inventory or consumer source is configured")
	}
	if in.Inventory != nil && len(in.Scanners) == 0 {
		return errors.New("scan: no consumer source is configured")
	}

	metrics, consumers, err := collect(ctx, in)
	if err != nil {
		return err
	}

	g := graph.New()
	for _, m := range metrics {
		g.AddMetric(m)
	}
	for _, c := range consumers {
		if err := g.AddConsumer(c); err != nil {
			return &SourceError{Source: "graph", Err: err}
		}
	}

	opts := recommend.DefaultOptions()
	if len(in.Protect) > 0 {
		opts.Protect = append([]string(nil), in.Protect...)
	}
	recs, err := recommend.WithOptions(g, opts)
	if err != nil {
		return err
	}
	if in.GraphOut != "" {
		if err := writeGraph(in.GraphOut, g); err != nil {
			return err
		}
	}
	return report.Write(out, report.Build(g, recs), format)
}

func collect(ctx context.Context, in Input) ([]graph.Metric, []graph.Consumer, error) {
	type part struct {
		metrics   []graph.Metric
		consumers []graph.Consumer
		err       error
	}
	n := len(in.Scanners)
	if in.Inventory != nil {
		n++
	}
	parts := make(chan part, n)
	var wg sync.WaitGroup
	if in.Inventory != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			metrics, err := in.Inventory.Collect(ctx)
			if err != nil {
				parts <- part{err: &SourceError{Source: sourceName(in.Inventory.Name(), "inventory"), Err: err}}
				return
			}
			parts <- part{metrics: metrics}
		}()
	}
	for _, sc := range in.Scanners {
		wg.Add(1)
		go func(sc scanner.Scanner) {
			defer wg.Done()
			found, err := sc.Scan(ctx)
			if err != nil {
				parts <- part{err: &SourceError{Source: sourceName(sc.Name(), "scanner"), Err: err}}
				return
			}
			parts <- part{consumers: found}
		}(sc)
	}
	go func() {
		wg.Wait()
		close(parts)
	}()

	var metrics []graph.Metric
	var consumers []graph.Consumer
	var errs []error
	for p := range parts {
		if p.err != nil {
			errs = append(errs, p.err)
			continue
		}
		metrics = append(metrics, p.metrics...)
		consumers = append(consumers, p.consumers...)
	}
	if len(errs) > 0 {
		return nil, nil, errors.Join(errs...)
	}
	return metrics, consumers, nil
}

func sourceName(name, fallback string) string {
	if name == "" {
		return fallback
	}
	return name
}

func writeGraph(path string, g *graph.Graph) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	err = g.WriteJSON(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path) // best effort: the write already failed
		return fmt.Errorf("scan: write graph: %w", err)
	}
	return nil
}
