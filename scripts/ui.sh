#!/usr/bin/env bash
# Opens the visualization tools of the kind cluster durin in browser tabs (make ui).
# Usage: bash scripts/ui.sh            (normally via: make ui)
#        NO_OPEN=1 bash scripts/ui.sh  (port-forward and print the URLs, open no tab)
#
# Read-only against the cluster: kubectl get and kubectl port-forward only, always with
# --context kind-durin. It starts one port-forward per tool, waits until each answers, opens one
# tab per page, and then stays in the foreground. Ctrl-C stops every port-forward it started.
#
#   tool             service                        local URL
#   Temporal UI      durin-system/temporal:8233     http://localhost:8233/namespaces/durin/workflows
#   Grafana          durin-obs/grafana:3000         http://localhost:3000/d/durin
#
# The Temporal tab opens the Temporal namespace durin (TEMPORAL_NAMESPACE in config.yaml and
# --namespace in deploy/k8s/temporal.yaml), not the empty built-in default.
#
# A port-forward enters on loopback and bypasses the mesh policies. That is what lets an operator
# read Temporal from the laptop, and it is why these pages prove nothing about what a
# pod in the cluster may reach.
# A tool whose local port is taken, or whose Service is missing, gets a SKIP line and the rest
# still open. The script exits 1 when nothing could be forwarded.
#
# Compatible with macOS /bin/bash 3.2 (no associative arrays, no mapfile).
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

NO_OPEN="${NO_OPEN:-}"
case "$NO_OPEN" in
  "" | 0) NO_OPEN="" ;;
  1) ;;
  *)
    echo "ui: FAIL, NO_OPEN must be empty, 0 or 1. Nothing was started." >&2
    exit 2
    ;;
esac

K="kubectl --context kind-durin"
DURIN_UI_WAIT=20

# One row per port-forward: namespace|service|port|path that must answer.
DURIN_UI_FORWARDS="
durin-system|temporal|8233|/
durin-obs|grafana|3000|/api/health
"
# One row per tab: port|label|path. A tab opens only when its port was forwarded.
DURIN_UI_TABS="
8233|Temporal UI|/namespaces/durin/workflows
3000|Grafana dashboard|/d/durin
"

if ! kind get clusters 2>/dev/null | grep -qx durin; then
  echo "ui: FAIL, kind cluster durin is not running. Run make up first." >&2
  exit 1
fi

LOG_DIR="$(mktemp -d "${TMPDIR:-/tmp}/durin-ui.XXXXXX")" || exit 1
pf_pids=""
ready_ports=""

cleanup() {
  for pid in $pf_pids; do
    kill "$pid" >/dev/null 2>&1 || true
  done
  rm -rf "$LOG_DIR"
  echo
  echo "ui: port-forwards stopped"
}
trap cleanup EXIT
trap 'exit 0' INT TERM

port_in_use() {
  lsof -nP -iTCP:"$1" -sTCP:LISTEN >/dev/null 2>&1
}

# wait_http <port> <path>: true once the page answers, false after DURIN_UI_WAIT seconds.
wait_http() {
  local i=0
  while [ "$i" -lt "$DURIN_UI_WAIT" ]; do
    if curl -sf -o /dev/null --max-time 2 "http://localhost:$1$2"; then
      return 0
    fi
    i=$((i + 1))
    sleep 1
  done
  return 1
}

open_tab() {
  if [ -n "$NO_OPEN" ]; then
    return 0
  fi
  if command -v open >/dev/null 2>&1; then
    open "$1"
  elif command -v xdg-open >/dev/null 2>&1; then
    xdg-open "$1" >/dev/null 2>&1
  else
    echo "ui: no open or xdg-open command found, open $1 by hand"
  fi
}

OLD_IFS="$IFS"
for row in $DURIN_UI_FORWARDS; do
  IFS='|' read -r ns svc port health <<EOF
$row
EOF
  IFS="$OLD_IFS"
  if port_in_use "$port"; then
    echo "ui: SKIP $svc, local port $port is already in use (stop what holds it, then rerun)"
    continue
  fi
  if ! $K -n "$ns" get svc "$svc" >/dev/null 2>&1; then
    echo "ui: SKIP $svc, Service $ns/$svc not found"
    continue
  fi
  $K -n "$ns" port-forward "svc/$svc" "$port:$port" >"$LOG_DIR/$svc.log" 2>&1 &
  pid=$!
  pf_pids="$pf_pids $pid"
  if wait_http "$port" "$health"; then
    ready_ports="$ready_ports $port"
    echo "ui: $ns/$svc forwarded to http://localhost:$port"
  else
    echo "ui: SKIP $svc, no answer on localhost:$port within ${DURIN_UI_WAIT}s: $(tail -n 1 "$LOG_DIR/$svc.log" 2>/dev/null)"
    kill "$pid" >/dev/null 2>&1 || true
  fi
done
IFS="$OLD_IFS"

if [ -z "$ready_ports" ]; then
  echo "ui: FAIL, nothing could be forwarded" >&2
  exit 1
fi

echo
IFS='
'
for row in $DURIN_UI_TABS; do
  [ -n "$row" ] || continue
  port="${row%%|*}"
  rest="${row#*|}"
  label="${rest%%|*}"
  path="${rest#*|}"
  case " $ready_ports " in
    *" $port "*)
      url="http://localhost:$port$path"
      printf '  %-26s %s\n' "$label" "$url"
      open_tab "$url"
      ;;
  esac
done
IFS="$OLD_IFS"

echo
if [ -n "$NO_OPEN" ]; then
  echo "ui: NO_OPEN=1, no tab was opened. Press Ctrl-C to stop the port-forwards."
else
  echo "ui: tabs are open. Press Ctrl-C to stop the port-forwards."
fi
wait
