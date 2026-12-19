#!/usr/bin/env bash
# Creates the telesift demo: a kind cluster with kube-prometheus-stack and an
# example app whose metrics nothing uses. See demo/README.md.
#
# The cluster's credentials go to demo/out/kubeconfig, and every kind,
# kubectl and helm call uses that file, so your own kubeconfig and current
# context are never changed.
set -euo pipefail
cd "$(dirname "$0")"

CLUSTER=telesift-demo
CHART=oci://ghcr.io/prometheus-community/charts/kube-prometheus-stack
CHART_VERSION=96.2.1
mkdir -p out
# pwd -W gives a Windows path under Git Bash; elsewhere plain pwd.
KCFG="$(pwd -W 2>/dev/null || pwd)/out/kubeconfig"

for tool in docker kind helm kubectl; do
  command -v "$tool" >/dev/null || { echo "Missing $tool. See demo/README.md for what to install."; exit 1; }
done
docker info >/dev/null 2>&1 || { echo "Docker is not running. Start it and try again."; exit 1; }

if kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
  echo "Cluster $CLUSTER already exists, reusing it."
  kind export kubeconfig --name "$CLUSTER" --kubeconfig "$KCFG" >/dev/null
else
  kind create cluster --name "$CLUSTER" --kubeconfig "$KCFG" --wait 120s
fi

echo "Installing kube-prometheus-stack $CHART_VERSION (takes a few minutes the first time)..."
helm upgrade --install kps "$CHART" --version "$CHART_VERSION" \
  --kubeconfig "$KCFG" --namespace monitoring --create-namespace \
  --values values.yaml --wait --timeout 15m

echo "Deploying the example app..."
kubectl --kubeconfig "$KCFG" apply -f example-app.yaml
kubectl --kubeconfig "$KCFG" -n demo rollout status deploy/example-app --timeout=180s

echo
echo "Demo is up. Run ./scan.sh (or make demo-scan) to scan it."
