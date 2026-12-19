# Architecture

This page is a map of the telesift code: what each package does, how a scan flows through them, and where the code keeps telesift from recommending a cut that would break something.

If you want to add a scanner, inventory or emitter, read [How a scan flows](#how-a-scan-flows) and [Where to add things](#where-to-add-things), then the [scanner guide in CONTRIBUTING.md](../CONTRIBUTING.md#writing-a-scanner).

## The idea in one paragraph

telesift compares two lists. **Producers** are the telemetry that exists: metrics, their series and labels. **Consumers** are everything that reads telemetry: dashboard panels, alert and recording rules, SLOs and logged queries. The **usage graph** links each consumer to the telemetry it references. Anything with no links is a candidate to cut, and telesift writes those cuts as policy files for a human to review. telesift never drops data itself.

## How a scan flows

```mermaid
flowchart LR
    subgraph sources [Sources]
        PROM[(Prometheus)]
        FILES["Rule files, dashboards,<br/>SLO specs, query logs"]
    end

    INV["pkg/inventory<br/>what exists"]
    SCAN["pkg/scanner<br/>what is used"]
    PROMQL["pkg/promql<br/>PromQL to refs"]
    GRAPH["pkg/graph<br/>usage graph"]
    REC["pkg/recommend<br/>safe cuts"]
    REPORT["internal/report<br/>text or JSON report"]
    EMIT["pkg/emit<br/>policy files"]

    PROM --> INV
    FILES --> SCAN
    SCAN --> PROMQL
    PROMQL --> SCAN
    INV -- Metric --> GRAPH
    SCAN -- Consumer --> GRAPH
    GRAPH --> REC
    REC -- Recommendation --> REPORT
    REC -- Recommendation --> EMIT
```

1. **Inventories** (`pkg/inventory`) ask a backend what exists and return `graph.Metric` values: name, series count, and distinct values per label.
2. **Scanners** (`pkg/scanner`) read sources that use telemetry and return `graph.Consumer` values. Each consumer holds `graph.Ref`s: which metric it references and which labels it reads. Sources that hold PromQL use `pkg/promql` to turn expressions into refs. `pkg/scanner/promrules` reads Prometheus alerting and recording rules.
3. **The graph** (`pkg/graph`) stores both and answers questions such as "who references this metric?" (`ConsumersOf`) and "which of its labels are read?" (`LabelsUsed`). It can be saved to and loaded from JSON.
4. **The recommender** (`pkg/recommend`) walks the graph and proposes cuts: `drop_metric` for metrics nothing references, and `drop_label` for labels no consumer of a used metric reads.
5. **Output:** `internal/report` prints the scan report; emitters in `pkg/emit` write the recommendations as files an enforcer understands, such as OpenTelemetry Telemetry Policies.

The commands in `internal/cli` wire these steps together. `telesift recommend --from graph.json` writes policies from a saved graph. `telesift scan` is still being built; see the [v0.0.1 roadmap](https://github.com/Coder-s-OG-s/telesift/issues/33).
The commands in `internal/cli` wire these steps together. `telesift scan` loads the config and runs the inventory and scanners that are linked in. A configured source with no implementation is an error, and a failed source does not produce recommendations. `telesift recommend` is still being built; see the [v0.0.1 roadmap](https://github.com/Coder-s-OG-s/telesift/issues/33).

## Packages

| Package | Responsibility | Key types and functions |
| --- | --- | --- |
| `cmd/telesift` | Program entry point; only calls `internal/cli` | `main` |
| `internal/cli` | Command-line commands (cobra) | `NewRootCommand` |
| `internal/config` | Loads telesift.yaml and merges flags | `Load`, `Config` |
| `internal/scan` | Runs one inventory and the scanners, then writes the report | `Run`, `Input` |
| `internal/report` | Builds and renders the scan report | `Build`, `Write`, `Report` |
| `internal/version` | Build information set with `-ldflags` | `Version`, `String` |
| `pkg/graph` | The usage graph and its JSON form | `Graph`, `Metric`, `Consumer`, `Ref`, `ReadJSON` |
| `pkg/inventory` | Interface for producer inventories | `Inventory` |
| `pkg/inventory/prometheus` | Reads metrics, series and label counts from the Prometheus HTTP API; marks its own queries with `# telesift:inventory` | `New`, `Inventory` |
| `pkg/scanner` | Interface for consumer scanners | `Scanner` |
| `pkg/scanner/files` | Expands the files, directories and globs that file-based scanners read | `Expand`, `Kind`, `Match` |
| `pkg/promql` | Turns a PromQL expression into the metrics and labels it reads | `Refs` |
| `pkg/recommend` | Turns a graph into safe cuts | `Recommend`, `WithOptions`, `Options`, `DefaultProtect`, `SeriesSaved` |
| `pkg/scanner/promrules` | Reads Prometheus rule files and GET /api/v1/rules | `Scanner`, `New`, `WithAPI` |
| `pkg/scanner/grafana` | Reads Grafana dashboard JSON and the HTTP API | `Scanner`, `New`, `WithAPI` |
| `pkg/scanner/promquerylog` | Reads Prometheus query logs | `Scanner`, `New` |
| `pkg/scanner/sloth` | Reads Sloth SLO specs | `Scanner`, `New` |
| `pkg/scanner/openslo` | Reads OpenSLO specs | `Scanner`, `New` |
| `pkg/scanner/perses` | Reads Perses dashboards | `Scanner`, `New` |
| `pkg/emit` | Interface for output formats | `Emitter` |
| `pkg/emit/otelpolicy` | Writes OTEP 4738 Telemetry Policies | `Emitter`, `Policies` |
| `pkg/emit/promrelabel` | Writes Prometheus `metric_relabel_configs` for whole-metric drops | `Emitter` |

Code under `pkg/` is meant to be reusable by other projects, so changes to its exported API need extra care (see [GOVERNANCE.md](../GOVERNANCE.md)). Code under `internal/` can change freely.

## The golden rule in code

> When in doubt, count it as used. A missed saving is fine; a silenced alert is not.

These are the places the code enforces it. A change that weakens any of them needs a strong reason and a test.

| Where | What it does |
| --- | --- |
| `graph.Ref.NamePattern` | A scanner that can't resolve a metric name exactly records a pattern instead of guessing. |
| `scanner/grafana` variables | A variable in metric position becomes `NamePattern` `.+`. A variable inside a label matcher stays a matcher. |
| `scanner/promquerylog` time window | A log line with no usable timestamp is kept. Dropping it could hide a query that is still in the window. |
| `scanner/sloth` queries | An SLO query that cannot be parsed, and an SLO with no query, counts as every metric. The queries that did parse are kept. |
| `scanner/openslo` indicatorRef | A reference to an SLI that is not in the scan counts as every metric. A known non-Prometheus source is skipped. |
| `scanner/perses` query | A query that cannot be parsed, and a query plugin that is not Prometheus, counts as every metric. The queries that did parse are kept. |
| `scanner/grafana` API | A failed dashboard search or a failed dashboard fetch counts as every metric. The service account token is not written into the error. |
| `scanner/files` | A glob that matches nothing, a broken symlink and a symlink cycle are errors, so the scanner counts that input as every metric instead of skipping it. |
| `graph.Ref` matching | An invalid pattern matches **every** metric rather than none. |
| `Graph.LabelsUsed` | A pattern reference or `AllLabels` means every label of the metric counts as read. |
| `promql.Refs` | Only `sum` and `group` narrow the labels read to their `by (...)` list. Every other aggregation, including ones PromQL adds later, reads every label, because its result depends on how many series are in each group. A selector without an aggregation, a `without (...)`, a regex name and a join without `on (...)` read every label too. An expression that doesn't parse is an error, and the caller counts it as every metric. |
| `recommend.WithOptions` | Only metrics with zero consumers get `drop_metric`; `drop_label` is skipped if any consumer may read all labels. |
| `recommend.SeriesSaved` | The series saved by dropping a label is the metric's series count minus `count(count without (label) (metric))`. If that count is missing or cannot be subtracted, `SeriesSaved` stays 0 and the report says "not estimated". The number of distinct label values is not treated as a series count. |
| `recommend.DefaultProtect` | `up`, `ALERTS`, `ALERTS_FOR_STATE` and `scrape_.*` are never recommended, even when unused. |
| Protect list parsing | An invalid protect entry is an error, so telesift never runs without a protection the user asked for. |
| `internal/config` | An invalid config entry is an error, including a token pasted inline. The field path is part of the error. |
| `scan` | A failed inventory or consumer scanner stops the scan. No report and no graph file are written. A configured source that is not linked is an error, not an empty result. |
| `otelpolicy` emitter | Recommendations the format can't express safely are skipped and counted, not approximated. |
| `promrelabel` emitter | Only `drop_metric` is written. `drop_label` is skipped: a scrape-time label drop makes series collide, and a recording rule would need the metric type. |
| `promrules` scanner | A file or expression that cannot be parsed counts as every metric and every label. Template label names are added to every ref in the rule. PromQL in `query`, `graphLink`, and `tableLink` counts as used, and a non-literal call counts as every metric. A directory symlink that cannot be read fails the scan closed. A failed GET /api/v1/rules counts as every metric. The token is not written into the error. |
| Extra rulers (`rules.apis`) | Each ruler gets its own rules scanner, and its consumer IDs are prefixed with its name (default: its host), so the same rule file loaded by two rulers gives two consumers instead of a duplicate ID that would stop the scan. Names must be unique. A ruler that can't be read is an error, like the Prometheus rules API. |

## Where to add things

| You want to… | Add it here | Implement |
| --- | --- | --- |
| Read a new dashboard tool, rule format, SLO format or query log | `pkg/scanner/<name>/` | `scanner.Scanner` |
| Read what exists from a new backend | `pkg/inventory/<name>/` | `inventory.Inventory` |
| Write a new output format | `pkg/emit/<name>/` | `emit.Emitter` |
| Add test inputs | `testdata/corpus/<source>/` | an input file plus `<name>.expected.json` |
| Add a command | `internal/cli/` | a `new<Name>Command` added in `NewRootCommand` |

Consumer IDs are prefixed with the scanner name, for example `grafana:<dashboard uid>/panel/<panel id>`, so a reader can tell where a consumer came from.

## Testing

- Unit tests sit next to the code (`*_test.go`) and are table-driven where possible.
- Output that users read is checked with golden files in a `testdata/` directory next to the test. Regenerate them with `-update`, for example `go test ./internal/report -update`, and review the diff.
- The shared corpus in `testdata/corpus/` drives conformance tests. `pkg/scanner/conformance` checks that a scanner reports every expected metric and label. Extra references are fine.
- CI runs the same checks as `make check` on Linux, macOS and Windows, plus a DCO sign-off check.
