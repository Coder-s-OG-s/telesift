package prometheus

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
)

// metadataEntry is one entry of GET /api/v1/metadata.
type metadataEntry struct {
	Type string `json:"type"`
}

// fetchMetadata returns the declared type of each metric family Prometheus
// knows, from GET /api/v1/metadata.
func (inv *Inventory) fetchMetadata(ctx context.Context) (map[string]graph.MetricType, error) {
	q := url.Values{}
	q.Set("limit_per_metric", "1")

	var resp apiResponse[map[string][]metadataEntry]
	if err := inv.get(ctx, "/api/v1/metadata", q, &resp); err != nil {
		return nil, fmt.Errorf("prometheus: fetch metadata: %w", err)
	}
	if resp.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", resp.ErrorType, resp.Error)
	}

	types := make(map[string]graph.MetricType, len(resp.Data))
	for name, entries := range resp.Data {
		for _, e := range entries {
			if t := knownType(e.Type); t != "" {
				types[name] = t
				break
			}
		}
	}
	return types, nil
}

// knownType maps a metadata type to a graph.MetricType. Anything else,
// such as "unknown", "info" or "stateset", stays unknown.
func knownType(t string) graph.MetricType {
	switch graph.MetricType(t) {
	case graph.TypeCounter, graph.TypeGauge, graph.TypeHistogram, graph.TypeSummary:
		return graph.MetricType(t)
	}
	return ""
}

// metricType returns the type of the series name. Metadata is keyed by
// metric family, so the series of a histogram or summary (_bucket, _sum,
// _count) take their family's type, and so do OpenMetrics counters, whose
// family name has no _total or _created suffix.
func metricType(name string, types map[string]graph.MetricType) graph.MetricType {
	if t, ok := types[name]; ok {
		return t
	}
	for _, suffix := range []struct {
		suffix string
		want   []graph.MetricType
	}{
		{"_bucket", []graph.MetricType{graph.TypeHistogram}},
		{"_sum", []graph.MetricType{graph.TypeHistogram, graph.TypeSummary}},
		{"_count", []graph.MetricType{graph.TypeHistogram, graph.TypeSummary}},
		{"_total", []graph.MetricType{graph.TypeCounter}},
		{"_created", []graph.MetricType{graph.TypeCounter, graph.TypeHistogram, graph.TypeSummary}},
	} {
		base, ok := strings.CutSuffix(name, suffix.suffix)
		if !ok {
			continue
		}
		t := types[base]
		for _, w := range suffix.want {
			if t == w {
				return t
			}
		}
	}
	return ""
}
