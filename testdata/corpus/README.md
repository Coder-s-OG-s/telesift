# Test corpus

Shared inputs for conformance tests: dashboards, alert and recording rules, SLO specs and query logs, grouped by source.

```text
testdata/corpus/
  grafana/        Grafana dashboard JSON
  perses/         Perses dashboards
  promrules/      Prometheus rule files
  promquerylog/   Prometheus query log samples
  openslo/        OpenSLO specs
  sloth/          Sloth specs
```

Every scanner must find every metric and label used in its part of the corpus. A missed use is a bug, because it could lead to a recommendation that silences an alert.

**Good additions** are real-world files with tricky cases: regex matchers, template variables, `label_replace`, `without (...)` aggregations, recording rules that feed alerts.

Remove anything sensitive, such as hostnames, tokens or customer names, before adding a file.
