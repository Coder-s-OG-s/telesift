#!/usr/bin/env bash
# Deletes the telesift demo cluster and the scan output.
set -euo pipefail
cd "$(dirname "$0")"

KCFG="$(pwd -W 2>/dev/null || pwd)/out/kubeconfig"
kind delete cluster --name telesift-demo --kubeconfig "$KCFG"
rm -rf out
echo "Demo removed."
