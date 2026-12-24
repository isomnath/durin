#!/usr/bin/env bash
# Print the gateway audit ring (make audit). Read-only.
# Usage: AGENT=<agent_id> scripts/audit.sh, or scripts/audit.sh [agent_id]
#
# AGENT comes from the environment (make exports command-line variables, mk/obs.mk pins the value
# against Make expansion), never from the recipe text. A non-empty AGENT outside
# contracts.AgentIDPattern (^[a-z0-9][a-z0-9-]{0,53}$) is refused before any kubectl or curl
# call. An empty AGENT prints the whole ring.
# Port-forwards svc/durin 19091:9090 in durin-system (kind-durin only), waits for /ping, calls
# GET /audit (with ?agent_id=<id> when an agent is given) and prints "audit: <n> lines" followed
# by each line as compact JSON. Exits non-zero when the forward or the call fails, when /audit
# is not served, or when the envelope has success: false.
# Needs kubectl, curl and jq.
set -euo pipefail

DURIN_AGENT_ID_PATTERN='^[a-z0-9][a-z0-9-]{0,53}$'
AGENT="${AGENT:-${1:-}}"
if [ -n "$AGENT" ] && ! [[ "$AGENT" =~ $DURIN_AGENT_ID_PATTERN ]]; then
  echo "audit: FAIL, AGENT must match $DURIN_AGENT_ID_PATTERN (usage: make audit [AGENT=<agent_id>])" >&2
  exit 1
fi
K="kubectl --context kind-durin"
NS=durin-system
PORT=19091
BASE="http://localhost:${PORT}"

PF_PID=""
PF_LOG="$(mktemp)"
BODY="$(mktemp)"
cleanup() {
  if [ -n "$PF_PID" ]; then kill "$PF_PID" >/dev/null 2>&1 || true; fi
  rm -f "$PF_LOG" "$BODY" || true
}
trap cleanup EXIT

$K -n "$NS" port-forward svc/durin "${PORT}:9090" >"$PF_LOG" 2>&1 &
PF_PID=$!

ready=0
for _ in $(seq 1 30); do
  if ! kill -0 "$PF_PID" >/dev/null 2>&1; then break; fi
  if curl -fsS -o /dev/null "${BASE}/ping" 2>/dev/null; then ready=1; break; fi
  sleep 0.5
done
if [ "$ready" != "1" ]; then
  echo "audit: FAIL, could not reach ${BASE}/ping through port-forward svc/durin in ${NS}" >&2
  cat "$PF_LOG" >&2 || true
  exit 1
fi

URL="${BASE}/audit"
if [ -n "$AGENT" ]; then
  URL="${URL}?agent_id=$(jq -rn --arg v "$AGENT" '$v|@uri')"
fi

code="$(curl -sS -o "$BODY" -w '%{http_code}' "$URL")" || {
  echo "audit: FAIL, GET ${URL} did not complete" >&2
  exit 1
}

if [ "$code" = "404" ]; then
  echo "audit: FAIL, GET /audit is not served on :9090: $(cat "$BODY")" >&2
  exit 1
fi
if ! jq -e 'type == "object"' "$BODY" >/dev/null 2>&1; then
  echo "audit: FAIL, GET ${URL} returned HTTP ${code} with a body that is not a JSON envelope" >&2
  exit 1
fi
if [ "$(jq -r '.success' "$BODY")" != "true" ]; then
  echo "audit: FAIL, HTTP ${code}: $(jq -c '.error // {}' "$BODY")" >&2
  exit 1
fi
if ! jq -e '.data.lines | type == "array"' "$BODY" >/dev/null 2>&1; then
  echo "audit: FAIL, the envelope has no data.lines array" >&2
  exit 1
fi

echo "audit: $(jq '.data.lines | length' "$BODY") lines"
jq -c '.data.lines[]' "$BODY"
