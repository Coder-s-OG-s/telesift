package promquerylog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/conformance"
)

var _ scanner.Scanner = (*Scanner)(nil)

func TestScanCorpus(t *testing.T) {
	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	consumers, err := New(corpusPath(t, "queries.log")).WithNow(now).WithWindow(30 * 24 * time.Hour).Scan(context.Background())
	var malformed *MalformedError
	if !errors.As(err, &malformed) || malformed.Count != 1 || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("malformed: %v", err)
	}
	if len(consumers) != 5 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}

	up := mustByName(t, consumers, "up")
	if up.Kind != graph.KindQuery || up.Source != "promquerylog" || len(up.Refs) != 1 || !up.Refs[0].AllLabels {
		t.Fatalf("up: %+v", up)
	}
	if !strings.HasPrefix(up.ID, "promquerylog:") || len(strings.TrimPrefix(up.ID, "promquerylog:")) != 12 {
		t.Fatalf("id: %s", up.ID)
	}
	if up.ID != "promquerylog:"+shortHash("up") {
		t.Fatalf("hash changed: %s", up.ID)
	}

	pattern := mustByName(t, consumers, "http_.*")
	wantPattern := []graph.Ref{{
		Signal:      graph.SignalMetric,
		NamePattern: "http_.*",
		AllLabels:   true,
	}}
	if !reflect.DeepEqual(pattern.Refs, wantPattern) {
		t.Fatalf("pattern: %#v", pattern.Refs)
	}

	rate := mustByName(t, consumers, "prometheus_http_requests_total")
	if len(rate.Refs) != 1 || !rate.Refs[0].AllLabels {
		t.Fatalf("rule query: %#v", rate.Refs)
	}
	mustByName(t, consumers, "node_exporter_build_info")
	mustByName(t, consumers, "prometheus_build_info")

	if _, ok := byName(consumers, "process_start_time_seconds"); ok {
		t.Fatal("query outside the window was kept")
	}
	for _, c := range consumers {
		for _, ref := range c.Refs {
			if ref.Name == "up" && c.ID != up.ID {
				t.Fatalf("duplicate up: %v", ids(consumers))
			}
		}
	}
}

func TestScanDoesNotStopOnMalformedLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mixed.log")
	writeFile(t, path, strings.Join([]string{
		`{"ts":"2026-11-15T00:00:00Z","params":{"query":"up"}}`,
		`{"params":{`,
		`{"ts":"2026-11-15T00:00:00Z","params":{"query":"this is not promql ((("}}`,
		`{"params":{"query":"   "}}`,
		`{"ts":"yesterday","params":{"query":"prometheus_build_info","end":"2026-11-15T00:00:00Z"}}`,
		`{"params":{"query":"node_load1","end":"nope"}}`,
		`{"params":{"query":"metric_at_edge","end":"2026-10-21T00:00:00Z"}}`,
		`{"params":{"query":"metric_just_old","end":"2026-10-20T23:59:59Z"}}`,
	}, "\n"))

	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	consumers, err := New(path).WithNow(now).WithWindow(30 * 24 * time.Hour).Scan(context.Background())
	var malformed *MalformedError
	if !errors.As(err, &malformed) || malformed.Count != 2 {
		t.Fatalf("malformed count: %v", err)
	}
	var ferr *FileError
	if errors.As(err, &ferr) {
		t.Fatalf("bad lines became a file error: %v", err)
	}
	mustByName(t, consumers, "up")
	bad := mustByName(t, consumers, ".+")
	if !hasEveryMetric(bad.Refs) {
		t.Fatalf("unparsed query: %#v", bad.Refs)
	}
	mustByName(t, consumers, "prometheus_build_info")
	mustByName(t, consumers, "node_load1")
	mustByName(t, consumers, "metric_at_edge")
	if _, ok := byName(consumers, "metric_just_old"); ok {
		t.Fatal("query before the cutoff was kept")
	}
}

func TestWithNowLeavesTheOriginalScanner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.log")
	writeFile(t, path, `{"ts":"2020-01-15T00:00:00Z","params":{"query":"old_metric"}}`+"\n")
	base := New(path)
	kept, err := base.WithNow(time.Date(2020, 2, 1, 0, 0, 0, 0, time.UTC)).Scan(context.Background())
	if err != nil {
		t.Fatalf("fixed now: %v", err)
	}
	mustByName(t, kept, "old_metric")

	dropped, err := base.Scan(context.Background())
	if err != nil {
		t.Fatalf("wall clock: %v", err)
	}
	if _, ok := byName(dropped, "old_metric"); ok {
		t.Fatal("WithNow changed the original scanner")
	}
}

func TestScanUnreadableFileStillReportsSiblings(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.log")
	missing := filepath.Join(dir, "missing.log")
	writeFile(t, good, `{"params":{"query":"up"}}`+"\n")

	consumers, err := New(good, missing).WithNow(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)).Scan(context.Background())
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	var ferr *FileError
	if !errors.As(err, &ferr) || !strings.Contains(err.Error(), missing) {
		t.Fatalf("file error: %v", err)
	}
	mustByName(t, consumers, "up")
	if !hasEveryMetric(mustFind(t, consumers, "promquerylog:"+displayPath(missing)).Refs) {
		t.Fatal("missing log was treated as no queries")
	}
}

func TestScanPathsDirectoriesAndGlobs(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.log"), `{"params":{"query":"up"}}`+"\n")
	writeFile(t, filepath.Join(root, "sub", "b.jsonl"), `{"params":{"query":"node_load1"}}`+"\n")
	writeFile(t, filepath.Join(root, "notes.txt"), "not a log\n")

	now := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	consumers, err := New(root).WithNow(now).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	if len(consumers) != 2 {
		t.Fatalf("directory: %v", ids(consumers))
	}

	star, err := New(filepath.Join(root, "*.log")).WithNow(now).Scan(context.Background())
	if err != nil || len(star) != 1 {
		t.Fatalf("glob: %v %v", err, ids(star))
	}
	if _, err := New(filepath.Join(root, "none-*.log")).Scan(context.Background()); err == nil {
		t.Fatal("empty glob should fail closed")
	}
	if _, err := New("[").Scan(context.Background()); err == nil {
		t.Fatal("bad glob should fail")
	}
	box := filepath.Join(root, "box")
	writeFile(t, filepath.Join(box, "c.log"), `{"params":{"query":"boxed_metric"}}`+"\n")
	boxed, err := New(box + "*").WithNow(now).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory glob: %v", err)
	}
	mustByName(t, boxed, "boxed_metric")

	globbed, err := New(filepath.ToSlash(root) + "/**/*.log").WithNow(now).Scan(context.Background())
	if err != nil {
		t.Fatalf("double star: %v", err)
	}
	if len(globbed) != 2 {
		t.Fatalf("double star: %v", ids(globbed))
	}

	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(empty).Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "no query logs") {
		t.Fatalf("empty dir: %v", err)
	}
}

func TestScanSymlinkedLogs(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	writeFile(t, filepath.Join(real, "q.log"), `{"params":{"query":"up"}}`+"\n")
	link := filepath.Join(root, "team")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	consumers, err := New(root).WithNow(time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	mustByName(t, consumers, "up")
}

func TestScanCancelKeepsMalformedCount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "q.log")
	writeFile(t, path, "not json\n"+`{"params":{"query":"up"}}`+"\n")

	ctx := &errAfter{Context: context.Background(), allow: 4}
	consumers, err := New(path).Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	var malformed *MalformedError
	if !errors.As(err, &malformed) || malformed.Count != 1 {
		t.Fatalf("malformed count dropped: %v", err)
	}
	if _, ok := byName(consumers, "up"); ok {
		t.Fatalf("scanned past cancel: %v", ids(consumers))
	}
}

func TestScanCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	consumers, err := New(corpusPath(t, "queries.log")).Scan(ctx)
	if !errors.Is(err, context.Canceled) || len(consumers) != 0 {
		t.Fatalf("canceled: %v %v", err, ids(consumers))
	}
}

func TestScanEmpty(t *testing.T) {
	if New().Name() != "promquerylog" {
		t.Fatalf("Name() = %q", New().Name())
	}
	consumers, err := New().Scan(context.Background())
	if err != nil || consumers != nil {
		t.Fatalf("empty scanner: %v %v", consumers, err)
	}

	path := filepath.Join(t.TempDir(), "empty.log")
	writeFile(t, path, "\n\n")
	consumers, err = New(path).Scan(context.Background())
	if err != nil || len(consumers) != 0 {
		t.Fatalf("blank log: %v %v", err, ids(consumers))
	}
}

func TestUniqueID(t *testing.T) {
	seen := map[string]int{}
	if uniqueID(seen, "promquerylog:abc") != "promquerylog:abc" || uniqueID(seen, "promquerylog:abc") != "promquerylog:abc#2" {
		t.Fatalf("uniqueID: %v", seen)
	}
}

func TestMatchDoubleStar(t *testing.T) {
	if !matchDoubleStar("a/**/*.log", "a/x/q.log") {
		t.Fatal("nested match")
	}
	if matchDoubleStar("a/*.log", "a/x/q.log") {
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
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "testdata", "corpus", "promquerylog", name)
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

func mustByName(t *testing.T, consumers []graph.Consumer, name string) graph.Consumer {
	t.Helper()
	c, ok := byName(consumers, name)
	if !ok {
		t.Fatalf("find %s: %v", name, ids(consumers))
	}
	return c
}

func byName(consumers []graph.Consumer, name string) (graph.Consumer, bool) {
	for _, c := range consumers {
		for _, ref := range c.Refs {
			if ref.Name == name || ref.NamePattern == name {
				return c, true
			}
		}
	}
	return graph.Consumer{}, false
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
	inputs, err := conformance.Inputs(filepath.Dir(corpusPath(t, "queries.log")), ".log", ".jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range inputs {
		consumers, err := New(input).WithNow(corpusNow).WithWindow(30 * 24 * time.Hour).Scan(context.Background())
		// The corpus has a malformed line on purpose. Any other error fails.
		var malformed *MalformedError
		if err != nil && !errors.As(err, &malformed) {
			t.Fatalf("%s: %v", filepath.Base(input), err)
		}
		if err := conformance.Check(input, consumers); err != nil {
			t.Error(err)
		}
	}
}

// corpusNow is the time the query log corpus is read at. Lines older than
// the 30-day window are left out, so the expected file can't depend on the
// day the test runs.
var corpusNow = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
