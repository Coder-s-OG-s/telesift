#!/usr/bin/env bash
# Scans the demo cluster with telesift and writes the results to demo/out/.
# Run ./up.sh first.
set -euo pipefail
cd "$(dirname "$0")"

OUT=out
# pwd -W gives a Windows path under Git Bash; elsewhere plain pwd.
KCFG="$(pwd -W 2>/dev/null || pwd)/$OUT/kubeconfig"
[ -f "$KCFG" ] || { echo "No $KCFG. Run ./up.sh first."; exit 1; }

# Build telesift if needed. On Windows (Git Bash) the binary ends in .exe.
EXT=""
case "$(uname -s)" in MINGW*|MSYS*|CYGWIN*) EXT=".exe" ;; esac
TELESIFT="${TELESIFT:-../bin/telesift$EXT}"
if [ ! -x "$TELESIFT" ]; then
  echo "Building telesift..."
  (cd .. && go build -o "bin/telesift$EXT" ./cmd/telesift)
fi

echo "Forwarding Prometheus to localhost:9090 and Grafana to localhost:3000..."
kubectl --kubeconfig "$KCFG" -n monitoring port-forward svc/kps-prometheus 9090:9090 >"$OUT/port-forward.log" 2>&1 &
PF_PROM=$!
kubectl --kubeconfig "$KCFG" -n monitoring port-forward svc/kps-grafana 3000:80 >>"$OUT/port-forward.log" 2>&1 &
PF_GRAFANA=$!
trap 'kill $PF_PROM $PF_GRAFANA 2>/dev/null || true' EXIT

wait_for() {
  local what=$1 url=$2
  for _ in $(seq 1 60); do
    curl -fsS "$url" >/dev/null 2>&1 && return 0
    sleep 2
  done
  echo "$what did not answer at $url. See $OUT/port-forward.log."
  exit 1
}
wait_for Prometheus "http://localhost:9090/-/ready"
wait_for Grafana "http://localhost:3000/api/health"

# The example app needs a couple of scrapes before its metrics show up.
echo "Waiting for the example app's metrics..."
for _ in $(seq 1 60); do
  curl -fsS 'http://localhost:9090/api/v1/query' --data-urlencode 'query=version{namespace="demo"}' 2>/dev/null \
    | grep -q '"__name__":"version"' && break
  sleep 5
done

echo "Copying the Prometheus query log..."
# MSYS_NO_PATHCONV stops Git Bash rewriting the in-container path.
MSYS_NO_PATHCONV=1 kubectl --kubeconfig "$KCFG" -n monitoring exec prometheus-kps-prometheus-0 -c prometheus -- \
  cat /var/log/prometheus/query.log >"$OUT/query.log"

echo
"$TELESIFT" scan --config telesift.yaml --graph-out "$OUT/graph.json" | tee "$OUT/report.txt"

echo
"$TELESIFT" recommend --from "$OUT/graph.json" --format promrelabel --output "$OUT"
echo
echo "Saved: $OUT/report.txt, $OUT/graph.json, $OUT/metric_relabel_configs.yaml"
echo "Try: $TELESIFT explain version --from $OUT/graph.json"
