package perses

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
	if len(consumers) != 4 {
		t.Fatalf("got %d consumers: %v", len(consumers), ids(consumers))
	}

	rate := mustFind(t, consumers, "perses:checkout/http/rate")
	if rate.Kind != graph.KindDashboard || rate.Source != "perses" {
		t.Fatalf("rate: %+v", rate)
	}
	wantRate := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"code", "job"},
	}}
	if !reflect.DeepEqual(rate.Refs, wantRate) {
		t.Fatalf("rate refs: %#v", rate.Refs)
	}

	latency := mustFind(t, consumers, "perses:checkout/http/latency")
	wantLatency := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_request_duration_seconds_bucket",
		Labels: []string{"job", "le"},
	}}
	if !reflect.DeepEqual(latency.Refs, wantLatency) {
		t.Fatalf("latency refs: %#v", latency.Refs)
	}

	job := mustFind(t, consumers, "perses:checkout/http/var/job")
	wantJob := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"code", "job"},
	}}
	if !reflect.DeepEqual(job.Refs, wantJob) {
		t.Fatalf("job refs: %#v", job.Refs)
	}
	if hasID(consumers, "perses:checkout/http/var/title") {
		t.Fatal("text variable was recorded")
	}

	up := mustFind(t, consumers, "perses:payments/grpc/up")
	wantUp := []graph.Ref{{
		Signal:    graph.SignalMetric,
		Name:      "up",
		Labels:    []string{"job"},
		AllLabels: true,
	}}
	if !reflect.DeepEqual(up.Refs, wantUp) {
		t.Fatalf("up refs: %#v", up.Refs)
	}
}

func TestScanEdges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "edges.yaml")
	writeFile(t, path, `
kind: Dashboard
metadata:
  name: team/a
spec:
  project: ops
  variables:
    - kind: TextVariable
      spec:
        name: note
        value: hi
    - kind: ListVariable
      spec:
        name: env
        plugin:
          kind: PrometheusLabelValuesVariable
          spec:
            labelName: env
    - kind: ListVariable
      spec:
        name: blank
        plugin:
          kind: PrometheusLabelValuesVariable
    - kind: ListVariable
      spec:
        name: names
        plugin:
          kind: PrometheusLabelNamesVariable
          spec:
            matchers:
              - up
              - ""
    - kind: ListVariable
      spec:
        name: jobs
        plugin:
          kind: PrometheusPromQLVariable
          spec:
            expr: 'group by (job) (up)'
            labelName: job
    - kind: ListVariable
      spec:
        name: custom
        plugin:
          kind: CustomVariable
    - kind: ListVariable
      spec:
        plugin:
          kind: PrometheusPromQLVariable
  annotations:
    - display:
        name: deploys
      plugin:
        kind: PrometheusPromQLAnnotation
        spec:
          expr: 'changes(kube_deployment_status_observed_generation[5m]) > 0'
    - plugin:
        kind: OtherAnnotation
  panels:
    sql:
      spec:
        queries:
          - spec:
              plugin:
                kind: SQLTimeSeriesQuery
                spec:
                  query: select 1
    mixed:
      spec:
        queries:
          - spec:
              plugin:
                kind: PrometheusTimeSeriesQuery
                spec:
                  query: "this is not promql ((("
          - spec:
              plugin:
                kind: PrometheusTimeSeriesQuery
                spec:
                  query: node_load1
                  seriesNameFormat: "{{pod}} {{bad-name}}"
    escaped:
      spec:
        queries:
          - spec:
              plugin:
                kind: PrometheusTimeSeriesQuery
                spec:
                  query: 'sum(rate(http_requests_total{job="$$api"}[5m]))'
    dyn:
      spec:
        queries:
          - spec:
              plugin:
                kind: PrometheusTimeSeriesQuery
                spec:
                  query: 'sum($metric)'
    emptyq:
      spec:
        queries:
          - spec:
              plugin:
                kind: PrometheusTimeSeriesQuery
                spec:
                  query: "  "
    note:
      spec:
        display:
          name: Text
`)
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if hasID(consumers, "perses:ops/team_a/var/note") {
		t.Fatal("text variable was recorded")
	}

	env := mustFind(t, consumers, "perses:ops/team_a/var/env")
	wantEnv := []graph.Ref{{
		Signal:      graph.SignalMetric,
		NamePattern: ".+",
		Labels:      []string{"env"},
		AllLabels:   true,
	}}
	if !reflect.DeepEqual(env.Refs, wantEnv) {
		t.Fatalf("env: %#v", env.Refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "perses:ops/team_a/var/blank").Refs) {
		t.Fatal("blank label variable")
	}

	names := mustFind(t, consumers, "perses:ops/team_a/var/names")
	if len(names.Refs) != 1 || names.Refs[0].Name != "up" || !names.Refs[0].AllLabels {
		t.Fatalf("names: %#v", names.Refs)
	}
	jobs := mustFind(t, consumers, "perses:ops/team_a/var/jobs")
	wantJobs := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "up",
		Labels: []string{"job"},
	}}
	if !reflect.DeepEqual(jobs.Refs, wantJobs) {
		t.Fatalf("jobs: %#v", jobs.Refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "perses:ops/team_a/var/custom").Refs) {
		t.Fatal("custom variable")
	}
	if !hasEveryMetric(mustFind(t, consumers, "perses:ops/team_a/var/var-6").Refs) {
		t.Fatal("empty promql variable name")
	}

	deploys := mustFind(t, consumers, "perses:ops/team_a/ann/deploys")
	if len(deploys.Refs) != 1 || deploys.Refs[0].Name != "kube_deployment_status_observed_generation" || !deploys.Refs[0].AllLabels {
		t.Fatalf("annotation: %#v", deploys.Refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "perses:ops/team_a/ann/annotation-2").Refs) {
		t.Fatal("unknown annotation")
	}
	if !hasEveryMetric(mustFind(t, consumers, "perses:ops/team_a/sql").Refs) {
		t.Fatal("sql panel")
	}

	mixed := mustFind(t, consumers, "perses:ops/team_a/mixed")
	if !hasEveryMetric(mixed.Refs) {
		t.Fatalf("bad query: %#v", mixed.Refs)
	}
	foundLoad := false
	for _, ref := range mixed.Refs {
		if ref.Name == "node_load1" && ref.AllLabels && reflect.DeepEqual(ref.Labels, []string{"pod"}) {
			foundLoad = true
		}
	}
	if !foundLoad {
		t.Fatalf("legend query dropped: %#v", mixed.Refs)
	}

	escaped := mustFind(t, consumers, "perses:ops/team_a/escaped")
	wantEscaped := []graph.Ref{{
		Signal: graph.SignalMetric,
		Name:   "http_requests_total",
		Labels: []string{"job"},
	}}
	if !reflect.DeepEqual(escaped.Refs, wantEscaped) {
		t.Fatalf("escaped: %#v", escaped.Refs)
	}
	dyn := mustFind(t, consumers, "perses:ops/team_a/dyn")
	if len(dyn.Refs) != 1 || dyn.Refs[0].Name != "" || dyn.Refs[0].NamePattern != ".+" || !dyn.Refs[0].AllLabels {
		t.Fatalf("dyn: %#v", dyn.Refs)
	}
	if !hasEveryMetric(mustFind(t, consumers, "perses:ops/team_a/emptyq").Refs) {
		t.Fatal("empty query")
	}
	note := mustFind(t, consumers, "perses:ops/team_a/note")
	if len(note.Refs) != 0 {
		t.Fatalf("text panel: %#v", note.Refs)
	}
}

func TestScanJSONAndBare(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "j.json")
	writeFile(t, jsonPath, "\uFEFF"+`{"kind":"Dashboard","metadata":{"name":"j","project":"p"},"spec":{"panels":{"up":{"spec":{"queries":[{"spec":{"plugin":{"kind":"PrometheusTimeSeriesQuery","spec":{"query":"up"}}}}]}}}}}`)
	consumers, err := New(jsonPath).Scan(context.Background())
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	up := mustFind(t, consumers, "perses:p/j/up")
	if len(up.Refs) != 1 || up.Refs[0].Name != "up" || !up.Refs[0].AllLabels {
		t.Fatalf("json refs: %#v", up.Refs)
	}

	bare := filepath.Join(dir, "bare.yaml")
	writeFile(t, bare, "panels:\n  main:\n    queries:\n      - plugin:\n          kind: PrometheusTimeSeriesQuery\n          spec:\n            query: up\n")
	consumers, err = New(bare).Scan(context.Background())
	if err != nil {
		t.Fatalf("bare: %v", err)
	}
	mustFind(t, consumers, "perses:default/bare/main")

	specProj := filepath.Join(dir, "spec.yaml")
	writeFile(t, specProj, "kind: Dashboard\nmetadata:\n  name: specproj\nspec:\n  project: team\n  panels:\n    main:\n      spec:\n        queries:\n          - spec:\n              plugin:\n                kind: PrometheusTimeSeriesQuery\n                spec:\n                  query: node_load1\n")
	consumers, err = New(specProj).Scan(context.Background())
	if err != nil {
		t.Fatalf("spec project: %v", err)
	}
	load := mustFind(t, consumers, "perses:team/specproj/main")
	if len(load.Refs) != 1 || load.Refs[0].Name != "node_load1" || !load.Refs[0].AllLabels {
		t.Fatalf("spec project refs: %#v", load.Refs)
	}
}

func TestScanEmpty(t *testing.T) {
	if got, err := New().Scan(context.Background()); err != nil || len(got) != 0 {
		t.Fatalf("empty scanner: %v %v", got, err)
	}
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.yaml")
	writeFile(t, empty, "")
	if got, err := New(empty).Scan(context.Background()); err != nil || len(got) != 0 {
		t.Fatalf("empty file: %v %v", err, ids(got))
	}
	blank := filepath.Join(dir, "blank.yaml")
	writeFile(t, blank, "kind: Dashboard\nmetadata:\n  name: empty\n  project: p\n")
	if got, err := New(blank).Scan(context.Background()); err != nil || len(got) != 0 {
		t.Fatalf("empty dashboard: %v %v", err, ids(got))
	}
	other := filepath.Join(dir, "other.yaml")
	writeFile(t, other, "kind: ConfigMap\nmetadata:\n  name: x\n")
	got, err := New(other).Scan(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not a perses dashboard") {
		t.Fatalf("configmap: %v", err)
	}
	if !hasEveryMetric(mustFind(t, got, "perses:"+displayPath(other)).Refs) {
		t.Fatal("configmap catch-all")
	}
	ferr := &FileError{Path: "a.yaml", Err: os.ErrNotExist}
	if !strings.Contains(ferr.Error(), "a.yaml") || !errors.Is(ferr, os.ErrNotExist) {
		t.Fatal(ferr)
	}
	if New(empty).Name() != "perses" {
		t.Fatal("name")
	}
}

func TestScanUnreadableFileStillReportsSiblings(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yaml")
	writeFile(t, good, dashYAML("up", "up"))
	missing := filepath.Join(dir, "missing.yaml")
	broken := filepath.Join(dir, "broken.yaml")
	writeFile(t, broken, "kind: [\n")
	consumers, err := New(good, missing, broken).Scan(context.Background())
	if err == nil || !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("errors: %v", err)
	}
	mustFind(t, consumers, "perses:p/up/main")
	if !hasEveryMetric(mustFind(t, consumers, "perses:"+displayPath(missing)).Refs) {
		t.Fatal("missing file")
	}
	if !hasEveryMetric(mustFind(t, consumers, "perses:"+displayPath(broken)).Refs) {
		t.Fatal("broken file")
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

func TestScanDuplicate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dup.yaml")
	writeFile(t, path, dashYAML("team/a", "up")+"---\n"+dashYAML("team/a", "node_load1"))
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	first := mustFind(t, consumers, "perses:p/team_a/main")
	if len(first.Refs) != 1 || first.Refs[0].Name != "up" {
		t.Fatalf("first: %#v", first.Refs)
	}
	second := mustFind(t, consumers, "perses:p/team_a/main#2")
	if len(second.Refs) != 1 || second.Refs[0].Name != "node_load1" {
		t.Fatalf("second: %#v", second.Refs)
	}
}

func TestScanGlobsAndCancel(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.yaml"), dashYAML("root", "up"))
	writeFile(t, filepath.Join(root, "sub", "b.yaml"), dashYAML("nested", "up"))
	writeFile(t, filepath.Join(root, "broken.yaml"), "kind: [\n")
	writeFile(t, filepath.Join(root, "notes.txt"), "ignore")

	star, err := New(filepath.Join(root, "*.yaml")).Scan(context.Background())
	if err == nil || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("star: %v", err)
	}
	mustFind(t, star, "perses:p/root/main")

	nested, err := New(filepath.ToSlash(root) + "/**/*.yaml").Scan(context.Background())
	if err == nil || !strings.Contains(err.Error(), "broken.yaml") {
		t.Fatalf("broken file: %v", err)
	}
	mustFind(t, nested, "perses:p/root/main")
	mustFind(t, nested, "perses:p/nested/main")
	if _, err := New("[").Scan(context.Background()); err == nil {
		t.Fatal("bad glob should fail")
	}
	if !matchDoubleStar("a/**/b.yaml", "a/x/b.yaml") || matchDoubleStar("a/*.yaml", "a/x/b.yaml") || !matchDoubleStar("a/**", "a") {
		t.Fatal("glob match")
	}

	ctx := &errAfter{Context: context.Background(), allow: 3}
	dir := filepath.Join(root, "cancel")
	writeFile(t, filepath.Join(dir, "broken.yaml"), "kind: [\n")
	writeFile(t, filepath.Join(dir, "good.yaml"), dashYAML("good", "up"))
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
	writeFile(t, filepath.Join(real, "dash.yaml"), dashYAML("linked", "up"))
	link := filepath.Join(root, "team")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	consumers, err := New(root).Scan(context.Background())
	if err != nil {
		t.Fatalf("directory: %v", err)
	}
	mustFind(t, consumers, "perses:p/linked/main")
}

func TestScanPaths(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.yaml"), dashYAML("root", "up"))
	writeFile(t, filepath.Join(root, "sub", "b.yml"), dashYAML("nested", "node_load1"))
	writeFile(t, filepath.Join(root, "c.json"), `{"kind":"Dashboard","metadata":{"name":"json","project":"p"},"spec":{"panels":{"main":{"spec":{"queries":[{"spec":{"plugin":{"kind":"PrometheusTimeSeriesQuery","spec":{"query":"up"}}}}]}}}}}`)
	consumers, err := New(root).Scan(context.Background())
	if err != nil || len(consumers) != 3 {
		t.Fatalf("directory: %v %v", err, ids(consumers))
	}
	empty := filepath.Join(root, "empty")
	if err := os.Mkdir(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(empty).Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "no perses dashboards") {
		t.Fatalf("empty dir: %v", err)
	}
}

func dashYAML(name, query string) string {
	return "kind: Dashboard\nmetadata:\n  name: " + name + "\n  project: p\nspec:\n  panels:\n    main:\n      spec:\n        queries:\n          - spec:\n              plugin:\n                kind: PrometheusTimeSeriesQuery\n                spec:\n                  query: " + query + "\n"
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

func corpusPath(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "testdata", "corpus", "perses", name)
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
	inputs, err := conformance.Inputs(filepath.Dir(corpusPath(t, "http.yaml")), ".yaml", ".yml", ".json")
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
