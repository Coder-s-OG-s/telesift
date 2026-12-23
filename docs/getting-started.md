# Getting started

This guide takes you from download to a first report. It takes about ten minutes if you already run Prometheus.

telesift only reads. It never changes your Prometheus, Grafana or collectors. It writes files for you to review.

## 1. Install

**From a release.** Download the archive for your platform from the [Releases page](https://github.com/Coder-s-OG-s/telesift/releases), check it against `checksums.txt`, and put `telesift` on your `PATH`:

```bash
tar -xzf telesift_0.0.1_linux_amd64.tar.gz
sudo mv telesift /usr/local/bin/
telesift version
```

On Windows, unzip `telesift_<version>_windows_amd64.zip` and run `telesift.exe version`.

**From source.** With Go 1.25.8 or later:

```bash
git clone https://github.com/Coder-s-OG-s/telesift.git
cd telesift
make build
./bin/telesift version
```

## 2. Write a config

telesift needs two things: where your metrics live, and where they are used. Save this as `telesift.yaml` and change the paths:

```yaml
prometheus:
  url: http://prometheus:9090          # what exists, and the rules it runs

grafana:
  dashboards:
    - ./dashboards/*.json              # exported dashboard JSON

rules:
  files:
    - ./rules/**/*.yaml                # rule files, if they aren't only on the server
```

Every other source is optional: the Grafana API, Sloth and OpenSLO specs, and the Prometheus query log. [examples/telesift.yaml](../examples/telesift.yaml) lists all of them.

A few rules:

- **Secrets never go in the file.** Use `bearerTokenFile` or `bearerTokenEnv` for Prometheus, and `tokenFile` or `tokenEnv` for Grafana. telesift rejects unknown fields, so a pasted token is an error rather than silently ignored.
- **Flags override the file.** For example `--prometheus-url`, `--rules`, `--dashboard`. Run `telesift scan --help` for the full list.
- **Paths can use globs**, including `**` to cross directories.

## 3. Scan

```bash
telesift scan --config telesift.yaml --graph-out graph.json
```

telesift reads every source, links each metric to the dashboards, alerts, recording rules, SLOs and queries that use it, and prints a report:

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

(Output from a small sample setup. Yours will list many more metrics.)

- **Unused metrics** have no consumer at all.
- **Unused labels** belong to metrics that are used, but no consumer reads that label.
- `up`, `ALERTS`, `ALERTS_FOR_STATE` and `scrape_.*` are never listed. Set `recommend.protect` (or `--protect`) to choose your own list; it replaces the defaults.

If any source fails, the scan stops and writes nothing. A missing dashboard looks exactly like an unused metric, so telesift never reports from a partial scan.

Use `--format json` for scripts.

## 4. Check a metric before you cut it

```bash
telesift explain http_requests_total --from graph.json
```

This lists every consumer of the metric and which labels each one reads, and says what telesift would do with it.

## 5. Generate policies

```bash
telesift recommend --from graph.json --format otelpolicy --output ./policies
```

- `--format otelpolicy` writes one [OpenTelemetry Telemetry Policy](https://github.com/open-telemetry/opentelemetry-specification/pull/4738) per unused metric.
- `--format promrelabel` writes Prometheus `metric_relabel_configs` to paste into a scrape config.
- `--output -` (the default) prints to stdout.

Label drops are counted as skipped in both formats for now: removing a label at scrape time makes series collide.

Commit the files to a branch and open a pull request, so your team reviews every cut before your GitOps tool applies it. To undo a cut, revert the commit.

## 6. Try it without your own cluster

The [demo](../demo/README.md) creates a local kind cluster with kube-prometheus-stack and an app whose metrics nothing uses, then scans it:

```bash
make demo        # create the cluster
make demo-scan   # scan it
make demo-down   # delete it
```

## Troubleshooting

| Message | What to do |
| --- | --- |
| `no inventory or consumer source is configured` | Point `--config` at your file, or add at least one source. |
| `no files matched` | Check the path or glob. Relative paths start from the directory you run telesift in. |
| `environment variable X is empty or not set` | Export the token, or use a token file. |
| `HTTP 401` or `HTTP 403` | The token can't read the API. Grafana needs a service account with Viewer access. |

## Next steps

- [Architecture](architecture.md): how the pieces fit together.
- [CONTRIBUTING.md](../CONTRIBUTING.md): add a scanner for a tool telesift doesn't read yet.
