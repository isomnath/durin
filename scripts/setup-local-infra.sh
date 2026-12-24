#!/usr/bin/env bash
# Creates the kind cluster durin and everything that runs in it (make setup-local-infra).
# make runs clean-stale-infra and setup-local-directories first. Every kubectl call passes
# --context kind-durin, and the current context is never used.
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1

DURIN_KUBECTL="kubectl --context kind-durin"
DURIN_TIMEOUT=300s

# kind create switches the kubeconfig current-context to kind-durin. Record the caller's context
# and restore it on exit, even on failure. If there was none, leave what kind set.
# (kubectl config edits the kubeconfig, not a cluster, so it is the one call without --context.)
DURIN_PREV_CONTEXT=$(kubectl config current-context 2>/dev/null || true)
restore_context() {
  if [ -n "$DURIN_PREV_CONTEXT" ]; then
    kubectl config use-context "$DURIN_PREV_CONTEXT" >/dev/null 2>&1 || true
    echo "setup-local-infra: restored kubeconfig current-context to $DURIN_PREV_CONTEXT"
  fi
}
trap restore_context EXIT

echo "setup-local-infra: creating kind cluster durin..."
kind create cluster --name durin --config deploy/kind/cluster.yaml --wait 120s

echo "setup-local-infra: creating namespaces..."
$DURIN_KUBECTL apply -f deploy/k8s/namespaces.yaml

# Istio before any workload, so pods in the injected namespaces get sidecars.
echo "setup-local-infra: installing Istio (minimal profile, native sidecars)..."
istioctl install --context kind-durin -f deploy/istio/istio-operator.yaml -y
$DURIN_KUBECTL -n istio-system rollout status deploy/istiod --timeout="$DURIN_TIMEOUT"

echo "setup-local-infra: applying mesh policies (strict mTLS, AuthorizationPolicies)..."
$DURIN_KUBECTL apply -f deploy/istio/peerauthentication.yaml
$DURIN_KUBECTL apply -f deploy/istio/authorizationpolicies.yaml

# Second layer under the mesh policies: default deny in durin-agents and durin-exec.
echo "setup-local-infra: applying NetworkPolicies (default deny in durin-agents and durin-exec)..."
$DURIN_KUBECTL apply -f deploy/k8s/networkpolicies.yaml

echo "setup-local-infra: applying Temporal dev server (durin-system)..."
$DURIN_KUBECTL apply -f deploy/k8s/temporal.yaml

echo "setup-local-infra: applying observability stack (deploy/obs)..."
$DURIN_KUBECTL apply -k deploy/obs

echo "setup-local-infra: waiting for observability to be ready..."
$DURIN_KUBECTL -n durin-obs rollout status deploy/victoriametrics --timeout="$DURIN_TIMEOUT"
$DURIN_KUBECTL -n durin-obs rollout status deploy/grafana --timeout="$DURIN_TIMEOUT"

echo "setup-local-infra: waiting for Temporal to be ready..."
$DURIN_KUBECTL -n durin-system rollout status deploy/temporal --timeout="$DURIN_TIMEOUT"

echo "setup-local-infra: ready"
