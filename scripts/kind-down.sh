#!/usr/bin/env bash
# Remove the Courier release (and the cluster, if it is the dedicated one).
set -euo pipefail
CLUSTER=${CLUSTER:-courier}
if [[ "$CLUSTER" == courier ]]; then
  kind delete cluster --name courier
else
  helm uninstall courier --kube-context "kind-$CLUSTER"
fi
