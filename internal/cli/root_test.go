package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/internal/config"
	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/inventory"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
)

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewRootCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func TestVersion(t *testing.T) {
	out, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "telesift ") {
		t.Errorf("version output = %q, want it to start with %q", out, "telesift ")
	}
}

func TestScanWithNothingConfigured(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := run(t, "scan")
	if err == nil || !strings.Contains(err.Error(), "no inventory or consumer source") {
		t.Fatalf("scan: %v", err)
	}
}

func TestScanRejectsBadConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telesift.yaml")
	if err := os.WriteFile(path, []byte("prometheus:\n  url: http://prometheus:9090\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := run(t, "scan", "--config", path, "--prometheus-url", "ftp://nope")
	if err == nil || !strings.Contains(err.Error(), "prometheus.url") {
		t.Fatalf("scan config: %v", err)
	}
}

// A source that fails stops the scan before any graph is written. Port 1
// on loopback refuses connections, so this never leaves the machine.
func TestScanFailingSourceWritesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "telesift.yaml")
	body := []byte("prometheus:\n  url: http://127.0.0.1:1\nrules:\n  files:\n    - rules.yaml\n")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	graphPath := filepath.Join(dir, "graph.json")
	_, err := run(t, "scan", "--config", path, "--graph-out", graphPath)
	if err == nil || !strings.Contains(err.Error(), "prometheus") {
		t.Fatalf("scan: %v", err)
	}
	if _, statErr := os.Stat(graphPath); !os.IsNotExist(statErr) {
		t.Fatal("graph file was written")
	}
}

func TestScanFixtureReport(t *testing.T) {
	orig := sourceBuilders
	t.Cleanup(func() { sourceBuilders = orig })
	sourceBuilders.prometheus = func(cfg config.Config) (inventory.Inventory, error) {
		if cfg.Prometheus.URL != "http://prometheus:9090" {
			t.Errorf("prometheus url: %s", cfg.Prometheus.URL)
		}
		return memInv{}, nil
	}
	sourceBuilders.rules = func(cfg config.Config) (scanner.Scanner, error) {
		if len(cfg.Rules.Files) != 1 || cfg.Rules.Files[0] != "rules.yaml" {
			t.Errorf("rules: %#v", cfg.Rules.Files)
		}
		return memRules{}, nil
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "telesift.yaml")
	body := []byte("prometheus:\n  url: http://prometheus:9090\nrules:\n  files:\n    - rules.yaml\nrecommend:\n  protect:\n    - up\n")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	graphPath := filepath.Join(dir, "graph.json")
	out, err := run(t, "scan", "--config", path, "--graph-out", graphPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "unused_metric") || !strings.Contains(out, "not estimated") {
		t.Fatalf("report:\n%s", out)
	}
	if strings.Contains(out, "\n  up ") {
		t.Fatalf("protected metric in the report:\n%s", out)
	}
	g, err := graph.ReadJSON(mustOpen(t, graphPath))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Metrics()) != 3 || len(g.Consumers()) != 1 {
		t.Fatalf("graph metrics %d consumers %d", len(g.Metrics()), len(g.Consumers()))
	}
}

func TestScanFailedScannerWritesNothing(t *testing.T) {
	orig := sourceBuilders
	t.Cleanup(func() { sourceBuilders = orig })
	sourceBuilders.prometheus = func(config.Config) (inventory.Inventory, error) { return memInv{}, nil }
	sourceBuilders.rules = func(config.Config) (scanner.Scanner, error) {
		return failingRules{}, nil
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "telesift.yaml")
	if err := os.WriteFile(path, []byte("prometheus:\n  url: http://prometheus:9090\nrules:\n  files:\n    - rules.yaml\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	graphPath := filepath.Join(dir, "graph.json")
	out, err := run(t, "scan", "--config", path, "--graph-out", graphPath)
	if err == nil || !strings.Contains(err.Error(), "promrules") {
		t.Fatalf("scan: %v", err)
	}
	if strings.Contains(out, "unused_metric") {
		t.Fatalf("report after a failed scanner:\n%s", out)
	}
	if _, statErr := os.Stat(graphPath); !os.IsNotExist(statErr) {
		t.Fatal("graph file was written")
	}
}

type memInv struct{}

func (memInv) Name() string { return "prometheus" }
func (memInv) Collect(context.Context) ([]graph.Metric, error) {
	return []graph.Metric{
		{Name: "up", Series: 3},
		{Name: "http_requests_total", Series: 10, Labels: map[string]int64{"pod": 10, "code": 2}},
		{Name: "unused_metric", Series: 4},
	}, nil
}

type memRules struct{}

func (memRules) Name() string { return "promrules" }
func (memRules) Scan(context.Context) ([]graph.Consumer, error) {
	return []graph.Consumer{{
		ID:     "promrules:rules.yaml/http/HighErrorRate",
		Kind:   graph.KindAlertRule,
		Source: "promrules",
		Refs:   []graph.Ref{{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}}},
	}}, nil
}

type failingRules struct{}

func (failingRules) Name() string { return "promrules" }
func (failingRules) Scan(context.Context) ([]graph.Consumer, error) {
	return []graph.Consumer{{
		ID:   "promrules:rules.yaml",
		Kind: graph.KindAlertRule,
		Refs: []graph.Ref{{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}},
	}}, errors.New("rules file unreadable")
}

func mustOpen(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// A Perses dashboard in the config is scanned with the real scanner, and its
// panels show up as consumers in the graph.
func TestScanPersesFromConfig(t *testing.T) {
	dashboards, err := filepath.Abs(filepath.Join("..", "..", "testdata", "corpus", "perses", "http.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "telesift.yaml")
	body := "perses:\n  dashboards:\n    - " + filepath.ToSlash(dashboards) + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	graphPath := filepath.Join(dir, "graph.json")
	if _, err := run(t, "scan", "--config", path, "--graph-out", graphPath); err != nil {
		t.Fatal(err)
	}
	g, err := graph.ReadJSON(mustOpen(t, graphPath))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, c := range g.Consumers() {
		if c.Source != "perses" {
			t.Errorf("consumer %s from %s", c.ID, c.Source)
		}
		ids[c.ID] = true
	}
	for _, want := range []string{"perses:checkout/http/rate", "perses:checkout/http/latency", "perses:payments/grpc/up"} {
		if !ids[want] {
			t.Errorf("missing panel %s in %v", want, ids)
		}
	}
}

// --perses works without a config file and fails closed on a missing file.
func TestScanPersesFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	_, err := run(t, "scan", "--perses", "missing.yaml")
	if err == nil || !strings.Contains(err.Error(), "perses") {
		t.Fatalf("missing dashboard: %v", err)
	}
}
