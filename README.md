# telesift

> **Find the telemetry nobody uses. Generate the policies that stop collecting it. Break nothing.**

`telesift` is an open-source, vendor-neutral tool that works out which metrics, logs and traces in your cluster are never used by any dashboard, alert, SLO or query, and then generates [OpenTelemetry Telemetry Policies](https://github.com/open-telemetry/opentelemetry-specification/pull/4738) to drop, aggregate or sample them.

> **Status: pre-alpha.** The v0.0.1 pieces are in: `scan`, `recommend` and `explain` work against Prometheus, rule files, Grafana, Sloth, OpenSLO and the Prometheus query log. A Perses scanner exists as a library but isn't in the config file yet. Flags and file formats may still change. **New here? Start with [Getting started](docs/getting-started.md).** `telesift` is a working name. See the [Roadmap](#roadmap) for what gets built first, and [Contributing](#contributing) if you want to help build it.

---

## Table of contents

- [The problem](#the-problem)
- [What telesift does](#what-telesift-does)
- [Why this doesn't exist yet](#why-this-doesnt-exist-yet)
- [How it works](#how-it-works)
- [Example](#example)
- [Key concepts](#key-concepts)
- [Where it fits in the CNCF ecosystem](#where-it-fits-in-the-cncf-ecosystem)
- [Goals and non-goals](#goals-and-non-goals)
- [Roadmap](#roadmap)
- [Planned repository layout](#planned-repository-layout)
- [Building from source](#building-from-source)
- [Contributing](#contributing)
- [FAQ](#faq)
- [Open questions](#open-questions)
- [References](#references)
- [Maintainers](#maintainers)
- [License](#license)

---

## The problem

Every cloud native stack produces a flood of telemetry. Most of it is never looked at, but teams still pay to collect, ship and store all of it.

Cleaning it up by hand is risky:

- You can't easily tell whether a metric or label feeds an alert, a recording rule, an SLO or a dashboard somewhere.
- If you delete the wrong one, an alert goes silent and nobody notices until an incident.
- So nobody deletes anything, and the waste keeps growing.

Even when you know what to cut, each tool needs its own rules: OTTL for the OpenTelemetry Collector, relabel configs for Prometheus, filters for Fluent Bit, sampler settings in each SDK.

CNCF's own [2024 Ecosystem Gaps report](https://cncf.io/wp-content/uploads/2024/11/CNCF_2024_Ecosystem-Gaps-Survey-Report_v2.pdf) lists **cost management** and **observability** among its six gap themes.

## What telesift does

1. **Looks at what you produce.** How many series each metric has, how many values each label has, how much each log stream weighs.
2. **Looks at what you use.** It reads your dashboards, alert rules, recording rules, SLO definitions and query logs.
3. **Connects the two.** It builds a *usage graph* that links every piece of telemetry to the things that depend on it.
4. **Recommends safe cuts.** For each suggestion it shows what depends on it (ideally nothing) and how much you would save.
5. **Writes the policies for you.** The output is standard policy files that you review in a pull request.
6. **Lets you verify before enforcing.** Policies run in shadow mode first, so you see what *would* be dropped before anything is.

`telesift` never drops data itself. It only decides and recommends. The OpenTelemetry Collector, SDKs and Prometheus do the enforcing.

## Why this doesn't exist yet

Usage-aware telemetry reduction exists today, but only in closed products or as single-backend building blocks.

| Tool | What it does | Open source | What's missing |
| --- | --- | --- | --- |
| [Grafana Adaptive Metrics](https://grafana.com/blog/managing-prometheus-cardinality-in-grafana-cloud-adaptive-metrics-faq/) | Finds unused series and aggregates them | No, Grafana Cloud only | Tied to one vendor's backend |
| [Tero](https://github.com/usetero/policy) | Finds telemetry waste and turns fixes into policies | Policy spec and libraries only | The analysis product is commercial |
| Chronosphere, Coralogix, Datadog | Usage analyzers inside each platform | No | One vendor each |
| VictoriaMetrics metric name stats | Counts how often each metric name is queried | Yes | One backend, names only, reports but doesn't act |
| Mimirtool `analyze` | Lists metrics used by Grafana dashboards and rules | Yes | Manual, Grafana and Mimir only, metrics only |
| OpenTelemetry Collector processors | Drop, transform or sample what you name | Yes | A human still has to decide what to drop |

**Why now:** OpenTelemetry merged the Telemetry Policy proposal ([OTEP 4738](https://github.com/open-telemetry/opentelemetry-specification/pull/4738)) in September 2026 and started a [Policies project](https://github.com/open-telemetry/community/pull/3569) to build the format and the enforcement side. That work defines *how* a policy is written and enforced. It deliberately leaves *which* policies to write to "policy providers". `telesift` is an open policy provider.

## How it works

```mermaid
flowchart LR
    subgraph telesift
        C["Consumer scanners<br/>dashboards, rules, SLOs, query logs"]
        P["Producer inventory<br/>TSDB status, Collector self-metrics"]
        G["Usage graph"]
        R["Recommender<br/>blast radius + savings"]
        E["Policy emitters<br/>OTEP 4738 YAML, Prometheus relabel rules"]
    end
    PR["GitOps pull request<br/>Argo CD / Flux"]
    ENF["Enforcement<br/>OpenTelemetry Collector and SDKs"]

    C --> G
    P --> G
    G --> R
    R --> E
    E --> PR
    PR --> ENF
    ENF -. "policy hit counts" .-> R
```

| Component | Job |
| --- | --- |
| **Consumer scanners** | Read everything that *uses* telemetry. One plug-in per source (Grafana, Perses, Prometheus rules, OpenSLO, query logs…). |
| **Producer inventory** | Measure what *exists*: series per metric, values per label, bytes per log stream. |
| **Usage graph** | Store the links between producers and consumers, down to individual labels. |
| **Recommender** | Propose cuts. Each one lists the consumers affected and the estimated saving. |
| **Policy emitters** | Write the cuts in a format an enforcer understands. One plug-in per output format. |
| **Feedback loop** | Read policy hit counts back from the enforcer to confirm the real effect. |

## Example

> Real output from a small sample graph. Your numbers will differ. [Getting started](docs/getting-started.md) walks through it step by step, and the [demo](demo/README.md) runs it on a local cluster.

Point telesift at what exists and what uses it in `telesift.yaml`:

```yaml
prometheus:
  url: http://prometheus:9090        # metrics, series counts, and the rules it runs
grafana:
  dashboards: ["./dashboards/*.json"]
slos:
  sloth: ["./slos/*.yaml"]
```

Scan, and save the usage graph:

```bash
telesift scan --config telesift.yaml --graph-out graph.json
```

```text
Scanned 4 metrics (121,440 active series)
Consumers found: 2 dashboards, 1 alert rule, 1 SLO

UNUSED METRICS (no consumer found)
  METRIC                                 SERIES
  http_client_request_size_bytes_bucket  61,200
  go_gc_pauses_seconds_bucket            18,400

UNUSED LABELS (metric is used, label is not)
  METRIC               LABEL  CONSUMERS  SERIES SAVED
  http_requests_total  pod    3          not estimated
```

Check who uses a metric before cutting anything:

```bash
telesift explain http_requests_total --from graph.json
```

```text
Metric:    http_requests_total
Series:    41200
Consumers: 3

  CONSUMER                                  KIND        SOURCE     LABELS READ
  grafana:http/panel/1                      dashboard   grafana    method
  promrules:alerts.yaml/http/HighErrorRate  alert_rule  promrules  code
  sloth:checkout/availability               slo         sloth      code

This metric is used, so telesift will keep it. Labels no consumer reads could be dropped: drop-label-http-requests-total-pod (label "pod").
```

Write the safe cuts as policies. OpenTelemetry Telemetry Policies (OTEP 4738) are the default; the spec is alpha, so field names may change:

```bash
telesift recommend --from graph.json --output ./policies
```

```json
{
  "id": "drop-metric-go-gc-pauses-seconds-bucket",
  "name": "Drop go_gc_pauses_seconds_bucket",
  "description": "Generated by telesift: no dashboard, rule, SLO or query references this metric",
  "metric": {
    "match": [{ "metric_field": "name", "exact": "go_gc_pauses_seconds_bucket" }],
    "keep": false
  }
}
```

Or Prometheus relabel rules, for setups without a Collector:

```bash
telesift recommend --from graph.json --format promrelabel
```

```yaml
metric_relabel_configs:
  # drop-metric-go-gc-pauses-seconds-bucket
  - source_labels: ["__name__"]
    regex: "go_gc_pauses_seconds_bucket"
    action: drop
```

You review the files in a pull request, merge, and your GitOps tool applies them. To undo a change, revert the commit.

## Key concepts

| Term | Meaning |
| --- | --- |
| **Producer** | Anything that emits telemetry: an app, an exporter, a Collector. |
| **Consumer** | Anything that reads telemetry: a dashboard panel, alert rule, recording rule, SLO, or a person's query. |
| **Usage graph** | The map from each metric, label, log stream or span type to its consumers. |
| **Blast radius** | The list of consumers that would be affected if a piece of telemetry went away. A safe cut has an empty blast radius. |
| **Telemetry Policy** | A small, self-contained rule from OTEP 4738: "match this telemetry, apply this action". It runs the same way in an SDK or a Collector. |
| **Policy provider** | The thing that supplies policies to an enforcer. `telesift` is one. |
| **Shadow mode** | Running a policy so it counts matches without dropping anything, to check its effect first. |
| **Cardinality** | The number of unique time series a metric has. High cardinality is the main driver of metrics cost. |

## Where it fits in the CNCF ecosystem

`telesift` reads from and writes to existing projects. It replaces none of them.

| Project | How telesift relates |
| --- | --- |
| **OpenTelemetry** (Collector, SDKs, OpAMP) | Emits OTEP 4738 policies for them to enforce. Reads policy hit counts back. |
| **Prometheus, Thanos, Cortex** | Reads TSDB stats, rule files and query logs. Emits relabel rules for setups without a Collector. |
| **Perses**, Grafana | Reads dashboard definitions as consumers. |
| **Jaeger, Fluent Bit, Fluentd** | Reads queries and pipeline config (later phases). |
| **OpenCost** | Same idea of per-team cost attribution, applied to telemetry (later phase). |
| **Argo CD, Flux** | Apply the generated policy pull requests. Git history gives rollback. |

## Goals and non-goals

**Goals**

- Never mark something as unused when an alert, recording rule or SLO depends on it.
- Show evidence for every recommendation.
- Output portable, reviewable policy files.
- Work with any backend through plug-in scanners. No vendor gets special treatment in the core.
- Be useful read-only, with no write access to the cluster.

**Non-goals**

- Enforcing policies at runtime. The Collector and SDKs do that.
- Defining a new policy format. OTEP 4738 is the format.
- Storing telemetry or acting as a query backend.
- Running as a hosted service.
- Anomaly detection or incident response.

## Roadmap

| Phase | What ships | Done when |
| --- | --- | --- |
| **0. Validate** | Share the proposal with the OpenTelemetry Policies SIG and CNCF TAG Observability | We have written feedback on scope and three teams willing to try the MVP |
| **1. MVP: read-only CLI** | Scanners for Prometheus TSDB status and query log, Prometheus rule files, Grafana dashboard JSON, Perses dashboards, OpenSLO and Sloth specs. Usage graph with JSON export. Report of unused metrics and labels. OTEP 4738 policy YAML and Prometheus `metric_relabel_configs` output. Demo cluster. | It runs on three real clusters with no false "unused" on anything an alert or SLO uses |
| **2. Operator and safety loop** | Kubernetes operator that keeps the graph fresh, opens GitOps pull requests and reads hit counts in shadow mode | One policy goes from shadow to enforced to rolled back, end to end |
| **3. Logs and traces** | Scanners for Loki, Jaeger and Tempo queries and Fluent Bit config. Sampling and log-level recommendations | One adopter cuts log or trace volume with a generated policy |
| **4. Breadth and cost** | VictoriaMetrics, Thanos, Cortex and Mimir scanners. Per-team cost attribution. OpAMP delivery | CNCF Sandbox application, or acceptance as an OpenTelemetry contrib component |

**The MVP starts with metrics** because unused series are the easiest waste to prove and measure.

## Planned repository layout

The proposed language is Go, to match the OpenTelemetry Collector and Prometheus. This is still an [open question](#open-questions).

```text
cmd/telesift/           CLI entry point
pkg/
  graph/                Usage graph: data model, build, export
  inventory/            Producer inventory (what exists)
    prometheus/
  scanner/              Consumer scanners (what is used), one package each
    promrules/
    promquerylog/
    grafana/
    perses/
    openslo/
    sloth/
  promql/               Extract metric and label references from PromQL
  recommend/            Turn the graph into recommendations
  emit/                 Policy emitters, one package each
    otelpolicy/
    promrelabel/
testdata/corpus/        Shared dashboards, rules and query logs for conformance tests
demo/                   kind cluster + kube-prometheus-stack + OpenTelemetry demo app
docs/
```

Two small interfaces carry most of the project. In outline:

```go
// A Scanner finds consumers and reports what telemetry each one references.
type Scanner interface {
    Name() string
    Scan(ctx context.Context) ([]Consumer, error)
}

// An Emitter writes recommendations in a format an enforcer understands.
type Emitter interface {
    Name() string
    Emit(ctx context.Context, recs []Recommendation, w io.Writer) (skipped int, err error)
}
```

The interfaces, the usage graph, a first recommender and the OTEP 4738 emitter are already in `pkg/`. The scanners and inventories in the tree above are not written yet.

## Building from source

You need [Go](https://go.dev/dl/) 1.25 or later.

```bash
git clone https://github.com/Coder-s-OG-s/telesift.git
cd telesift
make build              # or: go build -o bin/telesift ./cmd/telesift
./bin/telesift version
make check              # vet, lint, tests and format check, the same as CI
```

`telesift scan` reads the sources in `telesift.yaml` (see [examples/telesift.yaml](examples/telesift.yaml)) and prints the report; `--graph-out graph.json` saves the usage graph. `telesift recommend --from graph.json` writes OpenTelemetry policies or Prometheus relabel rules from that graph, and `telesift explain <metric> --from graph.json` shows who uses a metric.

## Contributing

The project is brand new, so this is the best time to shape it. All help is welcome, including from people new to open source.

**Good places to start**

- **Write a scanner.** Every dashboard tool, backend and SLO format we don't support yet is a self-contained task.
- **Add to the test corpus.** Real-world dashboards and rules with tricky PromQL (regex matchers, `label_replace`, templated variables) make the tool safer.
- **Write an emitter.** For example Fluent Bit filters or VictoriaMetrics relabel configs.
- **Try to break it.** Find a case where the tool would call something unused when it isn't. These are the most valuable bug reports.
- **Improve the docs.** If something in this README was unclear to you, that is worth fixing.

**Ground rules**

- The golden rule for every scanner: **when in doubt, count it as used.** A missed saving is fine. A silenced alert is not.
- Every scanner must pass the shared conformance corpus.
- Discuss larger changes in an issue before opening a pull request.
- Be kind. The project follows the [CNCF Code of Conduct](https://github.com/cncf/foundation/blob/main/code-of-conduct.md).

Read [CONTRIBUTING.md](CONTRIBUTING.md) before your first pull request. Every commit must be signed off (`git commit -s`) under the [Developer Certificate of Origin](https://developercertificate.org/), and a CI check enforces it. See also [GOVERNANCE.md](GOVERNANCE.md), [MAINTAINERS.md](MAINTAINERS.md) and [SECURITY.md](SECURITY.md).

## FAQ

**Will this delete my data?**
No. `telesift` only reads and recommends. Changes happen when you merge a policy and your own Collector or Prometheus enforces it.

**What if someone needs a dropped metric during an incident?**
Revert the policy commit and collection resumes. Data that was not collected in the meantime is gone, which is why shadow mode and review come first.

**How does it know a metric is unused?**
It combines static scanning (dashboards, rules, SLO specs) with query logs. A metric is only "unused" if no source references it over the observation window.

**What about metrics that only an alert uses, and nobody ever queries by hand?**
Rules and SLOs always count as consumers, whether or not anyone has queried them.

**Do I need an OpenTelemetry Collector?**
No. For Prometheus-only setups, `telesift` will emit relabel rules instead.

**Isn't this the same as Grafana Adaptive Metrics?**
The idea is similar. The difference is that this is open source, works across backends, and outputs an open policy format you own.

**Is this a CNCF project?**
Not yet. The aim is to apply to the CNCF Sandbox or to contribute it to OpenTelemetry, depending on feedback from those communities.

## Open questions

- Standalone CNCF Sandbox project, or an OpenTelemetry contrib component under the Policies SIG?
- Final project name. `telesift` needs a trademark and name-clash check.
- Go or Rust?
- How long must a series go unqueried before it counts as unused?
- How much weight do ad-hoc human queries get compared with dashboards and alerts?
- The initial OTEP 4738 metric policies only keep or drop whole metrics. How should label-level aggregation be expressed until the spec covers it? (Prometheus relabel and recording rules are the fallback.)

## References

- [OTEP 4738: Telemetry Policy](https://github.com/open-telemetry/opentelemetry-specification/pull/4738)
- [OpenTelemetry Policies project proposal](https://github.com/open-telemetry/community/pull/3569)
- [CNCF 2024 Ecosystem Gaps survey report](https://cncf.io/wp-content/uploads/2024/11/CNCF_2024_Ecosystem-Gaps-Survey-Report_v2.pdf)
- [CNCF Sandbox applications](https://github.com/cncf/sandbox)
- [Grafana Adaptive Metrics FAQ](https://grafana.com/blog/managing-prometheus-cardinality-in-grafana-cloud-adaptive-metrics-faq/)
- [Tero policy specification](https://github.com/usetero/policy)

## Maintainers

telesift is owned and maintained by:

- **Ayush Patel** ([@Ayush-Patel-56](https://github.com/Ayush-Patel-56))
- **Siddhartha Singh** ([@Siddhartha-singh01](https://github.com/Siddhartha-singh01))
- **Monika Jakhar** ([@jakharmonika364](https://github.com/jakharmonika364))

See [MAINTAINERS.md](MAINTAINERS.md) and [GOVERNANCE.md](GOVERNANCE.md).

## License

Apache License 2.0. See [LICENSE](LICENSE).
