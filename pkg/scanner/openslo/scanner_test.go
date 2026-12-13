package openslo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/conformance"
)

var _ scanner.Scanner = (*Scanner)(nil)

func TestScanCorpus(t *testing.T) {
	consumers, err := New(corpusPath(t, "http.yaml")).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(consumers) != 2 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}

	avail := mustFind(t, consumers, "openslo:http-availability")
	if avail.Kind != graph.KindSLO || avail.Source != "openslo" {
		t.Fatalf("availability: %+v", avail)
	}
	wantAvail := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"code"},
	}}
	if !reflect.DeepEqual(avail.Refs, wantAvail) {
		t.Fatalf("availability refs: %#v", avail.Refs)
	}

	latency := mustFind(t, consumers, "openslo:http-latency-slo")
	wantLatency := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_request_duration_seconds_bucket",
		Labels: []string{"le"},
	}}
	if !reflect.DeepEqual(latency.Refs, wantLatency) {
		t.Fatalf("latency refs: %#v", latency.Refs)
	}
}

func TestIndicatorRefAcrossFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "sli.yaml"), `
apiVersion: openslo/v1
kind: SLI
metadata:
  name: errors
spec:
  ratioMetric:
    bad:
      metricSource:
        type: prometheus
        spec:
          query: sum(rate(http_requests_total{code=~"5.."}[5m]))
    total:
      metricSource:
        spec:
          query: up
`)
	writeFile(t, filepath.Join(dir, "slo.yaml"), `
apiVersion: openslo/v1
kind: SLO
metadata:
  name: checkout
spec:
  indicatorRef: errors
`)
	writeFile(t, filepath.Join(dir, "alone.yaml"), `
apiVersion: openslo/v1
kind: SLI
metadata:
  name: unused
spec:
  thresholdMetric:
    metricSource:
      type: Prometheus
      spec:
        query: node_load1
`)
	writeFile(t, filepath.Join(dir, "other.yaml"), `
apiVersion: openslo/v1
kind: SLO
metadata:
  name: mixed
spec:
  indicator:
    spec:
      ratioMetric:
        total:
          metricSource:
            type: Datadog
            spec:
              query: sum:requests{*}
        bad:
          metricSource:
            type: CustomVendor
            spec:
              query: ignored
`)
	writeFile(t, filepath.Join(dir, "missing-ref.yaml"), `
apiVersion: openslo/v1
kind: SLO
metadata:
  name: dangling
spec:
  indicatorRef: does-not-exist
`)

	consumers, err := New(dir).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	checkout := mustFind(t, consumers, "openslo:checkout")
	want := []graph.Ref{
		{Signal: graph.SignalMetric, Name: "http_requests_total", Labels: []string{"code"}},
		{Signal: graph.SignalMetric, Name: "up", AllLabels: true},
	}
	if !reflect.DeepEqual(checkout.Refs, want) {
		t.Fatalf("cross file: %#v", checkout.Refs)
	}
	if hasID(consumers, "openslo:errors") {
		t.Fatal("referenced SLI was also a consumer")
	}
	unused := mustFind(t, consumers, "openslo:unused")
	if len(unused.Refs) != 1 || unused.Refs[0].Name != "node_load1" || !unused.Refs[0].AllLabels {
		t.Fatalf("unreferenced SLI: %#v", unused.Refs)
	}
	mixed := mustFind(t, consumers, "openslo:mixed")
	if len(mixed.Refs) != 1 || !hasEveryMetric(mixed.Refs) {
		t.Fatalf("unknown source: %#v", mixed.Refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "openslo:dangling").Refs) {
		t.Fatal("unresolved indicatorRef was treated as unused")
	}
}

func TestScanUnreadableFileStillReportsSiblings(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yaml")
	broken := filepath.Join(dir, "broken.yaml")
	other := filepath.Join(dir, "other.yaml")
	missing := filepath.Join(dir, "missing.yaml")
	writeFile(t, good, "apiVersion: openslo/v1\nkind: SLO\nmetadata:\n  name: up\nspec:\n  indicator:\n    spec:\n      thresholdMetric:\n        metricSource:\n          type: Prometheus\n          spec:\n            query: up\n")
	writeFile(t, broken, "kind: [\n")
	writeFile(t, other, "kind: ConfigMap\nmetadata:\n  name: nope\n")

	consumers, err := New(good, broken, other, missing).Scan(context.Background())
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "not an openslo spec") {
		t.Fatalf("error: %v", err)
	}
	got := mustFind(t, consumers, "openslo:up")
	if len(got.Refs) != 1 || got.Refs[0].Name != "up" {
		t.Fatalf("sibling: %+v", got)
	}
	if !hasEveryMetric(mustFind(t, consumers, "openslo:"+displayPath(broken)).Refs) {
		t.Fatal("broken file was treated as no SLOs")
	}
	if !hasEveryMetric(mustFind(t, consumers, "openslo:"+displayPath(missing)).Refs) {
		t.Fatal("missing file was treated as no SLOs")
	}
}

func TestScanEmpty(t *testing.T) {
	if New().Name() != "openslo" {
		t.Fatalf("Name() = %q", New().Name())
	}
	consumers, err := New().Scan(context.Background())
	if err != nil || consumers != nil {
		t.Fatalf("empty scanner: %v %v", consumers, err)
	}
	path := filepath.Join(t.TempDir(), "svc.yaml")
	writeFile(t, path, "apiVersion: openslo/v1\nkind: Service\nmetadata:\n  name: checkout\n")
	consumers, err = New(path).Scan(context.Background())
	if err != nil || len(consumers) != 0 {
		t.Fatalf("service document: %v %v", err, ids(consumers))
	}
}

func TestScanCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	consumers, err := New(corpusPath(t, "http.yaml")).Scan(ctx)
	if !errors.Is(err, context.Canceled) || len(consumers) != 0 {
		t.Fatalf("canceled: %v %v", err, ids(consumers))
	}
}

func TestScanDuplicateAndBadQuery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dup.yaml")
	writeFile(t, path, `
apiVersion: openslo/v1
kind: SLO
metadata:
  name: team/a
spec:
  indicator:
    spec:
      ratioMetric:
        good:
          metricSource:
            type: Prometheus
            spec:
              query: "this is not promql ((("
        total:
          metricSource:
            type: Prometheus
            spec:
              query: up
---
apiVersion: openslo/v1
kind: SLO
metadata:
  name: team/a
spec:
  indicatorRef: missing
`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	first := mustFind(t, consumers, "openslo:team_a")
	if !hasEveryMetric(first.Refs) {
		t.Fatalf("bad query: %#v", first.Refs)
	}
	foundUp := false
	for _, ref := range first.Refs {
		if ref.Name == "up" && ref.AllLabels {
			foundUp = true
		}
	}
	if !foundUp {
		t.Fatalf("good query dropped: %#v", first.Refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "openslo:team_a#2").Refs) {
		t.Fatal("duplicate SLO or missing ref")
	}
}

func TestScanGlobsAndCancel(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.yaml"), sloYAML("root"))
	writeFile(t, filepath.Join(root, "sub", "b.yaml"), sloYAML("nested"))
	writeFile(t, filepath.Join(root, "broken.yaml"), "kind: [\n")

	star, err := New(filepath.Join(root, "a.yaml")).Scan(context.Background())
	if err != nil || len(star) != 1 {
		t.Fatalf("file: %v %v", err, ids(star))
	}
	nested, err := New(filepath.ToSlash(root) + "/**/*.yaml").Scan(context.Background())
	if err == nil || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("broken file: %v", err)
	}
	mustFind(t, nested, "openslo:root")
	mustFind(t, nested, "openslo:nested")
	if _, err := New("[").Scan(context.Background()); err == nil {
		t.Fatal("bad glob should fail")
	}
	if !matchDoubleStar("a/**/b.yaml", "a/x/b.yaml") || matchDoubleStar("a/*.yaml", "a/x/b.yaml") {
		t.Fatal("glob match")
	}

	ctx := &errAfter{Context: context.Background(), allow: 3}
	dir := filepath.Join(root, "cancel")
	writeFile(t, filepath.Join(dir, "broken.yaml"), "kind: [\n")
	writeFile(t, filepath.Join(dir, "good.yaml"), sloYAML("good"))
	consumers, err := New(dir).Scan(ctx)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("cancel: %v", err)
	}
	for _, c := range consumers {
		if strings.Contains(c.ID, "good") && !strings.Contains(c.ID, "broken") {
			t.Fatalf("scanned past cancel: %v", ids(consumers))
		}
	}
}

func TestScanSymlinkedSpecs(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	writeFile(t, filepath.Join(real, "slo.yaml"), sloYAML("linked"))
	link := filepath.Join(root, "team")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	mustFind(t, consumers, "openslo:linked")
}

func sloYAML(name string) string {
	return "apiVersion: openslo/v1\nkind: SLO\nmetadata:\n  name: " + name + "\nspec:\n  indicator:\n    spec:\n      thresholdMetric:\n        metricSource:\n          type: Prometheus\n          spec:\n            query: up\n"
}

type errAfter struct {
	context.Context
	allow int
	calls int
}

func (e *errAfter) Err() error {
	e.calls++
	if e.calls > e.allow {
		return context.Canceled
	}
	return e.Context.Err()
}

func TestScanPaths(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.yaml"), "apiVersion: openslo/v1\nkind: SLO\nmetadata:\n  name: root\nspec:\n  indicator:\n    spec:\n      thresholdMetric:\n        metricSource:\n          spec:\n            query: up\n")
	writeFile(t, filepath.Join(root, "sub", "b.yml"), "apiVersion: openslo/v1\nkind: SLO\nmetadata:\n  name: nested\nspec:\n  indicator:\n    spec:\n      thresholdMetric:\n        metricSource:\n          spec:\n            query: node_load1\n")
	consumers, err := New(root).Scan(context.Background())
	if err != nil || len(consumers) != 2 {
		t.Fatalf("directory: %v %v", err, ids(consumers))
	}
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(empty).Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "no openslo specs") {
		t.Fatalf("empty dir: %v", err)
	}
}

func corpusPath(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "testdata", "corpus", "openslo", name)
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustFind(t *testing.T, consumers []graph.Consumer, id string) graph.Consumer {
	t.Helper()
	for _, c := range consumers {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("find %s: %v", id, ids(consumers))
	return graph.Consumer{}
}

func hasID(consumers []graph.Consumer, id string) bool {
	for _, c := range consumers {
		if c.ID == id {
			return true
		}
	}
	return false
}

func ids(consumers []graph.Consumer) []string {
	out := make([]string, len(consumers))
	for i, c := range consumers {
		out[i] = c.ID
	}
	return out
}

func hasEveryMetric(refs []graph.Ref) bool {
	for _, ref := range refs {
		if ref.Signal == graph.SignalMetric && ref.NamePattern == ".+" && ref.AllLabels {
			return true
		}
	}
	return false
}

// TestCorpusExpectedRefs runs the conformance check on every input in this
// scanner's corpus directory. An input with no expected file fails.
func TestCorpusExpectedRefs(t *testing.T) {
	inputs, err := conformance.Inputs(filepath.Dir(corpusPath(t, "http.yaml")), ".yaml", ".yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range inputs {
		consumers, err := New(input).Scan(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", filepath.Base(input), err)
		}
		if err := conformance.Check(input, consumers); err != nil {
			t.Error(err)
		}
	}
}
