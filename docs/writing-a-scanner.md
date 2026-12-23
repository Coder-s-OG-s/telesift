# Writing a scanner

A scanner reads one source that *uses* telemetry (a dashboard tool, a rule format, an SLO format, a query log) and tells telesift which metrics and labels each thing in it reads. This page walks through a small, complete scanner from the first line of code to `telesift scan`, so you can add one by following it.

Read the [architecture overview](architecture.md) first if you haven't. It explains where scanners sit in a scan.

## Contents

- [What a scanner returns](#what-a-scanner-returns)
- [The golden rule](#the-golden-rule)
- [Worked example: a query list scanner](#worked-example-a-query-list-scanner)
- [Tests](#tests)
- [Wire it into telesift.yaml](#wire-it-into-telesiftyaml)
- [Docs and the pull request](#docs-and-the-pull-request)

## What a scanner returns

A scanner implements `scanner.Scanner` from [`pkg/scanner`](../pkg/scanner/scanner.go):

```go
type Scanner interface {
    Name() string
    Scan(ctx context.Context) ([]graph.Consumer, error)
}
```

`Scan` returns one `graph.Consumer` for each thing that reads telemetry: a dashboard panel, an alert rule, an SLO, a logged query. A consumer has:

| Field | What to put in it |
| --- | --- |
| `ID` | Unique across the whole graph. Start it with the scanner name and a colon, then something a person can find in the source, for example `grafana:<dashboard uid>/panel/<panel id>` or `sloth:<service>/<slo name>`. If two things could get the same ID, add a suffix such as `#2` rather than dropping one. |
| `Kind` | One of the `graph.Kind...` constants: `KindDashboard`, `KindAlertRule`, `KindRecordingRule`, `KindSLO` or `KindQuery`. |
| `Source` | The scanner name, the same string `Name()` returns. |
| `Refs` | One `graph.Ref` for each metric the consumer reads. |

A `graph.Ref` says which metric is read and which of its labels:

- `Name` is the exact metric name. When you can't tell the name exactly (a regex matcher, a template variable), set `NamePattern` to an RE2 pattern instead. Never guess a name.
- `Labels` are the labels the consumer reads: matchers, `by (...)` lists, joins, legends.
- `AllLabels: true` means the consumer may depend on any label, for example a panel that shows raw series.

Most sources hold PromQL. Don't parse it yourself: [`promql.Refs`](../pkg/promql/promql.go) turns an expression into refs and already handles aggregations, joins, `label_replace`, regex names and the rest. It returns an error when the expression doesn't parse.

## The golden rule

> When in doubt, count it as used. A missed saving is fine. A silenced alert is not.

A consumer your scanner leaves out looks exactly like telemetry nobody uses, and telesift may then recommend dropping it. So:

1. **A query you can't parse reads every metric.** Use a ref with `NamePattern: ".+"` and `AllLabels: true`.
2. **A file you can't read reads every metric too.** Return a consumer for the file with that ref, and return an error that names the file.
3. **Return what you could read, plus the error.** One bad file must not hide the good ones, and must never turn into "no consumers". `telesift scan` stops when a scanner returns an error, so a partial result is never used for recommendations, but tests and other callers can still see what was found.
4. **Use a pattern or `AllLabels`, never a guess.** If a template variable stands where the metric name goes, the name is `.+`. If you can't tell which labels are read, set `AllLabels`.
5. **Check `ctx.Err()` between files** and stop when the context is done.

The [architecture overview](architecture.md#the-golden-rule-in-code) lists where each existing scanner applies these rules. Add a row for yours.

## Worked example: a query list scanner

The example reads a *query list*: a text file with one PromQL query per line, such as the queries a runbook asks on-call engineers to run. Blank lines and lines that start with `#` are skipped. It is small on purpose. A real format would usually be YAML or JSON, but the steps are the same.

The code goes in `pkg/scanner/querylist/scanner.go`. Each new scanner gets its own package under `pkg/scanner/<name>/`.

```go
// Package querylist scans plain-text query lists for the metrics they use.
//
// A query list is a file with one PromQL query per line, such as the
// queries a runbook tells on-call engineers to run. Blank lines and lines
// that start with # are skipped.
//
// Each query is one query consumer. A query that cannot be parsed counts as
// every metric. A file that cannot be read counts as every metric too, and
// the other files are still returned.
package querylist

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/promql"
)

// Scanner reads query list files.
type Scanner struct {
	paths []string
}

// New returns a scanner for the given files.
func New(paths ...string) *Scanner {
	return &Scanner{paths: append([]string(nil), paths...)}
}

// Name implements scanner.Scanner.
func (*Scanner) Name() string { return "querylist" }

// Scan reads every configured file. On a partial failure the returned
// consumers are still usable: parsed queries are exact, and each file that
// could not be read counts as using every metric.
func (s *Scanner) Scan(ctx context.Context) ([]graph.Consumer, error) {
	var consumers []graph.Consumer
	var errs []error
	seen := map[string]int{}
	for _, path := range s.paths {
		if err := ctx.Err(); err != nil {
			return sorted(consumers), errors.Join(append(errs, err)...)
		}
		found, err := scanFile(path, seen)
		consumers = append(consumers, found...)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	return sorted(consumers), errors.Join(errs...)
}

func scanFile(path string, seen map[string]int) ([]graph.Consumer, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		// Golden rule: a file we can't read may hold any query.
		return []graph.Consumer{{
			ID:     uniqueID(seen, "querylist:"+displayPath(path)),
			Kind:   graph.KindQuery,
			Source: "querylist",
			Refs:   []graph.Ref{everyMetric()},
		}}, err
	}

	var consumers []graph.Consumer
	lines := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; lines.Scan(); n++ {
		query := strings.TrimSpace(lines.Text())
		if query == "" || strings.HasPrefix(query, "#") {
			continue
		}
		refs, err := promql.Refs(query)
		if err != nil {
			// Golden rule: a query we can't parse may read anything.
			refs = []graph.Ref{everyMetric()}
		}
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, fmt.Sprintf("querylist:%s/line/%d", displayPath(path), n)),
			Kind:   graph.KindQuery,
			Source: "querylist",
			Refs:   refs,
		})
	}
	if err := lines.Err(); err != nil {
		consumers = append(consumers, graph.Consumer{
			ID:     uniqueID(seen, "querylist:"+displayPath(path)),
			Kind:   graph.KindQuery,
			Source: "querylist",
			Refs:   []graph.Ref{everyMetric()},
		})
		return consumers, err
	}
	return consumers, nil
}

func everyMetric() graph.Ref {
	return graph.Ref{Signal: graph.SignalMetric, NamePattern: ".+", AllLabels: true}
}

// uniqueID adds #2, #3 and so on to an ID that was already used, for
// example when the same file is listed twice. graph.AddConsumer rejects
// duplicate IDs, and dropping one could hide a consumer.
func uniqueID(seen map[string]int, id string) string {
	seen[id]++
	if seen[id] == 1 {
		return id
	}
	return fmt.Sprintf("%s#%d", id, seen[id])
}

func displayPath(p string) string {
	return filepath.ToSlash(filepath.Clean(p))
}

func sorted(consumers []graph.Consumer) []graph.Consumer {
	sort.Slice(consumers, func(i, j int) bool { return consumers[i].ID < consumers[j].ID })
	return consumers
}
```

Things to notice:

- The package comment says what the scanner reads and how it applies the golden rule. Reviewers read it first.
- Every exported name has a doc comment. The linter checks this.
- IDs come from the file path and line number, so they are unique and point a reader at the query. Paths go through `filepath.ToSlash`, so IDs are the same on Windows.
- `promql.Refs` does all the PromQL work. The scanner only decides what to do when it fails.
- Results are sorted by ID, so output is stable.

This example takes exact file paths only. The other file-based scanners (for example [`sloth`](../pkg/scanner/sloth)) also accept directories, `*` and `**` globs, and report a glob that matches nothing as an error. Do the same in a real scanner, keeping your own file extensions.

## Tests

A scanner needs three kinds of test. CI runs them all on Linux, macOS and Windows.

### Unit tests

Put them in `pkg/scanner/querylist/scanner_test.go`, next to the code. Cover the normal case and each fail-closed case: a query that doesn't parse, a file that is missing, and anything specific to your format.

```go
package querylist

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Coder-s-OG-s/telesift/pkg/graph"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner"
	"github.com/Coder-s-OG-s/telesift/pkg/scanner/conformance"
)

var _ scanner.Scanner = (*Scanner)(nil)

func TestScan(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queries.txt")
	body := "# comment\nsum by (job) (up)\n\nnot valid promql (\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	consumers, err := New(path).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(consumers) != 2 {
		t.Fatalf("got %d consumers, want 2", len(consumers))
	}
	up := consumers[0]
	if up.Kind != graph.KindQuery || up.Refs[0].Name != "up" {
		t.Fatalf("line 2: %+v", up)
	}
	// A query that doesn't parse counts as every metric.
	broken := consumers[1]
	if broken.Refs[0].NamePattern != ".+" || !broken.Refs[0].AllLabels {
		t.Fatalf("line 4: %+v", broken)
	}
}

func TestScanMissingFile(t *testing.T) {
	consumers, err := New(filepath.Join(t.TempDir(), "missing.txt")).Scan(context.Background())
	if err == nil {
		t.Fatal("a missing file must be an error")
	}
	// It still counts as every metric, so nothing it might use looks unused.
	if len(consumers) != 1 || consumers[0].Refs[0].NamePattern != ".+" {
		t.Fatalf("missing file: %+v", consumers)
	}
}

func TestScanSameFileTwice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queries.txt")
	if err := os.WriteFile(path, []byte("up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	consumers, err := New(path, path).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	g := graph.New()
	for _, c := range consumers {
		if err := g.AddConsumer(c); err != nil {
			t.Fatal(err)
		}
	}
}
```

The `var _ scanner.Scanner = (*Scanner)(nil)` line makes the build fail if the type stops implementing the interface.

### A corpus file and an expected file

The shared corpus in [`testdata/corpus/`](../testdata/corpus/) holds real inputs for every scanner. Add a directory for yours with at least one input:

`testdata/corpus/querylist/oncall.txt`

```text
# Queries from the checkout on-call runbook.
sum by (code) (rate(http_requests_total{job="checkout"}[5m]))

histogram_quantile(0.99, sum by (le) (rate(http_request_duration_seconds_bucket[5m])))
up{job="checkout"}
```

Next to it, write `oncall.expected.json`. It lists every metric and label the input really reads, worked out by reading the queries yourself, not by copying what the scanner prints. Otherwise a scanner bug ends up in the expected file and the test proves nothing.

```json
{
  "refs": [
    {
      "name": "http_requests_total",
      "labels": ["code", "job"],
      "allLabels": false
    },
    {
      "name": "http_request_duration_seconds_bucket",
      "labels": ["le"],
      "allLabels": false
    },
    {
      "name": "up",
      "labels": ["job"],
      "allLabels": true
    }
  ]
}
```

- `labels` are labels the scanner must report for that metric.
- `allLabels: true` means the scanner must mark every label as read. Use it where the query really keeps every label, like the bare `up{job="checkout"}` selector.
- Extra refs and extra labels from the scanner are fine. A missing name, a missing label or a missing `allLabels` fails.

If the file comes from a real project, say where in [`testdata/corpus/SOURCES.md`](../testdata/corpus/SOURCES.md), with its license, and remove hostnames, tokens and customer names first.

### The conformance test

[`pkg/scanner/conformance`](../pkg/scanner/conformance/conformance.go) compares a scanner's consumers with an expected file. Run it on your corpus input:

```go
func TestCorpusExpectedRefs(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "..", "..", "..", "testdata", "corpus", "querylist")
	input := filepath.Join(dir, "oncall.txt")
	consumers, err := New(input).Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := conformance.Check(input, consumers); err != nil {
		t.Error(err)
	}
}
```

Before you commit, change a label in the expected file to one the input doesn't use and check that the test fails. A conformance test that can't fail is worse than none.

## Wire it into telesift.yaml

A scanner does nothing until `telesift scan` builds it. That takes four small changes.

**1. The config field** in [`internal/config/config.go`](../internal/config/config.go). Add a section to `Config`, a field to `Overrides` for the command-line flag, apply the flag in `apply`, and validate the list in `validate`:

```go
// Config gets a section for the new source.
type Config struct {
	// ...
	QueryLists QueryLists `json:"queryLists"`
	// ...
}

// QueryLists lists plain-text query list files.
type QueryLists struct {
	Files []string `json:"files"`
}

// Overrides gets a field for the flag.
type Overrides struct {
	// ...
	QueryLists []string
	// ...
}

// In apply: a flag replaces the file's list.
if len(over.QueryLists) > 0 {
	cfg.QueryLists.Files = append([]string(nil), over.QueryLists...)
}

// In validate: an empty entry is an error named by its field path.
addList(&errs, "queryLists.files", cfg.QueryLists.Files)
```

Secrets never go in the file itself. If your source needs a token, add `...TokenFile` and `...TokenEnv` fields, like `grafana`, and read them with `readSecret` in `sources.go`.

**2. The flag** in [`internal/cli/root.go`](../internal/cli/root.go), next to the others:

```go
flags.StringArrayVar(&over.QueryLists, "query-list", nil, "query list file (repeatable, overrides the config file)")
```

**3. The builder** in [`internal/cli/sources.go`](../internal/cli/sources.go). It turns the config into your scanner:

```go
func buildQueryList(cfg config.Config) (scanner.Scanner, error) {
	return querylist.New(cfg.QueryLists.Files...), nil
}
```

**4. The scan step** in [`internal/cli/scan.go`](../internal/cli/scan.go). Add the builder to `sourceBuilders` and a step that says when the source is configured:

```go
var sourceBuilders = struct {
	// ...
	queryList func(config.Config) (scanner.Scanner, error)
}{
	// ...
	queryList: buildQueryList,
}

// In sources, one more step. A configured source whose builder is missing
// is an error, not an empty scan.
{"query list", len(cfg.QueryLists.Files) > 0, sourceBuilders.queryList},
```

Then add your section, with a short comment, to [`examples/telesift.yaml`](../examples/telesift.yaml):

```yaml
queryLists:
  files:
    - ./runbooks/queries.txt
```

Check it end to end:

```bash
go run ./cmd/telesift scan --query-list testdata/corpus/querylist/oncall.txt
```

The report should say `Consumers found: 3 queries`. Add a test in `internal/config` for the new field, its flag and an empty entry, and one in `internal/cli` that runs `scan` with your source in the config.

## Docs and the pull request

- Add your package to the package table in [`docs/architecture.md`](architecture.md), and a row to its golden rule table for each fail-closed case.
- Mention the new source in [`README.md`](../README.md) if users will look for it there.
- Run `make check`. It runs vet, lint, the tests with the race detector and the format check, the same as CI.
- Sign off every commit with `git commit -s`, and use a [Conventional Commits](https://www.conventionalcommits.org/) title such as `feat(scanner): read query lists`.

For a new format, open an issue with the [new scanner template](https://github.com/Coder-s-OG-s/telesift/issues/new?template=new_scanner.yml) before you start, so the consumer IDs and the fail-closed cases can be agreed first.
