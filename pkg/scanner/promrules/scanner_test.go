package promrules

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/conformance"
)

var _ scanner.Scanner = (*Scanner)(nil)

func TestScanCorpus(t *testing.T) {
	path := corpusPath(t)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(consumers) != 5 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}

	high := mustFind(t, consumers, "promrules/http.yaml/http/HighErrorRate")
	if high.Kind != graph.KindAlertRule || high.Source != "promrules" {
		t.Fatalf("HighErrorRate: %+v", high)
	}
	wantHigh := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"code", "instance", "job"},
	}}
	if !reflect.DeepEqual(high.Refs, wantHigh) {
		t.Fatalf("HighErrorRate refs:\n got %#v\nwant %#v", high.Refs, wantHigh)
	}

	raw := mustFind(t, consumers, "promrules/http.yaml/http/RawRequests")
	wantRaw := []graph.Ref{{
		Signal:    graph.SignalMetric,
		Name:      "http_requests_total",
		Labels:    []string{"foo-bar", "job"},
		AllLabels: true,
	}}
	if !reflect.DeepEqual(raw.Refs, wantRaw) {
		t.Fatalf("RawRequests refs:\n got %#v\nwant %#v", raw.Refs, wantRaw)
	}

	pattern := mustFind(t, consumers, "promrules/http.yaml/http/NamePattern")
	wantPattern := []graph.Ref{{
		Signal:      graph.SignalMetric,
		NamePattern: "http_.*",
		AllLabels:   true,
	}}
	if !reflect.DeepEqual(pattern.Refs, wantPattern) {
		t.Fatalf("NamePattern refs:\n got %#v\nwant %#v", pattern.Refs, wantPattern)
	}

	without := mustFind(t, consumers, "promrules/http.yaml/http/WithoutPod")
	wantWithout := []graph.Ref{{
		Signal:    graph.SignalMetric,
		Name:      "http_requests_total",
		Labels:    []string{"pod"},
		AllLabels: true,
	}}
	if !reflect.DeepEqual(without.Refs, wantWithout) {
		t.Fatalf("WithoutPod refs:\n got %#v\nwant %#v", without.Refs, wantWithout)
	}

	recorded := mustFind(t, consumers, "promrules/http.yaml/http/job:http_requests:rate5m")
	if recorded.Kind != graph.KindRecordingRule {
		t.Fatalf("recording kind: %s", recorded.Kind)
	}
	wantRecorded := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"job"},
	}}
	if !reflect.DeepEqual(recorded.Refs, wantRecorded) {
		t.Fatalf("recording refs:\n got %#v\nwant %#v", recorded.Refs, wantRecorded)
	}
	for _, ref := range recorded.Refs {
		if ref.Name == "job:http_requests:rate5m" || ref.NamePattern == "job:http_requests:rate5m" {
			t.Fatalf("recorded metric counted as an input: %#v", ref)
		}
	}
}

func TestScanPartialRuleFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mixed.yaml")
	writeFile(t, path, `
groups:
  - name: demo
    rules:
      - alert: Good
        expr: up
      - alert: Bad
        expr: this is not promql (((
`)
	consumers, err := New(path).Scan(context.Background())
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("error should name %s, got %v", path, err)
	}
	var ferr *FileError
	if !errors.As(err, &ferr) {
		t.Fatalf("errors.As FileError: %v", err)
	}
	if len(consumers) != 2 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}
	if id := "promrules:" + displayPath(path); hasID(consumers, id) {
		t.Fatalf("file-level catch-all %s hid the good rule", id)
	}

	good := mustFind(t, consumers, "/demo/Good")
	wantGood := []graph.Ref{{Signal: graph.SignalMetric, Name: "up", AllLabels: true}}
	if !reflect.DeepEqual(good.Refs, wantGood) {
		t.Fatalf("Good refs: %#v", good.Refs)
	}
	bad := mustFind(t, consumers, "/demo/Bad")
	wantBad := []graph.Ref{everyMetric()}
	if !reflect.DeepEqual(bad.Refs, wantBad) {
		t.Fatalf("Bad refs: %#v", bad.Refs)
	}
}

func TestScanUnreadableFileStillReportsSiblings(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yaml")
	broken := filepath.Join(dir, "broken.yaml")
	missing := filepath.Join(dir, "missing.yaml")
	writeFile(t, good, `
groups:
  - name: demo
    rules:
      - alert: Up
        expr: up
`)
	writeFile(t, broken, "groups: [")

	consumers, err := New(good, broken, missing).Scan(context.Background())
	if err == nil {
		t.Fatal("expected an error")
	}
	var ferr *FileError
	if !errors.As(err, &ferr) {
		t.Fatalf("errors.As FileError: %v", err)
	}
	if !strings.Contains(err.Error(), broken) || !strings.Contains(err.Error(), missing) {
		t.Fatalf("error should name both failed paths, got %v", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}

	got := mustFind(t, consumers, "/demo/Up")
	if got.Kind != graph.KindAlertRule || len(got.Refs) != 1 || got.Refs[0].Name != "up" {
		t.Fatalf("sibling rule: %+v", got)
	}
	if !hasID(consumers, "promrules:"+displayPath(broken)) {
		t.Fatalf("broken file was treated as no rules: %v", ids(consumers))
	}
	if !hasID(consumers, "promrules:"+displayPath(missing)) {
		t.Fatalf("missing file was treated as no rules: %v", ids(consumers))
	}
	if len(consumers) != 3 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}
}

func TestScanPathsDirectoriesAndGlobs(t *testing.T) {
	root := t.TempDir()
	writeRule(t, filepath.Join(root, "a.yaml"), "Root")
	writeRule(t, filepath.Join(root, "sub", "b.yml"), "NestedYML")
	writeRule(t, filepath.Join(root, "sub", "c.yaml"), "NestedYAML")
	writeFile(t, filepath.Join(root, "skip.txt"), "not a rule file")
	writeFile(t, filepath.Join(root, "empty", "notes.txt"), "no yaml here")

	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	if len(consumers) != 3 {
		t.Fatalf("directory found %d: %v", len(consumers), ids(consumers))
	}
	rootRule := mustFind(t, consumers, "/g/Root")
	nestedYML := mustFind(t, consumers, "/g/NestedYML")
	nestedYAML := mustFind(t, consumers, "/g/NestedYAML")
	if !strings.Contains(rootRule.ID, "/a.yaml/") || !strings.Contains(nestedYML.ID, "/sub/b.yml/") || !strings.Contains(nestedYAML.ID, "/sub/c.yaml/") {
		t.Fatalf("file paths missing from ids: %v", ids(consumers))
	}

	slashRoot := filepath.ToSlash(root)
	one, err := New(slashRoot + "/*.yaml").Scan(context.Background())
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(one) != 1 {
		t.Fatalf("glob found %d: %v", len(one), ids(one))
	}
	mustFind(t, one, "/g/Root")

	yml, err := New(slashRoot + "/**/*.yml").Scan(context.Background())
	if err != nil {
		t.Fatalf("double star: %v", err)
	}
	if len(yml) != 1 {
		t.Fatalf("double star found %d: %v", len(yml), ids(yml))
	}
	mustFind(t, yml, "/g/NestedYML")

	nested, err := New(slashRoot + "/**/*.yaml").Scan(context.Background())
	if err != nil {
		t.Fatalf("double star yaml: %v", err)
	}
	if len(nested) != 2 {
		t.Fatalf("double star yaml found %d: %v", len(nested), ids(nested))
	}

	emptyDir := filepath.Join(root, "empty")
	if _, err := New(emptyDir).Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "no rule files") {
		t.Fatalf("empty dir: %v", err)
	}
	if _, err := New(slashRoot + "/none-*.yaml").Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "no files matched") {
		t.Fatalf("glob miss: %v", err)
	}
	if _, err := New(slashRoot + "/missing/**/*.yaml").Scan(context.Background()); err == nil {
		t.Fatal("missing double-star root returned nil error")
	}

	// A glob that matches a directory walks the rule files inside it.
	dirGlob, err := New(slashRoot + "/sub*").Scan(context.Background())
	if err != nil {
		t.Fatalf("directory glob: %v", err)
	}
	if len(dirGlob) != 2 {
		t.Fatalf("directory glob found %d: %v", len(dirGlob), ids(dirGlob))
	}
	mustFind(t, dirGlob, "/g/NestedYML")
	mustFind(t, dirGlob, "/g/NestedYAML")

	if _, err := New(slashRoot + "/[").Scan(context.Background()); !errors.Is(err, filepath.ErrBadPattern) {
		t.Fatalf("bad glob: %v", err)
	}
}

func TestScanDuplicateIDsAndSanitizedNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dup.yaml")
	writeFile(t, path, `
groups:
  - name: a/b
    rules:
      - alert: Same
        expr: up
      - alert: Same
        expr: up
      - expr: up
      - alert: Both
        record: both:recorded
        expr: prometheus_build_info
  - name: ""
    rules:
      - record: rec:ord
        expr: vector(1)
`)
	consumers, err := New(path).Scan(context.Background())
	if err == nil {
		t.Fatal("expected validation errors")
	}
	base := "promrules:" + displayPath(path)
	mustFind(t, consumers, base+"/a_b/Same")
	mustFind(t, consumers, base+"/a_b/Same#2")
	unnamed := mustFind(t, consumers, base+"/a_b/rule-3")
	if unnamed.Kind != graph.KindAlertRule {
		t.Fatalf("unnamed kind: %s", unnamed.Kind)
	}
	both := mustFind(t, consumers, base+"/a_b/Both")
	if both.Kind != graph.KindAlertRule || both.Refs[0].Name != "prometheus_build_info" {
		t.Fatalf("alert wins when both fields are set: %+v", both)
	}
	recorded := mustFind(t, consumers, base+"/group-2/rec:ord")
	if recorded.Kind != graph.KindRecordingRule || len(recorded.Refs) != 0 {
		t.Fatalf("vector recording rule: %+v", recorded)
	}
	if len(consumers) != 5 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}
}

func TestScanTemplateQueries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "query.yaml")
	writeFile(t, path, `
groups:
  - name: g
    rules:
      - alert: Literal
        expr: vector(1)
        annotations:
          summary: '{{ query "up" }}'
          graph: '{{ graphLink "rate(http_requests_total[5m])" }}'
          table: '{{ tableLink `+"`node_load1`"+` }}'
      - alert: Dynamic
        expr: vector(1)
        annotations:
          summary: '{{ query (printf "job:%s:errors" $labels.job) }}'
      - alert: Broken
        expr: vector(1)
        annotations:
          summary: '{{ query "this is not promql (((" }}'
`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	literal := mustFind(t, consumers, "/g/Literal")
	got := map[string]graph.Ref{}
	for _, ref := range literal.Refs {
		if ref.NamePattern == ".+" {
			t.Fatalf("literal queries invented a catch-all: %#v", literal.Refs)
		}
		got[ref.Name] = ref
	}
	for _, name := range []string{"up", "http_requests_total", "node_load1"} {
		ref, ok := got[name]
		if !ok || !ref.AllLabels {
			t.Fatalf("missing %s in %#v", name, literal.Refs)
		}
	}

	dynamic := mustFind(t, consumers, "/g/Dynamic")
	if !hasEveryMetric(dynamic.Refs) {
		t.Fatalf("dynamic query: %#v", dynamic.Refs)
	}
	broken := mustFind(t, consumers, "/g/Broken")
	if !hasEveryMetric(broken.Refs) {
		t.Fatalf("unparsed query: %#v", broken.Refs)
	}
}

func TestTemplateQueries(t *testing.T) {
	exprs, all := templateQueries(`{{ query "up" }}`, "see the query docs", `{{ $labels.query }}`)
	if all || !reflect.DeepEqual(exprs, []string{"up"}) {
		t.Fatalf("exprs=%v all=%v", exprs, all)
	}
	_, all = templateQueries(`{{ query (printf "%s" "up") }}`)
	if !all {
		t.Fatal("non-literal query should count as every metric")
	}
	exprs, all = templateQueries("{{ query \"sum(rate(http_requests_total[5m]))\" }}")
	if all || len(exprs) != 1 || exprs[0] != "sum(rate(http_requests_total[5m]))" {
		t.Fatalf("quoted expr: %v all=%v", exprs, all)
	}
}

func TestScanSymlinkedRules(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	writeRule(t, filepath.Join(real, "alerts.yaml"), "Linked")
	writeRule(t, filepath.Join(root, "direct.yaml"), "Direct")
	link := filepath.Join(root, "team")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}

	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	linked := mustFind(t, consumers, "/g/Linked")
	direct := mustFind(t, consumers, "/g/Direct")
	if !strings.Contains(linked.ID, "/team/") && !strings.Contains(linked.ID, "/real/") {
		t.Fatalf("linked rule id: %s", linked.ID)
	}
	if !strings.Contains(direct.ID, "/direct.yaml/") {
		t.Fatalf("direct rule id: %s", direct.ID)
	}

	slashRoot := filepath.ToSlash(root)
	nested, err := New(slashRoot + "/**/*.yaml").Scan(context.Background())
	if err != nil {
		t.Fatalf("double star: %v", err)
	}
	mustFind(t, nested, "/g/Linked")
	mustFind(t, nested, "/g/Direct")

	// A symlink used as the scan root is followed.
	viaLink, err := New(link).Scan(context.Background())
	if err != nil {
		t.Fatalf("symlink root: %v", err)
	}
	mustFind(t, viaLink, "/g/Linked")

	broken := filepath.Join(root, "gone.yaml")
	if err := os.Symlink(filepath.Join(root, "no-such.yaml"), broken); err != nil {
		t.Skipf("symlink: %v", err)
	}
	consumers, err = New(root).Scan(context.Background())
	if err == nil || !strings.Contains(err.Error(), broken) {
		t.Fatalf("broken symlink: %v", err)
	}
	if !hasID(consumers, "promrules:"+displayPath(root)) {
		t.Fatalf("broken symlink was not fail-closed: %v", ids(consumers))
	}
}

func TestScanCancelKeepsFileError(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "broken.yaml"), "groups: [")
	writeRule(t, filepath.Join(dir, "good.yaml"), "Up")

	ctx := &errAfter{Context: context.Background(), allow: 3}
	consumers, err := New(dir).Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	var ferr *FileError
	if !errors.As(err, &ferr) || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("file error dropped: %v", err)
	}
	if !hasID(consumers, "promrules:"+displayPath(filepath.Join(dir, "broken.yaml"))) {
		t.Fatalf("catch-all missing: %v", ids(consumers))
	}
	for _, c := range consumers {
		if strings.Contains(c.ID, "good.yaml") {
			t.Fatalf("scanned past cancel: %v", ids(consumers))
		}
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

func hasEveryMetric(refs []graph.Ref) bool {
	for _, ref := range refs {
		if ref.Signal == graph.SignalMetric && ref.NamePattern == ".+" && ref.AllLabels {
			return true
		}
	}
	return false
}

func TestScanVectorDoesNotInventRefs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vector.yaml")
	writeFile(t, path, `
groups:
  - name: g
    rules:
      - alert: Always
        expr: vector(1)
        annotations:
          summary: '{{ $labels.instance }}'
`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	got := mustFind(t, consumers, "/g/Always")
	if len(got.Refs) != 0 {
		t.Fatalf("template labels invented a metric: %#v", got.Refs)
	}
}

func TestScanCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	consumers, err := New(corpusPath(t)).Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(consumers) != 0 {
		t.Fatalf("consumers: %v", ids(consumers))
	}
}

func TestScanEmpty(t *testing.T) {
	if New().Name() != "promrules" {
		t.Fatalf("Name() = %q", New().Name())
	}
	consumers, err := New().Scan(context.Background())
	if err != nil || consumers != nil {
		t.Fatalf("empty scanner: %v, %v", consumers, err)
	}

	path := filepath.Join(t.TempDir(), "empty.yaml")
	writeFile(t, path, "")
	consumers, err = New(path).Scan(context.Background())
	if err != nil || len(consumers) != 0 {
		t.Fatalf("empty file: consumers=%v err=%v", ids(consumers), err)
	}
}

func TestTemplateLabels(t *testing.T) {
	labels, all := templateLabels(
		`pod {{ $labels.instance }}`,
		`{{ index $labels "foo-bar" }}`,
		`{{ $externalLabels.cluster }}`,
		`{{ .Labels.env }}`,
	)
	if all {
		t.Fatal("named fields set all")
	}
	got := append([]string(nil), labels...)
	sort.Strings(got)
	want := []string{"cluster", "env", "foo-bar", "instance"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("labels: got %v", got)
	}

	_, all = templateLabels(`{{ $labels }} and {{ $labels.instance }}`)
	if !all {
		t.Fatal("bare $labels should count as every label")
	}
	_, all = templateLabels(`{{ .Labels }}`)
	if !all {
		t.Fatal("bare .Labels should count as every label")
	}
}

func TestMatchDoubleStar(t *testing.T) {
	if !matchDoubleStar("rules/**/*.yaml", "rules/a/b.yaml") {
		t.Fatal("nested match")
	}
	if matchDoubleStar("rules/*.yaml", "rules/a/b.yaml") {
		t.Fatal("single star crossed a directory")
	}
	if !matchDoubleStar("**", "a/b.yaml") {
		t.Fatal("double star alone")
	}
	if matchDoubleStar("rules/**/*.yaml", "rules/a/b.yml") {
		t.Fatal("extension should not match")
	}
}

func TestCorpusExpectedRefs(t *testing.T) {
	dir := filepath.Dir(corpusPath(t))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var checked int
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (filepath.Ext(name) != ".yaml" && filepath.Ext(name) != ".yml") {
			continue
		}
		input := filepath.Join(dir, name)
		expected := strings.TrimSuffix(input, filepath.Ext(input)) + ".expected.json"
		if _, err := os.Stat(expected); err != nil {
			continue
		}
		consumers, err := New(input).Scan(context.Background())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := conformance.Check(input, consumers); err != nil {
			t.Errorf("%v", err)
		}
		checked++
	}
	if checked < 2 {
		t.Fatalf("checked %d corpus files, want at least the two excerpts", checked)
	}
}

// corpusPath is the rule file in the shared test corpus.
func corpusPath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "testdata", "corpus", "promrules", "http.yaml")
}

func writeRule(t *testing.T, path, alert string) {
	t.Helper()
	writeFile(t, path, `
groups:
  - name: g
    rules:
      - alert: `+alert+`
        expr: up
`)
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

func mustFind(t *testing.T, consumers []graph.Consumer, suffix string) graph.Consumer {
	t.Helper()
	var found []graph.Consumer
	for _, c := range consumers {
		if c.ID == suffix || strings.HasSuffix(c.ID, suffix) {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("suffix %q matched %d: %v", suffix, len(found), ids(consumers))
	}
	return found[0]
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
