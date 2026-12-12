package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/internal/report"
	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
)

type memInventory struct {
	name    string
	metrics []graph.Metric
	err     error
}

func (m memInventory) Name() string { return m.name }
func (m memInventory) Collect(ctx context.Context) ([]graph.Metric, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.err != nil {
		return nil, m.err
	}
	return m.metrics, nil
}

type memScanner struct {
	name      string
	consumers []graph.Consumer
	err       error
}

func (m memScanner) Name() string { return m.name }
func (m memScanner) Scan(ctx context.Context) ([]graph.Consumer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if m.err != nil {
		return m.consumers, m.err
	}
	return m.consumers, nil
}

func sampleInput(graphOut string) Input {
	return Input{
		Inventory: memInventory{name: "prometheus", metrics: []graph.Metric{
			{Name: "up", Series: 3},
			{Name: "http_requests_total", Series: 10, Labels: map[string]int64{"pod": 10, "code": 2}},
			{Name: "unused_metric", Series: 4},
		}},
		Scanners: []scanner.Scanner{memScanner{name: "promrules", consumers: []graph.Consumer{{
			ID:     "promrules:rules.yaml/http/HighErrorRate",
			Kind:   graph.KindAlertRule,
			Source: "promrules",
			Refs:   []graph.Ref{{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}}},
		}}}},
		Protect:  []string{"up"},
		GraphOut: graphOut,
	}
}

func TestRunReportsUnusedAndWritesGraph(t *testing.T) {
	dir := t.TempDir()
	graphPath := filepath.Join(dir, "graph.json")
	var buf bytes.Buffer
	if err := Run(context.Background(), sampleInput(graphPath), &buf, report.Text); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	if !strings.Contains(text, "unused_metric") || !strings.Contains(text, "not estimated") {
		t.Fatalf("report:\n%s", text)
	}
	if strings.Contains(text, "\n  up ") {
		t.Fatalf("protected metric was recommended:\n%s", text)
	}
	data, err := os.ReadFile(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Metrics   []graph.Metric   `json:"metrics"`
		Consumers []graph.Consumer `json:"consumers"`
	}
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Metrics) != 3 || len(snap.Consumers) != 1 {
		t.Fatalf("graph: %d metrics, %d consumers", len(snap.Metrics), len(snap.Consumers))
	}
}

func TestRunJSONOmitsProtectedMetric(t *testing.T) {
	var buf bytes.Buffer
	in := sampleInput("")
	if err := Run(context.Background(), in, &buf, report.JSON); err != nil {
		t.Fatal(err)
	}
	var got report.Report
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, m := range got.UnusedMetrics {
		if m.Metric == "up" {
			t.Fatalf("up was recommended: %+v", got.UnusedMetrics)
		}
	}
	if len(got.UnusedMetrics) != 1 || got.UnusedMetrics[0].Metric != "unused_metric" || got.UnusedMetrics[0].Series != 4 {
		t.Fatalf("unused metrics: %+v", got.UnusedMetrics)
	}
	if len(got.UnusedLabels) != 1 || got.UnusedLabels[0].Label != "pod" || got.UnusedLabels[0].SeriesSaved != 0 {
		t.Fatalf("unused labels: %+v", got.UnusedLabels)
	}
}

func TestRunScannerErrorWritesNothing(t *testing.T) {
	dir := t.TempDir()
	graphPath := filepath.Join(dir, "graph.json")
	in := sampleInput(graphPath)
	in.Scanners = []scanner.Scanner{memScanner{
		name:      "promrules",
		consumers: []graph.Consumer{{ID: "promrules:rules.yaml/http/HighErrorRate", Kind: graph.KindAlertRule}},
		err:       errors.New("rules file unreadable"),
	}}
	var buf bytes.Buffer
	err := Run(context.Background(), in, &buf, report.Text)
	if err == nil || !strings.Contains(err.Error(), "promrules") {
		t.Fatalf("err: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("report was written after a scanner failure:\n%s", buf.String())
	}
	if _, statErr := os.Stat(graphPath); !os.IsNotExist(statErr) {
		t.Fatal("graph file was written after a scanner failure")
	}
	var src *SourceError
	if !errors.As(err, &src) || src.Source != "promrules" {
		t.Fatalf("source error: %v", err)
	}
}

func TestRunInventoryErrorWritesNothing(t *testing.T) {
	dir := t.TempDir()
	graphPath := filepath.Join(dir, "graph.json")
	in := sampleInput(graphPath)
	in.Inventory = memInventory{name: "prometheus", err: errors.New("prometheus down")}
	var buf bytes.Buffer
	err := Run(context.Background(), in, &buf, report.Text)
	if err == nil || !strings.Contains(err.Error(), "prometheus") || !strings.Contains(err.Error(), "prometheus down") {
		t.Fatalf("err: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatal("report was written after an inventory failure")
	}
	if _, statErr := os.Stat(graphPath); !os.IsNotExist(statErr) {
		t.Fatal("graph file was written after an inventory failure")
	}
}

func TestRunRefusesInventoryWithoutConsumers(t *testing.T) {
	in := sampleInput("")
	in.Scanners = nil
	err := Run(context.Background(), in, &bytes.Buffer{}, report.Text)
	if err == nil || !strings.Contains(err.Error(), "no consumer source") {
		t.Fatalf("err: %v", err)
	}
}

func TestRunCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Run(ctx, sampleInput(""), &bytes.Buffer{}, report.Text)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err: %v", err)
	}
}
