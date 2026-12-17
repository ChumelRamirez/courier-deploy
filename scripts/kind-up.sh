#!/usr/bin/env bash
# Deploy Courier to a local kind cluster.
#
#   scripts/kind-up.sh                 # pull published images from ghcr.io
#   SOURCE=local scripts/kind-up.sh    # build from ../courier-<service> checkouts
#   CLUSTER=dev scripts/kind-up.sh     # use an existing cluster instead of "courier"
set -euo pipefail
cd "$(dirname "$0")/.."

CLUSTER=${CLUSTER:-courier}
SOURCE=${SOURCE:-ghcr}
RELEASE=${RELEASE:-courier}
REGISTRY=ghcr.io/chumelramirez
SERVICES=(user chat notifications gateway web)

if ! kind get clusters | grep -qx "$CLUSTER"; then
  echo "==> creating kind cluster $CLUSTER (web on http://localhost:3000, API on :8080)"
  kind create cluster --name "$CLUSTER" --config kind-config.yaml
fi

for svc in "${SERVICES[@]}"; do
  img="$REGISTRY/courier-$svc"
  if [[ "$SOURCE" == local ]]; then
    echo "==> building $svc from ../courier-$svc"
    docker build -q -t "$img:dev" "../courier-$svc"
  else
    echo "==> pulling $svc"
    docker pull -q "$img:latest"
    docker tag "$img:latest" "$img:dev"
  fi
  kind load docker-image --name "$CLUSTER" "$img:dev"
done

SECRET=$(kubectl --context "kind-$CLUSTER" get secret "$RELEASE-secrets" -o jsonpath='{.data.JWT_SECRET}' 2>/dev/null | base64 -d || true)
SECRET=${SECRET:-$(openssl rand -hex 32)}

echo "==> helm upgrade --install $RELEASE"
helm upgrade --install "$RELEASE" charts/courier \
  --kube-context "kind-$CLUSTER" \
  -f charts/courier/values-kind.yaml \
  --set jwtSecret="$SECRET" \
  --set-string podRestartToken="$(date +%s)" \
  --wait --timeout 5m

kubectl --context "kind-$CLUSTER" get pods -l app.kubernetes.io/instance="$RELEASE"
echo
echo "Courier is up. If this cluster was created from kind-config.yaml, open http://localhost:3000"
echo "Otherwise: kubectl port-forward svc/$RELEASE-web 3000:8080"
