package graph

import (
	"encoding/json"
	"fmt"
	"io"
)

// snapshot is the JSON form of a Graph.
type snapshot struct {
	Metrics   []Metric   `json:"metrics"`
	Consumers []Consumer `json:"consumers"`
}

// WriteJSON writes the graph as a single JSON object with "metrics" and
// "consumers" arrays. Both are sorted, so the output is stable and easy to
// diff.
func (g *Graph) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snapshot{Metrics: g.Metrics(), Consumers: g.Consumers()}); err != nil {
		return fmt.Errorf("graph: encode JSON: %w", err)
	}
	return nil
}

// ReadJSON reads a graph written by WriteJSON. It rejects unknown fields,
// duplicate metric names and duplicate consumer IDs.
func ReadJSON(r io.Reader) (*Graph, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()

	var s snapshot
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("graph: decode JSON: %w", err)
	}

	g := New()
	for _, m := range s.Metrics {
		if m.Name == "" {
			return nil, fmt.Errorf("graph: metric has empty name")
		}
		if _, ok := g.metrics[m.Name]; ok {
			return nil, fmt.Errorf("graph: duplicate metric %q", m.Name)
		}
		g.AddMetric(m)
	}
	for _, c := range s.Consumers {
		if err := g.AddConsumer(c); err != nil {
			return nil, err
		}
	}
	return g, nil
}
