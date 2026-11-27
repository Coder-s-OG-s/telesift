# Corpus sources

These files are short excerpts. Hostnames, tokens and anything that looked like a customer environment were not copied.

## promrules/kube_version.yaml

Rendered from [kubernetes-mixin `alerts/system_alerts.libsonnet`](https://github.com/kubernetes-monitoring/kubernetes-mixin/blob/master/alerts/system_alerts.libsonnet), alert `KubeVersionMismatch`.

Copyright kubernetes-mixin Authors. SPDX-License-Identifier: Apache-2.0.

The source is jsonnet. This file is the same alert as a Prometheus rule, with the mixin defaults filled in: `clusterLabel` is `cluster`, and the selector is `job!~"kube-dns|coredns"`. The expression uses `label_replace` and a regex matcher.

## promrules/node_exporter.yaml

Rendered from [node_exporter `docs/node-mixin/rules/rules.libsonnet`](https://github.com/prometheus/node_exporter/blob/master/docs/node-mixin/rules/rules.libsonnet), group `node-exporter.rules`.

Copyright 2013-2015 The Prometheus Authors. SPDX-License-Identifier: Apache-2.0. See the NOTICE file in that repository.

The defaults filled in are `job="node"`, a rate of `5m`, and `device!~"lo|veth.+"`. One rule uses `without (...)`. The other uses a regex matcher and `without (...)`.

## grafana/node_network.json

Not a generated mixin dashboard. It is a one-panel Grafana dashboard whose query is the node-exporter network rule above, so the regex matcher and `without (device)` are in a dashboard as well as in a rule file. The license for that query is the node_exporter license above.

## Expected files

`<name>.expected.json` next to an input lists metric names and labels a scanner has to report for that file. `allLabels: true` means every label of that metric is used. A scanner may report extra metrics or extra labels. A missing name, a missing label, or a missing `allLabels` is a failure.
