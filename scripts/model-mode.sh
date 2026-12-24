#!/usr/bin/env bash
# Switches the model router mode of the running durin (make model-mode).
# Usage: make model-mode MODE=default|fake [FORCE=1]
#        make model-mode                    (prints the deployed mode, changes nothing)
#
#   default  Model calls go to MODELROUTER_PRIMARY, and past its tokens per minute, or when
#            it fails, to MODELROUTER_SECONDARY. Both names and the limit come from the
#            deployed durin-config, which make deploy builds from config.yaml.
#   fake     A scripted stand-in plays the model. The negative scenarios, make test-safety
#            and make test-durability need it.
#
# What it does:
# 1. Reads MODELROUTER_MODE from the ConfigMap durin-system/durin-config. When it already
#    holds MODE, nothing is changed and durin is not restarted.
# 2. Refuses while a refund is open (durin_workflows_total started minus completed and
#    failed, and no real agent pod or ServiceAccount left in durin-agents). A restart cuts
#    the agents of an open refund off from their grants. FORCE=1 skips this gate.
# 3. Patches MODELROUTER_MODE in the ConfigMap, restarts only the durin Deployment and waits
#    for its rollout. Temporal and the mock provider are not restarted, so workflow history
#    and payouts stay. The gateway grants and the audit ring are in durin's memory and are
#    empty after the restart.
#
# The switch lasts until the next make deploy, which rebuilds durin-config from config.yaml.
# To make a mode permanent set MODELROUTER_MODE in config.yaml.
#
# Every kubectl call names --context kind-durin. Compatible with macOS /bin/bash 3.2.
# Exit codes: 0 done or nothing to do, 1 refused or failed, 2 bad arguments or cluster not up.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

MODE="${MODE:-}"
FORCE="${FORCE:-}"
K="kubectl --context kind-durin"
NS_SYS="durin-system"
NS_AG="durin-agents"
AGENT_SEL='app=agent,!durin-probe,!durin-fixture'
P_OPS=18097
OPS_BASE="http://127.0.0.1:${P_OPS}"
M_WF="durin_workflows_total"
PF_PID=""
WORK=""

case "$MODE" in
"" | default | fake) ;;
*)
	echo "model-mode: FAIL, MODE must be default or fake (usage: make model-mode MODE=default|fake). Nothing was changed."
	exit 2
	;;
esac
case "$FORCE" in
"" | 1) ;;
*)
	echo "model-mode: FAIL, FORCE must be 1 or unset. Nothing was changed."
	exit 2
	;;
esac

cleanup() {
	if [ -n "$PF_PID" ]; then
		kill "$PF_PID" >/dev/null 2>&1 || true
		wait "$PF_PID" >/dev/null 2>&1 || true
	fi
	if [ -n "$WORK" ]; then rm -rf "$WORK"; fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

for t in kubectl curl awk; do
	if ! command -v "$t" >/dev/null 2>&1; then
		echo "model-mode: $t not found"
		exit 2
	fi
done

# One read of the ConfigMap. A failed read is not the same as an unset key.
if ! have="$($K -n "$NS_SYS" get configmap durin-config -o jsonpath='{.data.MODELROUTER_MODE}' 2>/dev/null)"; then
	echo "model-mode: FAIL, ConfigMap ${NS_SYS}/durin-config is unreadable. Is the cluster up (make up)?"
	exit 2
fi
pair="$($K -n "$NS_SYS" get configmap durin-config \
	-o jsonpath='primary {.data.MODELROUTER_PRIMARY}, secondary {.data.MODELROUTER_SECONDARY}, {.data.MODELROUTER_PRIMARY_TOKENS_PER_MINUTE} tokens per minute' 2>/dev/null)"

if [ -z "$MODE" ]; then
	echo "model-mode: deployed mode is ${have:-<unset>} (${pair})"
	exit 0
fi
if [ "$have" = "$MODE" ]; then
	echo "model-mode: already ${MODE}, nothing changed and durin not restarted"
	exit 0
fi

# open_refunds: started minus completed and failed, or "unreadable".
open_refunds() {
	local code
	code="$(curl -s --max-time 10 -o "$WORK/metrics" -w '%{http_code}' "${OPS_BASE}/metrics" 2>/dev/null)"
	if [ "$code" != "200" ] || [ ! -s "$WORK/metrics" ]; then
		echo unreadable
		return
	fi
	awk -v m="$M_WF" '
		index($0, m "{") == 1 {
			if ($0 ~ /state="started"/) open += $NF
			if ($0 ~ /state="(completed|failed)"/) open -= $NF
		}
		END { printf "%d\n", open }
	' "$WORK/metrics"
}

if [ "$FORCE" = "1" ]; then
	echo "model-mode: FORCE=1, the open refund gate is skipped"
else
	WORK="$(mktemp -d "${TMPDIR:-/tmp}/durin-mode.XXXXXX")" || exit 2
	$K -n "$NS_SYS" port-forward svc/durin "${P_OPS}:9090" >"$WORK/pf.log" 2>&1 &
	PF_PID=$!
	i=0
	while [ "$i" -lt 40 ]; do
		if curl -fsS --max-time 2 -o /dev/null "${OPS_BASE}/ping" 2>/dev/null; then break; fi
		sleep 0.5
		i=$((i + 1))
	done
	open="$(open_refunds)"
	kill "$PF_PID" >/dev/null 2>&1 || true
	wait "$PF_PID" >/dev/null 2>&1 || true
	PF_PID=""
	if ! left="$($K -n "$NS_AG" get pods,serviceaccounts -l "$AGENT_SEL" -o name 2>/dev/null | awk 'NF' | paste -sd ' ' -)"; then
		left="kubectl get failed"
	fi
	echo "model-mode: open refunds ${open}, agent pods or ServiceAccounts left: ${left:-none}"
	if [ "$open" != "0" ] || [ -n "$left" ]; then
		echo "model-mode: FAIL, a refund is still open (or durin is unreadable), and a restart would cut it. Wait for it to end, or pass FORCE=1. Nothing was changed."
		exit 1
	fi
fi

echo "model-mode: switching MODELROUTER_MODE from ${have:-<unset>} to ${MODE} and restarting durin..."
if ! $K -n "$NS_SYS" patch configmap durin-config --type merge \
	-p "{\"data\":{\"MODELROUTER_MODE\":\"${MODE}\"}}" >/dev/null; then
	echo "model-mode: FAIL, the ConfigMap patch was refused. Nothing was restarted."
	exit 1
fi
if ! $K -n "$NS_SYS" rollout restart deployment/durin >/dev/null; then
	echo "model-mode: FAIL, the restart was refused. durin-config holds ${MODE}, durin still runs ${have:-<unset>}."
	exit 1
fi
if ! $K -n "$NS_SYS" rollout status deployment/durin --timeout=180s; then
	echo "model-mode: FAIL, durin did not become ready in ${MODE} mode. Read: kubectl --context kind-durin -n ${NS_SYS} logs deploy/durin"
	exit 1
fi
echo "model-mode: durin runs in ${MODE} mode (${pair})"
