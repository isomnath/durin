#!/usr/bin/env bash
# Show one refund workflow (make status ID=<refund_id>). Read-only.
#
# 1. Reads ID from the environment (make exports command-line variables, mk/obs.mk pins the value
#    against Make expansion), never from the recipe text. Refuses an ID outside
#    contracts.RefundIDPattern (^refund-user-[a-z0-9]{1,10}-order-[a-z0-9]{1,10}$) before any
#    kubectl or curl call. That pattern is a subset of contracts.AgentIDPattern.
# 2. Port-forwards svc/durin 19081:8080 in durin-system (kind-durin only) and waits for /ping.
# 3. Calls GET /refunds/<id>. The API answers it from a Temporal query of the workflow, so this
#    script needs no Temporal CLI of its own.
# 4. stdout: exactly the response envelope printed with `jq .` (also for a non-200 JSON body).
#    stderr: the progress and FAIL lines, and on a 200 a summary with one line per agent (role,
#    state, tokens used against budget, cost, the agent's latest step).
# 5. Exits 0 only when the status is 200. A trap kills the port-forward on every exit.
# Needs kubectl, curl and jq.
set -euo pipefail

DURIN_REFUND_ID_PATTERN='^refund-user-[a-z0-9]{1,10}-order-[a-z0-9]{1,10}$'

ID="${ID:-}"
if ! [[ "$ID" =~ $DURIN_REFUND_ID_PATTERN ]]; then
  echo "status: FAIL, ID must match $DURIN_REFUND_ID_PATTERN (usage: make status ID=<refund_id>)" >&2
  exit 1
fi

K="kubectl --context kind-durin"
NS=durin-system
PORT=19081
BASE="http://localhost:${PORT}"

PF_PID=""
PF_LOG="$(mktemp)"
BODY="$(mktemp)"
cleanup() {
  if [ -n "$PF_PID" ]; then kill "$PF_PID" >/dev/null 2>&1 || true; fi
  rm -f "$PF_LOG" "$BODY" || true
}
trap cleanup EXIT

$K -n "$NS" port-forward svc/durin "${PORT}:8080" >"$PF_LOG" 2>&1 &
PF_PID=$!

ready=0
for _ in $(seq 1 30); do
  if ! kill -0 "$PF_PID" >/dev/null 2>&1; then break; fi
  if curl -fsS -o /dev/null "${BASE}/ping" 2>/dev/null; then ready=1; break; fi
  sleep 0.5
done
if [ "$ready" != "1" ]; then
  echo "status: FAIL, could not reach ${BASE}/ping through port-forward svc/durin in ${NS}" >&2
  cat "$PF_LOG" >&2 || true
  exit 1
fi

URL="${BASE}/refunds/${ID}"
code="$(curl -sS -o "$BODY" -w '%{http_code}' "$URL")" || {
  echo "status: FAIL, GET ${URL} did not complete" >&2
  exit 1
}

if ! jq -e 'type == "object"' "$BODY" >/dev/null 2>&1; then
  echo "status: FAIL, GET /refunds/${ID} returned HTTP ${code} with a body that is not a JSON envelope" >&2
  exit 1
fi
jq . "$BODY"

if [ "$code" != "200" ]; then
  echo "status: FAIL, GET /refunds/${ID} returned HTTP ${code}: $(jq -c '.error // {}' "$BODY")" >&2
  exit 1
fi

jq -r --arg id "$ID" '
  .data as $d
  | "status: \($id) is \($d.status // "unknown"), \(($d.steps // []) | length) steps, \(($d.agents // []) | length) agents",
    (($d.agents // [])[] | . as $a
      | ([($d.steps // [])[] | select(.agent_id == $a.agent_id)] | last) as $s
      | "status: agent \($a.agent_id) role=\($a.role) state=\($a.state) tokens=\($a.tokens_used)/\($a.token_budget) cost_usd=\($a.cost_usd) step="
        + (if $s == null then "none" else "\($s.kind) \($s.target) \($s.decision)" end))
' "$BODY" >&2 || true
