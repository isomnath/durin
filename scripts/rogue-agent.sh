#!/usr/bin/env bash
# Rogue agent fixture on kind-durin (owner: infra).
# Called from mk/fixtures.mk:
#   pod   apply SA agent-rogue and pod rogue-agent (deploy/k8s/fixtures/rogue-agent.yaml) in
#         durin-agents, then wait for the pod to be Ready (120 s)
#   down  delete every durin-fixture=rogue pod (and wait) and service account, then fail if any
#         durin-fixture=rogue object is left in any namespace. Safe to run when nothing was
#         created (make demo and make test-safety run it from their EXIT traps).
# Neither step restarts durin. Cluster-changing: only make demo and make test-safety run it.
# Every kubectl call passes --context kind-durin. The pod holds no token and no secret.
set -euo pipefail
DURIN_ROOT="$(cd "$(dirname "$0")/.." && pwd)" || exit 1
cd "$DURIN_ROOT" || exit 1

DURIN_KUBECTL="kubectl --context kind-durin"
DURIN_AGENTS_NS=durin-agents
DURIN_FIXTURE_LABEL=durin-fixture=rogue
DURIN_ROGUE_POD=rogue-agent
DURIN_ROGUE_MANIFEST="$DURIN_ROOT/deploy/k8s/fixtures/rogue-agent.yaml"
DURIN_READY_TIMEOUT=120s
DURIN_DELETE_TIMEOUT=120s

rogue_pod() {
  echo "rogue-agent: applying SA agent-rogue and pod $DURIN_ROGUE_POD in $DURIN_AGENTS_NS..."
  $DURIN_KUBECTL apply -f "$DURIN_ROGUE_MANIFEST"
  echo "rogue-agent: waiting for pod $DURIN_ROGUE_POD to be Ready ($DURIN_READY_TIMEOUT)..."
  $DURIN_KUBECTL -n "$DURIN_AGENTS_NS" wait --for=condition=Ready "pod/$DURIN_ROGUE_POD" \
    --timeout="$DURIN_READY_TIMEOUT"
  echo "rogue-agent: pod ready"
}

rogue_down() {
  echo "rogue-agent: deleting the $DURIN_FIXTURE_LABEL pods..."
  $DURIN_KUBECTL -n "$DURIN_AGENTS_NS" delete pod -l "$DURIN_FIXTURE_LABEL" --ignore-not-found \
    --wait=true --timeout="$DURIN_DELETE_TIMEOUT"
  echo "rogue-agent: deleting the $DURIN_FIXTURE_LABEL service accounts..."
  $DURIN_KUBECTL -n "$DURIN_AGENTS_NS" delete serviceaccount -l "$DURIN_FIXTURE_LABEL" --ignore-not-found \
    --wait=true --timeout="$DURIN_DELETE_TIMEOUT"

  local left
  left="$($DURIN_KUBECTL get pod,serviceaccount,configmap --all-namespaces -l "$DURIN_FIXTURE_LABEL" -o name)"
  if [ -n "$left" ]; then
    echo "rogue-agent: FAIL, objects left after down:"
    echo "$left"
    exit 1
  fi
  echo "rogue-agent: down, no $DURIN_FIXTURE_LABEL object left"
}

case "${1:-}" in
  pod) rogue_pod ;;
  down) rogue_down ;;
  *)
    echo "usage: scripts/rogue-agent.sh pod|down"
    exit 2
    ;;
esac
