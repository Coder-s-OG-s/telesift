# telesift demo

This demo runs a small monitoring stack on your machine and scans it with telesift. It shows the whole flow: what telesift reads, the report it prints, and the policy files it writes.

It creates:

- a [kind](https://kind.sigs.k8s.io/) cluster called `telesift-demo`;
- [kube-prometheus-stack](https://github.com/prometheus-community/helm-charts/tree/main/charts/kube-prometheus-stack): Prometheus with its query log turned on, Grafana with its built-in dashboards, the standard alerting and recording rules, node-exporter and kube-state-metrics;
- an example app whose metrics no dashboard, rule or query uses.

Your own kubeconfig is never changed. The cluster's credentials are written to `demo/out/kubeconfig`, and the scripts use only that file.

## What you need

- **Docker**, with at least **4 GB of memory** for its VM. On Docker Desktop: Settings → Resources. With 2 GB the cluster runs out of memory and components keep restarting.
- **kind**, **kubectl** and **helm** 3.8 or later (the chart is installed from an OCI registry).
- **Go** 1.25.8 or later to build telesift, or a release binary in `bin/`.
- About 2 GB of free disk for the images.

On Windows, run the scripts from Git Bash or WSL.

## Run it

From the repository root:

```bash
make demo        # create the cluster and install the stack (5–10 minutes the first time)
make demo-scan   # scan it and write demo/out/
make demo-down   # delete the cluster and demo/out/
```

Or run `demo/up.sh`, `demo/scan.sh` and `demo/down.sh` directly.

## What scan does

1. Forwards Prometheus to `localhost:9090` and Grafana to `localhost:3000`.
2. Waits until the example app has been scraped.
3. Copies the Prometheus query log out of the Prometheus pod into `demo/out/query.log`.
4. Runs `telesift scan` with [telesift.yaml](telesift.yaml), which reads:
   - what exists, and the alerting and recording rules, from Prometheus;
   - every dashboard from the Grafana API (the demo allows read-only anonymous access, so no token is needed);
   - ad-hoc queries from the query log.
5. Runs `telesift recommend --format promrelabel` on the saved graph.

## What you should see

The report lists, among the unused metrics, the example app's own:

- `version`
- `http_requests_total`
- `http_request_duration_seconds_bucket`, `_sum` and `_count`

Nothing in the stack reads them, so telesift recommends dropping them. You'll also see many of the stack's own metrics that no built-in dashboard or rule uses; a real cluster usually has plenty of those too.

The files in `demo/out/`:

| File | What it is |
| --- | --- |
| `report.txt` | The scan report |
| `graph.json` | The usage graph, for `recommend` and `explain` |
| `metric_relabel_configs.yaml` | Drop rules to paste into a scrape config, after review |
| `query.log` | The query log copied from Prometheus |

Ask telesift why it would keep or drop a metric:

```bash
bin/telesift explain version --from demo/out/graph.json
bin/telesift explain node_cpu_seconds_total --from demo/out/graph.json
```

The first has no consumers. The second is used by dashboards and rules, so telesift keeps it.

## Troubleshooting

| Problem | Fix |
| --- | --- |
| `helm` times out, or pods restart with failed probes | Give Docker more memory (4 GB or more), run `make demo-down`, then `make demo` again. |
| `ImagePullBackOff` | A registry pull timed out. Delete the pod (`kubectl --kubeconfig demo/out/kubeconfig -n monitoring delete pod <name>`) to retry. |
| `Prometheus did not answer` | Another process is using port 9090 or 3000. Stop it and run `make demo-scan` again. |
| `No demo/out/kubeconfig` | Run `make demo` first. |
