#!/usr/bin/env bash
# Deletes the kind cluster named durin and any stray containers from earlier runs (make clean-stale-infra).
# - Only the cluster named exactly "durin" is touched, and no other kind cluster or kube context.
# - Never fails: every step tolerates errors and the script always exits 0.
cd "$(dirname "$0")/.." || exit 0

DURIN_CLUSTER=durin

if kind get clusters 2>/dev/null | grep -qx "$DURIN_CLUSTER"; then
  echo "clean-stale-infra: deleting kind cluster $DURIN_CLUSTER..."
  kind delete cluster --name "$DURIN_CLUSTER" || true
else
  echo "clean-stale-infra: no kind cluster named $DURIN_CLUSTER"
fi

# Stray node containers: selected by kind's exact cluster label, never by a name substring.
stray=$(docker ps -aq --filter "label=io.x-k8s.kind.cluster=$DURIN_CLUSTER" 2>/dev/null || true)
if [ -n "$stray" ]; then
  echo "clean-stale-infra: removing stray containers of cluster $DURIN_CLUSTER..."
  # shellcheck disable=SC2086
  docker rm -f $stray >/dev/null 2>&1 || true
else
  echo "clean-stale-infra: no stray containers"
fi

exit 0
