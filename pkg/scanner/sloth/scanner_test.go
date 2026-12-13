package sloth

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
	if len(consumers) != 3 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}

	avail := mustFind(t, consumers, "sloth:checkout/http-availability")
	if avail.Kind != graph.KindSLO || avail.Source != "sloth" {
		t.Fatalf("availability: %+v", avail)
	}
	wantAvail := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"code", "job"},
	}}
	if !reflect.DeepEqual(avail.Refs, wantAvail) {
		t.Fatalf("availability refs: %#v", avail.Refs)
	}

	latency := mustFind(t, consumers, "sloth:checkout/http-latency")
	wantLatency := []graph.Ref{
		{
			Signal:    graph.SignalMetric,
			Name:      "http_request_duration_seconds_bucket",
			Labels:    []string{"le"},
			AllLabels: true,
		},
		{
			Signal:    graph.SignalMetric,
			Name:      "http_request_duration_seconds_count",
			AllLabels: true,
		},
	}
	if !reflect.DeepEqual(latency.Refs, wantLatency) {
		t.Fatalf("latency refs: %#v", latency.Refs)
	}

	crd := mustFind(t, consumers, "sloth:checkout/crd-availability")
	wantCRD := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "grpc_server_handled_total",
		Labels: []string{"grpc_code"},
	}}
	if !reflect.DeepEqual(crd.Refs, wantCRD) {
		t.Fatalf("crd refs: %#v", crd.Refs)
	}
}

func TestScanPartialQueryFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mixed.yaml")
	writeFile(t, path, `
version: prometheus/v1
service: demo
slos:
  - name: mixed
    sli:
      events:
        errorQuery: "this is not promql ((("
        totalQuery: up
  - name: plugin
    sli:
      plugin:
        id: prometheus
  - name: team/a
`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("a bad query is not a file error: %v", err)
	}
	mixed := mustFind(t, consumers, "sloth:demo/mixed")
	if !hasEveryMetric(mixed.Refs) {
		t.Fatalf("bad query: %#v", mixed.Refs)
	}
	foundUp := false
	for _, ref := range mixed.Refs {
		if ref.Name == "up" && ref.AllLabels {
			foundUp = true
		}
	}
	if !foundUp {
		t.Fatalf("good query dropped: %#v", mixed.Refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "sloth:demo/plugin").Refs) {
		t.Fatal("plugin SLO was treated as unused")
	}
	if !hasEveryMetric(mustFind(t, consumers, "sloth:demo/team_a").Refs) {
		t.Fatal("SLO with no query was treated as unused")
	}
	if replaceWindow("rate(up[{{.window}}])") != "rate(up[5m])" || replaceWindow("rate(up[{{- .window -}}])") != "rate(up[5m])" {
		t.Fatal("window placeholder")
	}
}

func TestScanUnreadableFileStillReportsSiblings(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yaml")
	broken := filepath.Join(dir, "broken.yaml")
	other := filepath.Join(dir, "other.yaml")
	missing := filepath.Join(dir, "missing.yaml")
	writeFile(t, good, "version: prometheus/v1\nservice: demo\nslos:\n  - name: up\n    sli:\n      raw:\n        errorRatioQuery: up\n")
	writeFile(t, broken, "slos: [\n")
	writeFile(t, other, "kind: ConfigMap\nmetadata:\n  name: nope\n")

	consumers, err := New(good, broken, other, missing).Scan(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if !strings.Contains(err.Error(), broken) || !strings.Contains(err.Error(), other) || !strings.Contains(err.Error(), "not a sloth spec") {
		t.Fatalf("error: %v", err)
	}
	got := mustFind(t, consumers, "sloth:demo/up")
	if len(got.Refs) != 1 || got.Refs[0].Name != "up" {
		t.Fatalf("sibling: %+v", got)
	}
	if !hasEveryMetric(mustFind(t, consumers, "sloth:"+displayPath(broken)).Refs) {
		t.Fatal("broken file was treated as no SLOs")
	}
	if !hasEveryMetric(mustFind(t, consumers, "sloth:"+displayPath(missing)).Refs) {
		t.Fatal("missing file was treated as no SLOs")
	}
}

func TestScanPathsDirectoriesAndGlobs(t *testing.T) {
	root := t.TempDir()
	writeSLO(t, filepath.Join(root, "a.yaml"), "root")
	writeSLO(t, filepath.Join(root, "sub", "b.yml"), "nested")
	writeFile(t, filepath.Join(root, "notes.txt"), "not a spec")

	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	if len(consumers) != 2 {
		t.Fatalf("directory: %v", ids(consumers))
	}
	star, err := New(filepath.Join(root, "*.yaml")).Scan(context.Background())
	if err != nil || len(star) != 1 {
		t.Fatalf("glob: %v %v", err, ids(star))
	}
	nested, err := New(filepath.ToSlash(root) + "/**/*.yaml").Scan(context.Background())
	if err != nil || len(nested) != 1 {
		t.Fatalf("double star: %v %v", err, ids(nested))
	}
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(empty).Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "no sloth specs") {
		t.Fatalf("empty dir: %v", err)
	}
	if _, err := New("[").Scan(context.Background()); err == nil {
		t.Fatal("bad glob should fail")
	}
}

func TestScanServiceFallbackAndDuplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dup.yaml")
	writeFile(t, path, `
kind: PrometheusServiceLevel
metadata:
  name: from-meta
spec:
  slos:
    - name: one
      sli:
        raw:
          errorRatioQuery: up
    - name: one
      sli:
        raw:
          errorRatioQuery: up
`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	mustFind(t, consumers, "sloth:from-meta/one")
	mustFind(t, consumers, "sloth:from-meta/one#2")
}

func TestScanSymlinkedSpecs(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	writeSLO(t, filepath.Join(real, "slo.yaml"), "linked")
	link := filepath.Join(root, "team")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	mustFind(t, consumers, "sloth:linked/up")
}

func TestScanCancelKeepsFileError(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "broken.yaml"), "slos: [\n")
	writeSLO(t, filepath.Join(dir, "good.yaml"), "good")

	ctx := &errAfter{Context: context.Background(), allow: 3}
	consumers, err := New(dir).Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	var ferr *FileError
	if !errors.As(err, &ferr) || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("file error dropped: %v", err)
	}
	for _, c := range consumers {
		if strings.Contains(c.ID, "good") {
			t.Fatalf("scanned past cancel: %v", ids(consumers))
		}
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

func TestScanEmpty(t *testing.T) {
	if New().Name() != "sloth" {
		t.Fatalf("Name() = %q", New().Name())
	}
	consumers, err := New().Scan(context.Background())
	if err != nil || consumers != nil {
		t.Fatalf("empty scanner: %v %v", consumers, err)
	}
	path := filepath.Join(t.TempDir(), "empty.yaml")
	writeFile(t, path, "")
	consumers, err = New(path).Scan(context.Background())
	if err != nil || len(consumers) != 0 {
		t.Fatalf("empty file: %v %v", err, ids(consumers))
	}
}

func TestMatchDoubleStar(t *testing.T) {
	if !matchDoubleStar("a/**/b.yaml", "a/x/b.yaml") {
		t.Fatal("nested match")
	}
	if matchDoubleStar("a/*.yaml", "a/x/b.yaml") {
		t.Fatal("single star crossed a directory")
	}
}

type errAfter struct {
	context.Context
	allow int
	calls int
}

func (c *errAfter) Err() error {
	c.calls++
	if c.calls > c.allow {
		return context.Canceled
	}
	return c.Context.Err()
}

func corpusPath(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "testdata", "corpus", "sloth", name)
}

func writeSLO(t *testing.T, path, service string) {
	t.Helper()
	writeFile(t, path, "version: prometheus/v1\nservice: "+service+"\nslos:\n  - name: up\n    sli:\n      raw:\n        errorRatioQuery: up\n")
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
