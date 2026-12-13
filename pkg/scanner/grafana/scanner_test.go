package grafana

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
	consumers, err := New(corpusPath(t)).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(consumers) != 6 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}

	job := mustFind(t, consumers, "grafana:http/var/job")
	wantJob := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"job"},
	}}
	if job.Kind != graph.KindDashboard || job.Source != "grafana" || !reflect.DeepEqual(job.Refs, wantJob) {
		t.Fatalf("job var: %+v", job)
	}

	// count depends on how many series there are, so it reads every label.
	code := mustFind(t, consumers, "grafana:http/var/code")
	wantCode := []graph.Ref{{
		Signal:    graph.SignalMetric,
		Name:      "http_requests_total",
		AllLabels: true,
	}}
	if !reflect.DeepEqual(code.Refs, wantCode) {
		t.Fatalf("code var: %#v", code.Refs)
	}

	panel := mustFind(t, consumers, "grafana:http/panel/1")
	wantPanel := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"code", "instance", "job"},
	}}
	if !reflect.DeepEqual(panel.Refs, wantPanel) {
		t.Fatalf("panel 1: %#v", panel.Refs)
	}

	nested := mustFind(t, consumers, "grafana:http/panel/3")
	wantNested := []graph.Ref{{
		Signal:      graph.SignalMetric,
		NamePattern: ".+",
		Labels:      []string{"job", "pod"},
		AllLabels:   true,
	}}
	if !reflect.DeepEqual(nested.Refs, wantNested) {
		t.Fatalf("panel 3: %#v", nested.Refs)
	}

	names := mustFind(t, consumers, "grafana:http/panel/4")
	wantNames := []graph.Ref{{
		Signal:      graph.SignalMetric,
		NamePattern: "http_.*",
		AllLabels:   true,
	}}
	if !reflect.DeepEqual(names.Refs, wantNames) {
		t.Fatalf("panel 4: %#v", names.Refs)
	}

	logs := mustFind(t, consumers, "grafana:http/panel/5")
	if len(logs.Refs) != 0 {
		t.Fatalf("loki panel counted prometheus series: %#v", logs.Refs)
	}
	if hasID(consumers, "grafana:http/panel/2") {
		t.Fatal("collapsed row was a consumer")
	}
	if hasID(consumers, "grafana:http/var/env") {
		t.Fatal("custom variable was a consumer")
	}
}

func TestScanPartialExprFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mixed.json")
	writeFile(t, path, `{
		"uid": "mixed",
		"panels": [
			{
				"id": 1,
				"type": "timeseries",
				"targets": [
					{"expr": "up", "legendFormat": "{{instance}}"},
					{"expr": "this is not promql ((("}
				]
			}
		]
	}`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("a bad expression is not a file error: %v", err)
	}
	got := mustFind(t, consumers, "grafana:mixed/panel/1")
	if !hasEveryMetric(got.Refs) {
		t.Fatalf("bad target: %#v", got.Refs)
	}
	foundUp := false
	for _, ref := range got.Refs {
		if ref.Name == "up" && reflect.DeepEqual(ref.Labels, []string{"instance"}) && ref.AllLabels {
			foundUp = true
		}
	}
	if !foundUp {
		t.Fatalf("good target dropped: %#v", got.Refs)
	}
}

func TestScanUnreadableFileStillReportsSiblings(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	broken := filepath.Join(dir, "broken.json")
	missing := filepath.Join(dir, "missing.json")
	writeFile(t, good, `{"uid":"good","panels":[{"id":1,"type":"stat","targets":[{"expr":"up"}]}]}`)
	writeFile(t, broken, `{"panels":`)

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

	got := mustFind(t, consumers, "grafana:good/panel/1")
	if len(got.Refs) != 1 || got.Refs[0].Name != "up" {
		t.Fatalf("sibling panel: %+v", got)
	}
	brokenID := "grafana:" + displayPath(broken)
	if !hasID(consumers, brokenID) || !hasEveryMetric(mustFind(t, consumers, brokenID).Refs) {
		t.Fatalf("broken file was treated as no dashboards: %v", ids(consumers))
	}
	if !hasID(consumers, "grafana:"+displayPath(missing)) {
		t.Fatalf("missing file was treated as no dashboards: %v", ids(consumers))
	}
}

func TestScanPathsDirectoriesAndGlobs(t *testing.T) {
	root := t.TempDir()
	writeDash(t, filepath.Join(root, "a.json"), "root")
	writeDash(t, filepath.Join(root, "sub", "b.json"), "nested")
	writeFile(t, filepath.Join(root, "notes.txt"), "not a dashboard")

	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	if len(consumers) != 2 {
		t.Fatalf("directory consumers: %v", ids(consumers))
	}
	mustFind(t, consumers, "grafana:root/panel/1")
	mustFind(t, consumers, "grafana:nested/panel/1")

	globbed, err := New(filepath.Join(root, "*.json")).Scan(context.Background())
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(globbed) != 1 || !hasID(globbed, "grafana:root/panel/1") {
		t.Fatalf("glob: %v", ids(globbed))
	}

	slashRoot := filepath.ToSlash(root)
	nested, err := New(slashRoot + "/**/*.json").Scan(context.Background())
	if err != nil {
		t.Fatalf("double star: %v", err)
	}
	if len(nested) != 2 {
		t.Fatalf("double star: %v", ids(nested))
	}

	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(empty).Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "no dashboard files") {
		t.Fatalf("empty dir: %v", err)
	}
	if _, err := New(filepath.Join(root, "none-*.json")).Scan(context.Background()); err == nil {
		t.Fatal("empty glob should fail closed")
	}
	if _, err := New("[").Scan(context.Background()); err == nil {
		t.Fatal("bad glob should fail")
	}
}

func TestScanDuplicateIDsAndEmptyUID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "my dash.json")
	writeFile(t, path, `{
		"panels": [
			{"id": 4, "type": "stat", "targets": [{"expr": "up"}]},
			{"id": 4, "type": "stat", "targets": [{"expr": "up"}]}
		],
		"templating": {"list": [
			{"type": "query", "query": "label_values(job)"},
			{"name": "team/a", "type": "query", "query": "metrics(http_.*)"}
		]}
	}`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	mustFind(t, consumers, "grafana:my dash/panel/4")
	mustFind(t, consumers, "grafana:my dash/panel/4#2")
	one := mustFind(t, consumers, "grafana:my dash/var/var-1")
	if len(one.Refs) != 1 || one.Refs[0].NamePattern != ".+" || !reflect.DeepEqual(one.Refs[0].Labels, []string{"job"}) || !one.Refs[0].AllLabels {
		t.Fatalf("label_values(label): %#v", one.Refs)
	}
	metrics := mustFind(t, consumers, "grafana:my dash/var/team_a")
	if len(metrics.Refs) != 1 || metrics.Refs[0].NamePattern != "http_.*" || !metrics.Refs[0].AllLabels {
		t.Fatalf("metrics(): %#v", metrics.Refs)
	}
}

func TestScanVariablesAndDatasourceOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vars.json")
	writeFile(t, path, `{
		"uid": "vars",
		"templating": {"list": [
			{"name": "m", "type": "query", "query": "label_values(http_requests_total{code=\"500\"}, job)"},
			{"name": "loki", "type": "query", "datasource": "loki", "query": "label_values(up, job)"},
			{"name": "built", "type": "query", "query": "rate(up{job=\"[[job:regex]]\"}[$__range])"},
			{"name": "dollar", "type": "query", "query": "http_requests_total{job=\"$$\"}"}
		]},
		"panels": [
			{
				"id": 1,
				"type": "timeseries",
				"datasource": {"type": "prometheus", "uid": "prom"},
				"targets": [
					{"expr": "{job=\"api\"}", "datasource": {"type": "Loki", "uid": "loki"}},
					{"expr": "sum without (pod) (http_requests_total)", "legendFormat": "{{code}}"}
				]
			},
			{"id": 2, "type": "row", "targets": [{"expr": "up"}]},
			{"id": 3, "type": "stat", "libraryPanel": {"uid": "lib"}},
			{"id": 4, "type": "text"}
		]
	}`)
	wrapped := filepath.Join(dir, "wrapped.json")
	writeFile(t, wrapped, `{"meta":{"slug":"x"},"dashboard":{"uid":"wrap","panels":[{"id":7,"type":"stat","targets":[{"expr":"up"}]}]}}`)

	consumers, err := New(path, wrapped).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	m := mustFind(t, consumers, "grafana:vars/var/m")
	wantM := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"code", "job"},
	}}
	if !reflect.DeepEqual(m.Refs, wantM) {
		t.Fatalf("selector label_values: %#v", m.Refs)
	}
	loki := mustFind(t, consumers, "grafana:vars/var/loki")
	if len(loki.Refs) != 0 {
		t.Fatalf("loki variable: %#v", loki.Refs)
	}
	built := mustFind(t, consumers, "grafana:vars/var/built")
	wantBuilt := []graph.Ref{{
		Signal:    graph.SignalMetric,
		Name:      "up",
		Labels:    []string{"job"},
		AllLabels: true,
	}}
	if !reflect.DeepEqual(built.Refs, wantBuilt) {
		t.Fatalf("bracket variable: %#v", built.Refs)
	}
	dollar := mustFind(t, consumers, "grafana:vars/var/dollar")
	if len(dollar.Refs) != 1 || dollar.Refs[0].Name != "http_requests_total" || dollar.Refs[0].NamePattern != "" {
		t.Fatalf("escaped dollar: %#v", dollar.Refs)
	}

	panel := mustFind(t, consumers, "grafana:vars/panel/1")
	wantPanel := []graph.Ref{{
		Signal:    graph.SignalMetric,
		Name:      "http_requests_total",
		Labels:    []string{"code", "pod"},
		AllLabels: true,
	}}
	if !reflect.DeepEqual(panel.Refs, wantPanel) {
		t.Fatalf("datasource override: %#v", panel.Refs)
	}
	row := mustFind(t, consumers, "grafana:vars/panel/2")
	if len(row.Refs) != 1 || row.Refs[0].Name != "up" {
		t.Fatalf("row with a query: %#v", row.Refs)
	}
	lib := mustFind(t, consumers, "grafana:vars/panel/3")
	if !hasEveryMetric(lib.Refs) {
		t.Fatalf("library panel: %#v", lib.Refs)
	}
	text := mustFind(t, consumers, "grafana:vars/panel/4")
	if len(text.Refs) != 0 {
		t.Fatalf("text panel: %#v", text.Refs)
	}
	mustFind(t, consumers, "grafana:wrap/panel/7")
}

func TestScanOddJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "odd.json")
	writeFile(t, path, "\uFEFF"+`{
		"uid": "odd",
		"templating": {"list": [
			{"name": "n", "type": "query", "query": null},
			{"name": "num", "type": "query", "query": 12},
			{"name": "obj", "type": "query", "query": {"query": {"nested": true}}},
			{"name": "none", "type": "query", "query": "label_values()"},
			{"name": "all", "type": "query", "query": "metrics()"},
			{"name": "comment", "type": "query", "query": "# $unused"}
		]},
		"panels": [
			{
				"id": 1,
				"type": "stat",
				"datasource": {"type": 1},
				"targets": [
					{"expr": "up{job=\"a\"}", "legendFormat": "{{bad-name}} {{ok}}"},
					{"expr": "sum(up)"}
				]
			}
		]
	}`)
	box := filepath.Join(dir, "box")
	writeDash(t, filepath.Join(box, "one.json"), "boxed")

	consumers, err := New(path, box+"*").Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if refs := mustFind(t, consumers, "grafana:odd/var/n").Refs; len(refs) != 0 {
		t.Fatalf("null query: %#v", refs)
	}
	if refs := mustFind(t, consumers, "grafana:odd/var/num").Refs; len(refs) != 0 {
		t.Fatalf("numeric query: %#v", refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "grafana:odd/var/obj").Refs) {
		t.Fatal("nested query object should count as every metric")
	}
	if !hasEveryMetric(mustFind(t, consumers, "grafana:odd/var/none").Refs) || !hasEveryMetric(mustFind(t, consumers, "grafana:odd/var/all").Refs) {
		t.Fatal("empty label_values or metrics should count as every metric")
	}
	if !hasEveryMetric(mustFind(t, consumers, "grafana:odd/var/comment").Refs) {
		t.Fatal("variable in a comment still counts as used")
	}
	panel := mustFind(t, consumers, "grafana:odd/panel/1")
	want := []graph.Ref{{
		Signal:    graph.SignalMetric,
		Name:      "up",
		Labels:    []string{"job", "ok"},
		AllLabels: true,
	}}
	if !reflect.DeepEqual(panel.Refs, want) {
		t.Fatalf("merged panel: %#v", panel.Refs)
	}
	mustFind(t, consumers, "grafana:boxed/panel/1")

	if left, right, ok := splitLastArg(`up{job="a,b"}, job`); !ok || left != `up{job="a,b"}` || right != "job" {
		t.Fatalf("comma inside a matcher: %q %q %v", left, right, ok)
	}
	if unquote("'job'") != "job" || unquote("`job`") != "job" || unquote("job") != "job" {
		t.Fatal("unquote")
	}
	if !isLegendName("ok") || isLegendName("bad-name") || isLegendName("") {
		t.Fatal("legend names")
	}
}

func TestPrepareExpr(t *testing.T) {
	got, metricVar := prepareExpr(`sum by (code) (rate(http_requests_total{job="$job"}[${__rate_interval}]))`)
	want := `sum by (code) (rate(http_requests_total{job=".*"}[5m]))`
	if got != want || metricVar {
		t.Fatalf("prepare: %q metricVar=%v", got, metricVar)
	}
	got, metricVar = prepareExpr("rate($metric{job=`[[job]]`}[5m])")
	if !metricVar || got != "rate("+varMetric+"{job=`.*`}[5m])" {
		t.Fatalf("metric var: %q %v", got, metricVar)
	}
	if left, right, ok := splitLastArg(`count by (job, code) (up), instance`); !ok || left != "count by (job, code) (up)" || right != "instance" {
		t.Fatalf("split: %q %q %v", left, right, ok)
	}
	if _, _, ok := splitLastArg("job"); ok {
		t.Fatal("single arg split")
	}
}

func TestScanSymlinkedDashboards(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	writeDash(t, filepath.Join(real, "dash.json"), "linked")
	link := filepath.Join(root, "team")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	mustFind(t, consumers, "grafana:linked/panel/1")

	broken := filepath.Join(root, "gone")
	if err := os.Symlink(filepath.Join(root, "missing-target"), broken); err != nil {
		t.Fatal(err)
	}
	failed, err := New(root).Scan(context.Background())
	rootID := "grafana:" + displayPath(root)
	if err == nil || !hasEveryMetric(mustFind(t, failed, rootID).Refs) {
		t.Fatalf("broken symlink should fail closed: %v %v", err, ids(failed))
	}
}

func TestScanCancelKeepsFileError(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "broken.json"), `{"panels":`)
	writeDash(t, filepath.Join(dir, "good.json"), "good")

	ctx := &errAfter{Context: context.Background(), allow: 3}
	consumers, err := New(dir).Scan(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	var ferr *FileError
	if !errors.As(err, &ferr) || !strings.Contains(err.Error(), "broken.json") {
		t.Fatalf("file error dropped: %v", err)
	}
	if !hasID(consumers, "grafana:"+displayPath(filepath.Join(dir, "broken.json"))) {
		t.Fatalf("catch-all missing: %v", ids(consumers))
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
	consumers, err := New(corpusPath(t)).Scan(ctx)
	if !errors.Is(err, context.Canceled) || len(consumers) != 0 {
		t.Fatalf("canceled: %v %v", err, ids(consumers))
	}
}

func TestScanEmpty(t *testing.T) {
	if New().Name() != "grafana" {
		t.Fatalf("Name() = %q", New().Name())
	}
	consumers, err := New().Scan(context.Background())
	if err != nil || consumers != nil {
		t.Fatalf("empty scanner: %v %v", consumers, err)
	}

	path := filepath.Join(t.TempDir(), "empty.json")
	writeFile(t, path, " \n")
	consumers, err = New(path).Scan(context.Background())
	if err == nil || !hasEveryMetric(mustFind(t, consumers, "grafana:"+displayPath(path)).Refs) {
		t.Fatalf("empty file: %v %v", err, ids(consumers))
	}

	blank := filepath.Join(t.TempDir(), "blank.json")
	writeFile(t, blank, `{}`)
	consumers, err = New(blank).Scan(context.Background())
	if err != nil || len(consumers) != 0 {
		t.Fatalf("empty dashboard: %v %v", err, ids(consumers))
	}
}

func TestMatchDoubleStar(t *testing.T) {
	if !matchDoubleStar("a/**/b.json", "a/x/y/b.json") {
		t.Fatal("nested match")
	}
	if matchDoubleStar("a/*.json", "a/x/b.json") {
		t.Fatal("single star crossed a directory")
	}
	if !matchDoubleStar("a/**", "a/b.json") {
		t.Fatal("** did not match a nested file")
	}
	if matchDoubleStar("a/**", "b/a.json") {
		t.Fatal("** matched the wrong directory")
	}
	if !matchDoubleStar("**", "a/b") {
		t.Fatal("bare **")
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

// corpusPath is the Grafana dashboard in the shared test corpus.
func corpusPath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "testdata", "corpus", "grafana", "http.json")
}

func writeDash(t *testing.T, path, uid string) {
	t.Helper()
	writeFile(t, path, `{"uid":"`+uid+`","panels":[{"id":1,"type":"stat","targets":[{"expr":"up"}]}]}`)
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
	inputs, err := conformance.Inputs(filepath.Dir(corpusPath(t)), ".json")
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
