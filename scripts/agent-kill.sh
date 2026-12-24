#!/usr/bin/env bash
# Kills the running pods of one agent (make agent-kill AGENT=<agent_id>).
# It changes the cluster. make test-durability uses it.
# 1. Refuses an AGENT outside contracts.AgentIDPattern (^[a-z0-9][a-z0-9-]{0,53}$), before any
#    kubectl call, so a bad value never reaches a label selector.
# 2. Lists the pods in durin-agents labelled app=agent,durin-agent=<AGENT> in phase Running,
#    skipping any pod that is already terminating (a deletionTimestamp still reports Running).
# 3. Force-deletes each by name (--grace-period=0 --force --wait=false), so the kill is a real
#    crash and not a graceful SIGTERM stop, and prints its bare name, one per line, so a caller
#    can capture stdout. FAIL lines go to stderr. Exits 1 when there is none.
# Every kubectl call passes --context kind-durin.
set -euo pipefail

DURIN_KUBECTL="kubectl --context kind-durin"
DURIN_AGENTS_NS=durin-agents
DURIN_AGENT_ID_PATTERN='^[a-z0-9][a-z0-9-]{0,53}$'

AGENT="${AGENT:-}"
if ! [[ "$AGENT" =~ $DURIN_AGENT_ID_PATTERN ]]; then
  echo "agent-kill: FAIL, AGENT must match $DURIN_AGENT_ID_PATTERN (usage: make agent-kill AGENT=<agent_id>)" >&2
  exit 1
fi

pods_json="$($DURIN_KUBECTL -n "$DURIN_AGENTS_NS" get pods \
  -l "app=agent,durin-agent=$AGENT" --field-selector=status.phase=Running -o json)"
pods="$(printf '%s' "$pods_json" | jq -r '.items[] | select(.metadata.deletionTimestamp == null) | .metadata.name')"

if [ -z "$pods" ]; then
  echo "agent-kill: FAIL, no Running pod labelled app=agent,durin-agent=$AGENT in $DURIN_AGENTS_NS" >&2
  exit 1
fi

for p in $pods; do
  $DURIN_KUBECTL -n "$DURIN_AGENTS_NS" delete pod "$p" --grace-period=0 --force --wait=false >/dev/null
  echo "$p"
done
