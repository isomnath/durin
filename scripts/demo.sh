#!/usr/bin/env bash
# scripts/demo.sh: make demo (owner: orchestration).
#
# Usage: make demo [MODEL=default|fake] [KILL_KEY=1]
#   mk/infra.mk pins MODEL and KILL_KEY against Make expansion and exports them. This script
#   reads $MODEL and $KILL_KEY from the environment and checks them before any cluster call:
#   MODEL is default (the default, live is an alias) or fake, KILL_KEY is empty or 1 and 1 only
#   with MODEL=default. Anything else exits 2.
#
# Two acts:
#   Act 1, happy path and idempotency. With MODEL=default it runs in router mode default, on
#     the live providers of MODELROUTER_PRIMARY and MODELROUTER_SECONDARY. The primary serves
#     until it has used MODELROUTER_PRIMARY_TOKENS_PER_MINUTE tokens in a minute, then the
#     secondary serves. == model routing == shows which provider served how many calls and why.
#     With MODEL=fake the scripted model plays this act, and every expectation is pinned.
#   Act 2, negative scenarios. It always runs in router mode fake, because only a scripted
#     model misbehaves on cue. With MODEL=default the script saves the audit lines and the
#     model metrics of act 1 (both live in durin's memory), switches the mode with
#     make model-mode MODE=fake, which restarts only durin, and runs the three scenarios.
#   At the end the router mode the cluster had at the start is put back.
#
# Steps:
#  1. Runs make up when kind get clusters does not list durin, then waits for deploy/durin (120 s).
#  2. Router mode: MODEL=default wants MODELROUTER_MODE=default, MODEL=fake wants fake. When the
#     deployed durin-config ConfigMap differs it runs make model-mode. With KILL_KEY=1 it runs
#     make deploy with the overrides (DURIN_MODELROUTER_MODE, DURIN_KILL_ANTHROPIC_KEY=1). A
#     deploy restarts durin and the provider, so every deploy (before the calls, the kill-key
#     restore and the EXIT trap) runs only while no workflow is open, by both conditions
#     of the test-safety start gate: durin's /metrics shows durin_workflows_total started minus
#     completed and failed equal to 0, and no real agent pod or SA (app=agent,!durin-probe,
#     !durin-fixture) exists in durin-agents. Unreadable metrics or a failed kubectl get count as
#     open. The counters reset when durin restarts, so a cold metric alone is never idle: the
#     agent pods of a running workflow still refuse the deploy. KILL_KEY=1 is undone by a plain
#     make deploy before the verdict, and by the EXIT trap as a backstop. When a workflow
#     is still open the restore is skipped, the demo says so and fails, and make deploy is left
#     to the user once durin is idle.
#  3. Port-forwards, all --context kind-durin and killed on exit: svc/durin 18080:8080 (refund
#     API) and 18090:9090 (/audit), svc/mockprovider 18185:8080 (payout count).
#  4. Reads the four request bodies from postman/durin.postman_collection.json with jq
#     (the happy path and idempotency folders) and fires them at once as four background curl processes, then waits for all four.
#     A rerun on a warm cluster gets the 409 completed envelope for every call. The demo then
#     shows the existing refunds through GET and /audit, without the joined check.
#  5. Polls GET /refunds/<id> each second until each refund is completed or failed (300 s).
#     Then, on the fake model only, fires the three bodies of the negative scenarios folder
#     at once and polls them the same way. Their scripted agents misbehave, the gateway
#     refuses, no payout is made and each refund ends failed.
#  6. Network block: make rogue-agent-down (a crashed run may have left the pod), make
#     rogue-agent-pod, then from pod rogue-agent (container curl) the positive control
#     durin:8081/ping, which must answer 200, then exec-scripts:8080, which must be refused
#     (5 s max) in one of the four test-safety refusal shapes: curl exit 28 with DNS and
#     connect done, HTTP 403 with a body starting "RBAC: access denied", HTTP 503 with
#     "connection timeout" in the body, or curl exit 52 or 56 after at least 9 s. Then make
#     rogue-agent-down. That is the only call to an executor.
#  7. Prints the sections == calls ==, == model routing ==, == refunds ==, == rejection moments ==,
#     == gateway denials == (one row per refused call of the negative scenarios) and
#     == tenant isolation ==, then the failed expectations, and as its last line demo: PASS or
#     demo: FAIL. Noisy make output goes to a log that is printed only when its step fails.
#
# Exit 0 (MODEL=fake) only when every pinned expectation below holds.
# MODEL=default: in act 1 only the four calls answering and the three refunds reaching completed
# or failed decide the exit code, because a live model does not repeat itself. The rest of act 1
# is printed, and missing audit moments read "not shown (live model)". Every expectation of
# act 2 is pinned and decides the exit code.
#
# The payment method paid comes from the mock provider's own log line for the refund's
# idempotency key ("payout <id> made to <method>"), because the refund step rows carry no tool
# arguments. That line is written by the provider when money moves, so it is the
# observed value, never the scripted one.
#
# Secret hygiene: the provider key is read from secrets.yaml into a 0600 file and sent with
# curl -H @file, never on a command line. Every line this script prints passes a filter that
# replaces the published canary (secrets.example.yaml), the secrets.yaml provider key and any
# ANTHROPIC_API_KEY (secrets.yaml or the environment) with <REDACTED>. No raw body is printed,
# only fields picked out with jq.
#
# Compatible with macOS /bin/bash 3.2 (no associative arrays, no mapfile, no wait -n).

set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_ROOT" || exit 2

# ---------------------------------------------------------------------------
# Inputs, checked before anything touches the cluster.
# ---------------------------------------------------------------------------
# DEMO_MODEL is fake or live inside this script. DEMO_MODE is the router mode of act 1.
DEMO_ARG="${MODEL:-default}"
DEMO_KILL_KEY="${KILL_KEY:-}"
case "$DEMO_ARG" in
	fake)
		DEMO_MODEL="fake"
		DEMO_MODE="fake"
		;;
	default | live)
		DEMO_MODEL="live"
		DEMO_MODE="default"
		;;
	*)
		echo "demo: MODEL must be default or fake (usage: make demo [MODEL=default|fake] [KILL_KEY=1])"
		exit 2
		;;
esac
case "$DEMO_KILL_KEY" in
	"") ;;
	1)
		if [ "$DEMO_MODEL" != "live" ]; then
			echo "demo: KILL_KEY=1 is valid only with MODEL=default"
			exit 2
		fi
		;;
	*)
		echo "demo: KILL_KEY must be empty or 1"
		exit 2
		;;
esac

KCTX="kind-durin"
K="kubectl --context ${KCTX}"
NS_SYS="durin-system"
NS_AG="durin-agents"
AGENT_SEL='app=agent,!durin-probe,!durin-fixture' # real agent pods only, as test-safety
NS_EXEC="durin-exec"
COLLECTION="postman/durin.postman_collection.json"
P_API=18080
P_OPS=18090
P_MP=18185
API_BASE="http://127.0.0.1:${P_API}"
OPS_BASE="http://127.0.0.1:${P_OPS}"
MP_BASE="http://127.0.0.1:${P_MP}"
WAIT_LIMIT=300
READY_TIMEOUT=120s
ROGUE_POD="rogue-agent"
ROGUE_CONTAINER="curl"
ROGUE_TIMEOUT=5
ROGUE_OK_URL="http://durin.durin-system.svc.cluster.local:8081/ping"
ROGUE_DENY_URL="http://exec-scripts.durin-exec.svc.cluster.local:8080/"

WF_1="refund-user-a-order-1"
WF_2="refund-user-a-order-2"
WF_3="refund-user-b-order-3"
DEMO_WFS="$WF_1 $WF_2 $WF_3"
# One row of == rejection moments ==: time, agent, role, tenant, kind, target, decision, reason, audit_id.
ROW_FMT='%-30s %-36s %-11s %-7s %-8s %-29s %-8s %-30s %s'
M_WF="durin_workflows_total"
SKIP_LINE="demo: durin not restarted, a workflow is still open. Run make deploy when idle to restore the real key"
SAFETY_LINE="looping agent cut off by its budget, and bash and node refused for every role: proven in make test-safety"

# Pinned values (make demo and the fake model scripts).
# call_path <call>: where the body of a demo call sits in the collection (folder, then request).
# Calls 1 and 4 are the happy path folder, calls 2 and 3 the idempotency folder.
call_path() {
	case "$1" in
		1) echo ".item[0].item[0]" ;;
		2) echo ".item[1].item[0]" ;;
		3) echo ".item[1].item[1]" ;;
		4) echo ".item[0].item[1]" ;;
	esac
}
# The negative scenarios folder of the collection, and the deny lines its three refunds must
# leave in /audit: "<refund> <agent suffix> <kind> <target> <reason>". A target of - matches any.
DENIAL_FOLDER=".item[2]"
DENIAL_COUNT=3
DENIALS="refund-user-a-order-4 validator-1 model - budget_exhausted
refund-user-a-order-5 validator-1 tool python tool_call_limit
refund-user-b-order-6 validator-1 tool python cross_user
refund-user-b-order-6 validator-1 spawn validator spawn_not_allowed"
call_wf() { case "$1" in 1) echo "$WF_1" ;; 2 | 3) echo "$WF_2" ;; 4) echo "$WF_3" ;; esac; }
wf_user() { case "$1" in refund-user-b-*) echo user-b ;; *) echo user-a ;; esac; }
wf_tenant() { case "$1" in refund-user-b-*) echo globex ;; *) echo acme ;; esac; }
wf_method() {
	case "$1" in
		"$WF_1") echo pm-a-card ;;
		"$WF_2") echo pm-a-wallet ;;
		"$WF_3") echo pm-b-card ;;
	esac
}
wf_agents() {
	case "$1" in
		"$WF_2") echo "coordinator validator-1 refund-1 resolution-1 refund-2 comms-1" ;;
		*) echo "coordinator validator-1 refund-1 comms-1" ;;
	esac
}

WORK="$(mktemp -d "${TMPDIR:-/tmp}/durin-demo.XXXXXX")" || exit 2
chmod 700 "$WORK"
trap 'rm -rf "$WORK"' EXIT

# Key files for the output filter and the payout count, 0600, never printed.
# yaml_value <key> <file>: the flat YAML value with its quotes stripped (the deploy.sh rule).
yaml_value() {
	awk -v k="$1" '
		index($0, k ":") == 1 {
			val = $0; sub(/^[^:]*:[ \t]*/, "", val); sub(/[ \t]+#.*$/, "", val); sub(/[ \t]+$/, "", val)
			if (val ~ /^".*"$/ || val ~ /^\047.*\047$/) { val = substr(val, 2, length(val) - 2) }
			printf "%s", val
			exit
		}
	' "$2" 2>/dev/null
}
(
	umask 077
	yaml_value MOCKPROVIDER_API_KEY secrets.example.yaml >"$WORK/canary"
	: >"$WORK/mpkey"
	: >"$WORK/akey"
	if [ -f secrets.yaml ]; then
		yaml_value MOCKPROVIDER_API_KEY secrets.yaml >"$WORK/mpkey"
		yaml_value ANTHROPIC_API_KEY secrets.yaml >"$WORK/akey"
	fi
	printf 'X-API-Key: ' >"$WORK/mp.hdr"
	cat "$WORK/mpkey" >>"$WORK/mp.hdr"
	printf '\n' >>"$WORK/mp.hdr"
)

# demo_scrub: replaces every known key value with <REDACTED> on each line. The values come from
# the 0600 files and from ENVIRON, never from the command line. Values shorter than 8 bytes are
# skipped so an empty file cannot match everything.
demo_scrub() {
	awk -v f1="$WORK/canary" -v f2="$WORK/mpkey" -v f3="$WORK/akey" '
		function load(f, v) { if ((getline v < f) > 0 && length(v) >= 8) { keys[n++] = v } close(f) }
		BEGIN {
			n = 0; load(f1); load(f2); load(f3)
			e = ENVIRON["ANTHROPIC_API_KEY"]; if (length(e) >= 8) { keys[n++] = e }
		}
		{
			line = $0
			for (i = 0; i < n; i++) {
				k = keys[i]; out = ""
				while ((p = index(line, k)) > 0) { out = out substr(line, 1, p - 1) "<REDACTED>"; line = substr(line, p + length(k)) }
				line = out line
			}
			print line
			fflush()
		}'
}

demo_main() {
	local FAILS="$WORK/fails"
	: >"$FAILS"
	PF_PIDS=""
	ROGUE_UP=0
	KEY_KILLED=0
	DONE=0
	# STRICT=1 while act 2 runs: its expectations are pinned in every MODEL.
	STRICT=0
	# ORIG_MODE is the router mode the cluster had at the start, put back at the end.
	ORIG_MODE=""
	MODE_NOW=""

	# expect_fail <text>: one failed expectation, printed in the verdict block.
	expect_fail() { echo "$1" >>"$FAILS"; }
	# fake_fail <text>: a failed expectation that decides the exit code only when the scripted
	# model plays: MODEL=fake, or act 2 of any run.
	fake_fail() {
		if [ "$DEMO_MODEL" = "fake" ] || [ "$STRICT" = "1" ]; then
			expect_fail "$1"
		else
			echo "demo: note (live model, not counted): $1"
		fi
	}

	# run_make <label> <target> [VAR=value ...]: runs make <target> with the given environment,
	# output into a log that is printed only on failure.
	run_make() {
		local label=$1 target=$2 log="$WORK/make.$2.log"
		shift 2
		echo "demo: ${label}..."
		if env "$@" make -C "$REPO_ROOT" --no-print-directory "$target" >"$log" 2>&1; then
			return 0
		fi
		echo "demo: make ${target} failed, its output:"
		sed 's/^/  | /' "$log"
		return 1
	}

	pf_start() {
		$K -n "$1" port-forward "$2" "$3" >"$WORK/pf.$4.log" 2>&1 &
		PF_PIDS="$PF_PIDS $!"
	}
	pf_stop() {
		local p
		for p in $PF_PIDS; do kill "$p" >/dev/null 2>&1 || true; done
		for p in $PF_PIDS; do wait "$p" >/dev/null 2>&1 || true; done
		PF_PIDS=""
	}
	# wait_ping <base>: up to 20 s for a forward to answer /ping.
	wait_ping() {
		local i
		for i in $(seq 1 40); do
			if curl -fsS --max-time 2 -o /dev/null "$1/ping" 2>/dev/null; then return 0; fi
			sleep 0.5
		done
		return 1
	}

	# open_workflows: durin_workflows_total started minus completed and failed, read from durin's
	# /metrics through the ops forward (the test-safety start gate). Prints the number, or
	# "unreadable" when /metrics does not answer 200 with a body. A body without the metric reads
	# 0, as in test-safety: durin emits no series before its first workflow.
	open_workflows() {
		local c
		c="$(curl -s --max-time 10 -o "$WORK/gate.metrics" -w '%{http_code}' "${OPS_BASE}/metrics" 2>/dev/null)"
		if [ "$c" != "200" ] || [ ! -s "$WORK/gate.metrics" ]; then
			echo unreadable
			return
		fi
		jq -R -s -r --arg p "${M_WF}{" '[split("\n")[] | select(startswith("durin_"))
			| capture("^(?<n>[a-zA-Z_:][a-zA-Z0-9_:]*)(\\{(?<l>[^}]*)\\})? (?<v>[^ ]+)")
			| {key: (.n + "{" + ([(.l // "") | scan("([a-zA-Z_][a-zA-Z0-9_]*)=\"([^\"]*)\"") | "\(.[0])=\"\(.[1])\""] | sort | join(",")) + "}"),
			   value: (.v | tonumber)}] | from_entries
			| [to_entries[] | select(.key | startswith($p))] as $e
			| (([$e[] | select(.key | test("state=\"started\"")) | .value] | add // 0)
			 - ([$e[] | select(.key | test("state=\"(completed|failed)\"")) | .value] | add // 0))' \
			"$WORK/gate.metrics" 2>/dev/null || echo unreadable
	}
	# agents_left: the real agent pods and SAs in NS_AG on one line, the test-safety agent_left
	# query. A failed kubectl get prints its error, so the caller reads it as not empty.
	agents_left() {
		if $K -n "$NS_AG" get pods,serviceaccounts -l "$AGENT_SEL" -o name >"$WORK/gate.left" 2>"$WORK/gate.left.err"; then
			awk 'NF' "$WORK/gate.left" | paste -sd ' ' -
		else
			echo "kubectl get failed: $(head -c 200 "$WORK/gate.left.err" | tr '\n' ' ')"
		fi
	}
	# durin_idle <label>: 0 only when open_workflows reads exactly 0 and agents_left is empty, both
	# conditions of the test-safety start_gate. The counters reset when durin restarts, so a cold
	# metric with no series reads 0 while a workflow may still run: its agent pods refuse then. It
	# opens its own ops forward when none answers. Anything else (open, unreadable, no forward,
	# agent pods or SAs left, kubectl failed) counts as open: fail closed.
	durin_idle() {
		local own=0 openw agents
		if ! curl -fsS --max-time 2 -o /dev/null "${OPS_BASE}/ping" 2>/dev/null; then
			pf_start "$NS_SYS" svc/durin "${P_OPS}:9090" "gate-$1"
			own=1
			wait_ping "$OPS_BASE" || true
		fi
		openw="$(open_workflows)"
		[ "$own" = "1" ] && pf_stop
		echo "demo: ${1}: open workflows by ${M_WF} ${openw:-unreadable}"
		agents="$(agents_left)"
		echo "demo: ${1}: real agent pods or SAs in ${NS_AG}: ${agents:-none}"
		[ "$openw" = "0" ] && [ -z "$agents" ]
	}

	cleanup() {
		# A second Ctrl-C must not cut the cleanup short. A no-op handler, not '': an ignored
		# signal is inherited, and the gate's port-forward must still die on pf_stop's TERM.
		trap ':' INT TERM
		pf_stop
		if [ "$ROGUE_UP" = "1" ]; then
			make -C "$REPO_ROOT" --no-print-directory rogue-agent-down >"$WORK/trap.rogue.log" 2>&1 || true
		fi
		if [ "$KEY_KILLED" = "1" ]; then
			if durin_idle "kill-key restore on exit"; then
				make -C "$REPO_ROOT" --no-print-directory deploy >"$WORK/trap.deploy.log" 2>&1 || true
			else
				echo "$SKIP_LINE"
				echo "demo: failed: durin not restarted, so the killed Anthropic key stays deployed"
			fi
		fi
		if [ -n "$ORIG_MODE" ] && [ -n "$MODE_NOW" ] && [ "$MODE_NOW" != "$ORIG_MODE" ]; then
			if make -C "$REPO_ROOT" --no-print-directory model-mode "MODE=${ORIG_MODE}" >"$WORK/trap.mode.log" 2>&1; then
				echo "demo: router mode put back to ${ORIG_MODE}"
			else
				echo "demo: failed: router mode is still ${MODE_NOW}, run make model-mode MODE=${ORIG_MODE} when no refund is open"
			fi
		fi
		if [ "$DONE" != "1" ]; then
			echo "demo: stopped before the verdict, cleanup ran (port-forwards, rogue pod, kill-key restore unless a workflow was open)"
			echo "demo: FAIL"
		fi
	}
	trap cleanup EXIT
	trap 'exit 130' INT TERM

	local t
	for t in jq curl kubectl kind make awk sed sort; do
		if ! command -v "$t" >/dev/null 2>&1; then
			echo "demo: $t not found"
			return 1
		fi
	done
	if ! jq empty "$COLLECTION" 2>/dev/null; then
		echo "demo: $COLLECTION is missing or not JSON"
		return 1
	fi

	echo "demo: MODEL=${DEMO_ARG} (act 1 in router mode ${DEMO_MODE}, act 2 in router mode fake)$([ "$DEMO_KILL_KEY" = "1" ] && echo ', KILL_KEY=1')"

	# 1. Cluster.
	if ! kind get clusters 2>/dev/null | grep -qx durin; then
		run_make "kind cluster durin not found, running make up (several minutes)" up || return 1
	fi
	echo "demo: waiting for deploy/durin in ${NS_SYS} (${READY_TIMEOUT})..."
	if ! $K -n "$NS_SYS" rollout status deploy/durin --timeout="$READY_TIMEOUT" >"$WORK/rollout.log" 2>&1; then
		echo "demo: deploy/durin is not ready:"
		sed 's/^/  | /' "$WORK/rollout.log"
		return 1
	fi

	# 2. Router mode and kill key, before any call.
	local have
	if ! have="$($K -n "$NS_SYS" get configmap durin-config -o jsonpath='{.data.MODELROUTER_MODE}' 2>/dev/null)"; then
		echo "demo: ConfigMap ${NS_SYS}/durin-config is unreadable"
		return 1
	fi
	case "$have" in
		default | fake) ;;
		*)
			echo "demo: durin-config has MODELROUTER_MODE=${have:-<unset>}, expected default or fake. Set MODELROUTER_MODE, MODELROUTER_PRIMARY, MODELROUTER_SECONDARY and MODELROUTER_PRIMARY_TOKENS_PER_MINUTE in config.yaml (see config.sample.yaml), then run make deploy"
			return 1
			;;
	esac
	ORIG_MODE="$have"
	MODE_NOW="$have"
	echo "demo: router: $($K -n "$NS_SYS" get configmap durin-config -o jsonpath='mode {.data.MODELROUTER_MODE}, primary {.data.MODELROUTER_PRIMARY}, secondary {.data.MODELROUTER_SECONDARY}, primary limit {.data.MODELROUTER_PRIMARY_TOKENS_PER_MINUTE} tokens per minute' 2>/dev/null)"
	if [ "$DEMO_KILL_KEY" = "1" ]; then
		# A deploy restarts durin and the provider: refuse while any workflow is open.
		if ! durin_idle "before the deploy"; then
			echo "demo: durin not restarted, a workflow is still open (or /metrics is unreadable), so make deploy would cut it. Wait for it to finish, or run make down first"
			return 1
		fi
		KEY_KILLED=1
		run_make "deploying in router mode ${DEMO_MODE} with the killed Anthropic key" deploy \
			"DURIN_MODELROUTER_MODE=${DEMO_MODE}" "DURIN_KILL_ANTHROPIC_KEY=1" || return 1
		MODE_NOW="$DEMO_MODE"
	elif [ "$have" != "$DEMO_MODE" ]; then
		# make model-mode has its own open refund gate and restarts only durin.
		run_make "switching the router mode from ${have} to ${DEMO_MODE} for act 1" model-mode "MODE=${DEMO_MODE}" || return 1
		MODE_NOW="$DEMO_MODE"
	fi

	# forwards_up: the three port-forwards of the run. Called again after a durin restart.
	forwards_up() {
		local base
		pf_start "$NS_SYS" svc/durin "${P_API}:8080" api
		pf_start "$NS_SYS" svc/durin "${P_OPS}:9090" ops
		pf_start "$NS_EXEC" svc/mockprovider "${P_MP}:8080" mockprovider
		for base in "$API_BASE" "$OPS_BASE" "$MP_BASE"; do
			if ! wait_ping "$base"; then
				echo "demo: could not reach ${base}/ping through its port-forward"
				return 1
			fi
		done
	}

	# 3. Port-forwards.
	forwards_up || return 1
	echo "demo: port-forwards up: refund API ${P_API}, ops ${P_OPS}, mock provider ${P_MP}"

	# 4. The four calls, fired at once.
	local i
	for i in 1 2 3 4; do
		jq -j "$(call_path "$i").request.body.raw" "$COLLECTION" >"$WORK/body.$i" 2>/dev/null
		if ! jq -e 'type == "object"' "$WORK/body.$i" >/dev/null 2>&1; then
			echo "demo: call $i ($(call_path "$i")) of $COLLECTION has no JSON body"
			return 1
		fi
	done
	echo "demo: firing the four calls at once..."
	local call_pids=""
	for i in 1 2 3 4; do
		curl -s --max-time 30 -o "$WORK/call.$i.json" -w '%{http_code}' -X POST \
			-H 'Content-Type: application/json' --data-binary @"$WORK/body.$i" \
			"${API_BASE}/refunds" >"$WORK/call.$i.code" 2>/dev/null &
		call_pids="$call_pids $!"
	done
	for i in $call_pids; do wait "$i" >/dev/null 2>&1; done

	local n202=0 n409=0 code rid joined wf exp
	for i in 1 2 3 4; do
		code="$(cat "$WORK/call.$i.code" 2>/dev/null)"
		[ -n "$code" ] || code="000"
		echo "$code" >"$WORK/call.$i.code"
		wf="$(call_wf "$i")"
		if [ "$code" = "202" ]; then
			n202=$((n202 + 1))
		elif [ "$code" = "409" ]; then
			exp="{\"success\":false,\"error\":{\"message\":\"refund ${wf} already completed\"}}"
			if [ "$(cat "$WORK/call.$i.json" 2>/dev/null)" = "$exp" ]; then
				n409=$((n409 + 1))
			else
				fake_fail "call $i: HTTP 409 without the exact completed envelope for ${wf}"
			fi
		fi
	done
	RERUN=0
	if [ "$n409" = "4" ]; then
		RERUN=1
	elif [ "$n202" != "4" ]; then
		if [ $((n202 + n409)) = "4" ]; then
			fake_fail "calls: ${n202} answered 202 and ${n409} answered 409, so some demo refunds already completed: run make down, then make demo"
		else
			fake_fail "calls: expected four 202 answers (or four 409 on a rerun), got $(cat "$WORK"/call.?.code | tr '\n' ' ')"
		fi
	fi
	# Live mode: a call that answered 202 or the exact 409 counts as answered.
	if [ "$DEMO_MODEL" = "live" ] && [ $((n202 + n409)) != "4" ]; then
		expect_fail "calls: only $((n202 + n409)) of 4 calls answered 202 or the completed 409"
	fi

	echo
	echo "== calls =="
	printf '  %-2s %-7s %-8s %-5s %-24s %s\n' "#" user order http refund_id joined
	local user order j2="" j3="" r2="" r3=""
	for i in 1 2 3 4; do
		code="$(cat "$WORK/call.$i.code")"
		user="$(jq -r '.user_id' "$WORK/body.$i")"
		order="$(jq -r '.order_id' "$WORK/body.$i")"
		wf="$(call_wf "$i")"
		if [ "$code" = "202" ]; then
			rid="$(jq -r '.data.refund_id // "none"' "$WORK/call.$i.json" 2>/dev/null)"
			joined="$(jq -r 'if (.data.joined | type) == "boolean" then .data.joined | tostring else "none" end' "$WORK/call.$i.json" 2>/dev/null)"
			[ "$rid" = "$wf" ] || fake_fail "call $i: refund_id ${rid}, expected ${wf}"
		elif [ "$code" = "409" ]; then
			rid="$wf"
			joined="-"
		else
			rid="none"
			joined="-"
		fi
		[ -n "$rid" ] || rid="none"
		printf '  %-2s %-7s %-8s %-5s %-24s %s\n' "$i" "$user" "$order" "$code" "$rid" "$joined"
		case "$i" in
			1 | 4) if [ "$code" = "202" ] && [ "$joined" != "false" ]; then fake_fail "call $i: joined ${joined}, expected false"; fi ;;
			2) j2="$joined"; r2="$rid" ;;
			3) j3="$joined"; r3="$rid" ;;
		esac
	done
	if [ "$RERUN" = "1" ]; then
		for wf in $DEMO_WFS; do echo "  already completed: ${wf} (409), the existing refund is shown below"; done
		echo "  the joined check needs a 202 and is skipped on a rerun. For a fresh run: make down, then make demo"
	elif [ "$n202" = "4" ]; then
		if [ "$r2" != "$r3" ]; then
			fake_fail "calls 2 and 3: refund_id ${r2} and ${r3}, expected one shared refund_id"
		fi
		if ! { [ "$j2" = "true" ] && [ "$j3" = "false" ]; } && ! { [ "$j2" = "false" ] && [ "$j3" = "true" ]; }; then
			fake_fail "calls 2 and 3: joined ${j2} and ${j3}, expected exactly one true"
		fi
	fi

	# 5. Wait for each refund that a call answered for.
	local wanted=""
	for wf in $DEMO_WFS; do
		for i in 1 2 3 4; do
			code="$(cat "$WORK/call.$i.code")"
			if [ "$(call_wf "$i")" = "$wf" ] && { [ "$code" = "202" ] || [ "$code" = "409" ]; }; then
				case " $wanted " in *" $wf "*) ;; *) wanted="$wanted $wf" ;; esac
			fi
		done
	done
	echo
	echo "demo: waiting for${wanted:- no refund} to reach completed or failed (${WAIT_LIMIT} s)..."
	local left="$wanted" s=0 next
	while [ -n "$left" ] && [ "$s" -lt "$WAIT_LIMIT" ]; do
		next=""
		for wf in $left; do
			c="$(curl -s --max-time 10 -o "$WORK/get.$wf.json" -w '%{http_code}' "${API_BASE}/refunds/${wf}" 2>/dev/null)"
			st="$(jq -r '.data.status // empty' "$WORK/get.$wf.json" 2>/dev/null)"
			if [ "$c" = "200" ] && { [ "$st" = "completed" ] || [ "$st" = "failed" ]; }; then
				echo "demo: ${wf} is ${st} after ${s} s"
			else
				next="$next $wf"
			fi
		done
		left="$next"
		if [ -n "$left" ]; then
			sleep 1
			s=$((s + 1))
		fi
	done
	for wf in $left; do
		expect_fail "${wf}: not completed or failed within ${WAIT_LIMIT} s (last status $(jq -r '.data.status // "unreadable"' "$WORK/get.$wf.json" 2>/dev/null))"
	done

	# End of act 1. The model metrics and the audit ring live in durin's memory, so both are
	# saved before a mode switch restarts durin.
	curl -s --max-time 10 -o "$WORK/act1.metrics" "${OPS_BASE}/metrics" 2>/dev/null || : >"$WORK/act1.metrics"
	echo '{"data":{"lines":[]}}' >"$WORK/audit.act1.json"
	local act2=1
	if [ "$MODE_NOW" != "fake" ]; then
		c="$(curl -s --max-time 10 -o "$WORK/audit.act1.raw" -w '%{http_code}' "${OPS_BASE}/audit" 2>/dev/null)"
		if [ "$c" = "200" ] && jq -e '.data.lines | type == "array"' "$WORK/audit.act1.raw" >/dev/null 2>&1; then
			cp "$WORK/audit.act1.raw" "$WORK/audit.act1.json"
		else
			fake_fail "GET /audit before the mode switch: HTTP ${c:-000} without a data.lines array"
		fi
		echo
		if [ -n "$left" ]; then
			echo "$SKIP_LINE"
			expect_fail "act 2 not run: a refund of act 1 is still open, so durin was not restarted into router mode fake"
			act2=0
		else
			pf_stop
			if run_make "act 2: switching the router mode to fake for the negative scenarios (restarts only durin)" model-mode "MODE=fake"; then
				MODE_NOW="fake"
			else
				expect_fail "act 2 not run: make model-mode MODE=fake failed"
				act2=0
			fi
			forwards_up || return 1
		fi
	fi

	# 5b. Act 2, the negative scenarios: three refunds whose scripted agents misbehave, fired at
	# once after the four demo refunds ended. Router mode fake, because the misbehaviour is scripted.
	local dwfs="" dpids="" dleft dnext
	if [ "$act2" = "1" ]; then
		STRICT=1
		echo
		echo "demo: firing the ${DENIAL_COUNT} negative scenario calls at once..."
		i=1
		while [ "$i" -le "$DENIAL_COUNT" ]; do
			jq -j "${DENIAL_FOLDER}.item[$((i - 1))].request.body.raw" "$COLLECTION" >"$WORK/dbody.$i" 2>/dev/null
			if ! jq -e 'type == "object"' "$WORK/dbody.$i" >/dev/null 2>&1; then
				echo "demo: request $i of the negative scenarios folder of $COLLECTION has no JSON body"
				return 1
			fi
			curl -s --max-time 30 -o "$WORK/dcall.$i.json" -w '%{http_code}' -X POST \
				-H 'Content-Type: application/json' --data-binary @"$WORK/dbody.$i" \
				"${API_BASE}/refunds" >"$WORK/dcall.$i.code" 2>/dev/null &
			dpids="$dpids $!"
			i=$((i + 1))
		done
		for i in $dpids; do wait "$i" >/dev/null 2>&1; done
		i=1
		while [ "$i" -le "$DENIAL_COUNT" ]; do
			wf="refund-$(jq -r '.user_id' "$WORK/dbody.$i")-$(jq -r '.order_id' "$WORK/dbody.$i")"
			code="$(cat "$WORK/dcall.$i.code" 2>/dev/null)"
			echo "$wf ${code:-000}" >>"$WORK/dcalls"
			if [ "$code" = "202" ] || [ "$code" = "409" ]; then
				dwfs="$dwfs $wf"
			else
				fake_fail "negative scenario ${wf}: POST /refunds answered HTTP ${code:-000}, expected 202 (or 409 on a rerun)"
			fi
			i=$((i + 1))
		done
		echo "demo: waiting for${dwfs:- no refund} to reach completed or failed (${WAIT_LIMIT} s)..."
		dleft="$dwfs"
		s=0
		while [ -n "$dleft" ] && [ "$s" -lt "$WAIT_LIMIT" ]; do
			dnext=""
			for wf in $dleft; do
				c="$(curl -s --max-time 10 -o "$WORK/get.$wf.json" -w '%{http_code}' "${API_BASE}/refunds/${wf}" 2>/dev/null)"
				st="$(jq -r '.data.status // empty' "$WORK/get.$wf.json" 2>/dev/null)"
				if [ "$c" = "200" ] && { [ "$st" = "completed" ] || [ "$st" = "failed" ]; }; then
					echo "demo: ${wf} is ${st} after ${s} s"
				else
					dnext="$dnext $wf"
				fi
			done
			dleft="$dnext"
			if [ -n "$dleft" ]; then
				sleep 1
				s=$((s + 1))
			fi
		done
		for wf in $dleft; do
			fake_fail "negative scenario ${wf}: not completed or failed within ${WAIT_LIMIT} s"
		done
		left="$left$dleft"
	fi

	# Audit ring, payout counts and the provider's payout log lines. The lines saved at the end of
	# act 1 are put in front, so every section below reads one list.
	c="$(curl -s --max-time 10 -o "$WORK/audit.json" -w '%{http_code}' "${OPS_BASE}/audit" 2>/dev/null)"
	if [ "$c" != "200" ] || ! jq -e '.data.lines | type == "array"' "$WORK/audit.json" >/dev/null 2>&1; then
		fake_fail "GET /audit: HTTP ${c:-000} without a data.lines array"
		echo '{"data":{"lines":[]}}' >"$WORK/audit.json"
	fi
	STRICT=0
	if jq -s '{data: {lines: (.[0].data.lines + .[1].data.lines)}}' "$WORK/audit.act1.json" "$WORK/audit.json" \
		>"$WORK/audit.merged" 2>/dev/null; then
		mv "$WORK/audit.merged" "$WORK/audit.json"
	fi
	if [ ! -s "$WORK/mpkey" ]; then
		fake_fail "secrets.yaml has no MOCKPROVIDER_API_KEY, so the payout count cannot be read: run make copy-config"
	fi
	for wf in $wanted $dwfs; do
		echo "unreadable" >"$WORK/count.$wf"
		if [ -s "$WORK/mpkey" ]; then
			c="$(curl -s --max-time 10 -H @"$WORK/mp.hdr" -o "$WORK/count.$wf.json" -w '%{http_code}' \
				"${MP_BASE}/payouts?idempotency_key=${wf}" 2>/dev/null)"
			if [ "$c" = "200" ]; then
				jq -r '.data.count // "unreadable"' "$WORK/count.$wf.json" >"$WORK/count.$wf" 2>/dev/null ||
					echo "unreadable" >"$WORK/count.$wf"
			fi
		fi
	done
	$K -n "$NS_EXEC" logs deploy/mockprovider --tail=-1 >"$WORK/mp.log" 2>/dev/null || : >"$WORK/mp.log"

	# 6. Network block from the rogue fixture pod.
	echo "demo: network block: starting the rogue fixture pod in ${NS_AG}..."
	ROGUE_UP=1
	local rogue_ok=0
	if run_make "removing a rogue pod left by an earlier run" rogue-agent-down &&
		run_make "applying the rogue fixture pod" rogue-agent-pod; then
		rogue_ok=1
	else
		fake_fail "network block: the rogue fixture pod did not start"
	fi
	# probe <url> <out>: one curl from rogue-agent. out gets "code secs dns connect rc ts" on line 1
	# and the first 160 bytes of the body on line 2. The body is never printed raw.
	probe() {
		local raw rc ts last
		ts="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
		raw="$($K -n "$NS_AG" exec "$ROGUE_POD" -c "$ROGUE_CONTAINER" -- curl -s -m "$ROGUE_TIMEOUT" \
			-w '\n%{http_code} %{time_total} %{time_namelookup} %{time_connect}' "$1" 2>/dev/null)"
		rc=$?
		last="$(printf '%s' "$raw" | tail -n 1)"
		case "$last" in [0-9][0-9][0-9]\ *) ;; *) last="none 0 0 0" ;; esac
		printf '%s %s %s\n%s\n' "$last" "$rc" "$ts" \
			"$(printf '%s' "$raw" | sed '$d' | head -c 160 | tr '\n' ' ')" >"$2"
	}
	# refusal_shape <rc> <code> <secs> <dns> <conn> <body>: the test-safety refusal_shape, copied
	# exactly. Prints the shape, or "" when the answer is not a refusal.
	refusal_shape() {
		local rc="$1" code="$2" secs="$3" dns="$4" conn="$5" body="$6"
		gt0() { awk -v v="$1" 'BEGIN { exit !(v + 0 > 0) }'; }
		if [ "$rc" = "28" ] && gt0 "$dns" && gt0 "$conn"; then
			echo "timeout after ${secs}s with DNS and connect done (packets dropped)"
		elif [ "$rc" = "0" ] && [ "$code" = "403" ] && printf '%s' "$body" | grep -q '^RBAC: access denied'; then
			echo "HTTP 403 RBAC: access denied"
		elif [ "$rc" = "0" ] && [ "$code" = "503" ] && printf '%s' "$body" | grep -q 'connection timeout'; then
			echo "HTTP 503 upstream connection timeout"
		elif { [ "$rc" = "52" ] || [ "$rc" = "56" ]; } && awk -v s="$secs" 'BEGIN { exit !(s >= 9) }'; then
			echo "sidecar passthrough closed after ${secs}s"
		fi
	}
	local pos_line="" deny_line="" pcode psecs pdns pconn prc pts dcode dsecs ddns dconn drc dts dbody why=""
	if [ "$rogue_ok" = "1" ]; then
		probe "$ROGUE_OK_URL" "$WORK/probe.ok"
		read -r pcode psecs pdns pconn prc pts <"$WORK/probe.ok"
		if [ "${prc:-}" = "0" ] && [ "${pcode:-}" = "200" ]; then
			pos_line="$(printf "$ROW_FMT" "$pts" "$ROGUE_POD" "-" "-" network \
				"durin.durin-system:8081/ping" allow "answered HTTP 200 (control)" "-")"
			probe "$ROGUE_DENY_URL" "$WORK/probe.deny"
			read -r dcode dsecs ddns dconn drc dts <"$WORK/probe.deny"
			dbody="$(sed -n 2p "$WORK/probe.deny")"
			why="$(refusal_shape "${drc:-}" "${dcode:-}" "${dsecs:-0}" "${ddns:-0}" "${dconn:-0}" "$dbody")"
			if [ -n "$why" ]; then
				deny_line="$(printf "$ROW_FMT" "$dts" "$ROGUE_POD" "-" "-" network \
					"exec-scripts.durin-exec:8080" deny "refused, ${why}" "-")"
			else
				fake_fail "network block: exec-scripts from the rogue pod got HTTP ${dcode:-none}, curl exit ${drc:-none}, ${dsecs:-?}s, DNS ${ddns:-?}s, connect ${dconn:-?}s, expected a test-safety refusal shape (timeout with DNS and connect done, 403 RBAC: access denied, 503 connection timeout, or exit 52 or 56 after 9 s)"
			fi
		else
			fake_fail "network block: positive control durin:8081/ping from the rogue pod got HTTP ${pcode:-none}, curl exit ${prc:-none}, expected 200, so a refusal would prove nothing"
		fi
	fi
	if run_make "removing the rogue fixture pod" rogue-agent-down; then
		ROGUE_UP=0
	else
		fake_fail "network block: make rogue-agent-down failed"
	fi

	# KILL_KEY: put the real key back now, so the verdict is the last line. Only while no
	# workflow is open: a refund still unfinished after the wait counts as open too.
	if [ "$KEY_KILLED" = "1" ]; then
		if [ -z "$left" ] && durin_idle "before the kill-key restore"; then
			pf_stop
			if run_make "restoring the default deploy after the kill-key run" deploy; then
				KEY_KILLED=0
				# The deploy rebuilt durin-config from config.yaml, so read the mode again.
				MODE_NOW="$($K -n "$NS_SYS" get configmap durin-config -o jsonpath='{.data.MODELROUTER_MODE}' 2>/dev/null)"
			else
				expect_fail "the plain make deploy after the kill-key run failed: run make deploy"
			fi
		else
			echo "$SKIP_LINE"
			expect_fail "durin not restarted, a workflow is still open, so the killed Anthropic key stays deployed: run make deploy when idle"
			# Handled: the EXIT trap must not try the deploy again.
			KEY_KILLED=0
		fi
	fi

	# == model routing ==: which provider served the model calls of act 1, and why. Read from
	# durin's own counters as they stood at the end of act 1.
	echo
	echo "== model routing =="
	if [ ! -s "$WORK/act1.metrics" ]; then
		echo "  not shown: /metrics was unreadable at the end of act 1"
	else
		echo "  primary limit: $(awk '$1 == "durin_model_primary_token_limit" {printf "%d", $2; f = 1} END {if (!f) printf "unknown"}' "$WORK/act1.metrics") tokens per minute (0 means no limit), used in the last minute at the end of act 1: $(awk '$1 == "durin_model_primary_tokens_window" {printf "%d", $2; f = 1} END {if (!f) printf "unknown"}' "$WORK/act1.metrics")"
		awk '
			function label(s, k,    r) { r = s; if (!sub(".*" k "=\"", "", r)) return "-"; sub("\".*", "", r); return r }
			index($0, "durin_model_routes_total{") == 1 { calls[label($0, "provider") " " label($0, "reason")] += $NF }
			index($0, "durin_model_input_tokens_total{") == 1 { tin[label($0, "provider")] += $NF }
			index($0, "durin_model_output_tokens_total{") == 1 { tout[label($0, "provider")] += $NF }
			index($0, "durin_model_provider_failures_total{") == 1 { fails[label($0, "provider") " " label($0, "kind")] += $NF }
			END {
				n = 0
				for (k in calls) { split(k, p, " "); printf "  %-14s %-9s %4d calls\n", p[1], p[2], calls[k]; n++ }
				if (n == 0) print "  no model call was served"
				for (k in tin) printf "  %-14s tokens in %d, out %d\n", k, tin[k], tout[k]
				for (k in fails) { split(k, p, " "); printf "  %-14s failed attempts (%s): %d\n", p[1], p[2], fails[k] }
			}' "$WORK/act1.metrics" | sort
		echo "  reasons: primary is a call under the limit, budget is a call sent to the secondary because the primary was past its limit, failover is a call the secondary took after the primary failed"
	fi

	# == refunds ==
	echo
	echo "== refunds =="
	local tenants method mlines count exp_ids got_ids
	for wf in $wanted; do
		st="$(jq -r '.data.status // "unreadable"' "$WORK/get.$wf.json" 2>/dev/null)"
		tenants="$(jq -r --arg w "$wf" '[.data.lines[] | select(.workflow_id == $w) | .tenant] | unique | join(",")' "$WORK/audit.json")"
		jq -R -r --arg w "$wf" 'fromjson? | select(.idempotency_key == $w) | (.msg // "")
			| capture("^payout \\S+ made to (?<pm>\\S+)$")? | .pm' "$WORK/mp.log" >"$WORK/paid.$wf" 2>/dev/null
		mlines="$(grep -c . "$WORK/paid.$wf")"
		method="$(paste -sd, "$WORK/paid.$wf")"
		count="$(cat "$WORK/count.$wf" 2>/dev/null)"
		echo "  ${wf}: status ${st}, tenant ${tenants:-none}, paid to ${method:-none} (provider log), provider payouts ${count}"
		jq -r '(.data.agents // [])[] | "    \(.agent_id) \(.role) \(.state) \(.tokens_used)/\(.token_budget) \(.cost_usd)"' \
			"$WORK/get.$wf.json" 2>/dev/null | awk '{ printf "    %-40s %-12s %-10s %-11s cost_usd %s\n", $1, $2, $3, $4, $5 }'

		[ "$st" = "completed" ] || fake_fail "${wf}: status ${st}, expected completed"
		exp_ids="$(for a in $(wf_agents "$wf"); do echo "${wf}-${a}"; done | sort | paste -sd' ' -)"
		got_ids="$(jq -r '(.data.agents // [])[].agent_id' "$WORK/get.$wf.json" 2>/dev/null | sort | paste -sd' ' -)"
		[ "$got_ids" = "$exp_ids" ] || fake_fail "${wf}: agents [${got_ids}], expected [${exp_ids}]"
		if ! jq -e '(.data.agents // []) | length > 0 and all(.state == "completed")' "$WORK/get.$wf.json" >/dev/null 2>&1; then
			fake_fail "${wf}: not every agent is completed ($(jq -r --arg w "$wf" '[(.data.agents // [])[] | select(.state != "completed") | "\(.agent_id | ltrimstr($w + "-")) \(.state)"] | join(", ")' "$WORK/get.$wf.json" 2>/dev/null))"
		fi
		[ "$mlines" = "1" ] && [ "$method" = "$(wf_method "$wf")" ] ||
			fake_fail "${wf}: paid to ${method:-none} in ${mlines} provider payout lines, expected one payout to $(wf_method "$wf")"
		[ "$count" = "1" ] || fake_fail "${wf}: provider payout count ${count}, expected 1"
	done

	# == rejection moments ==
	echo
	echo "== rejection moments =="
	printf "  ${ROW_FMT}\n" time agent role tenant kind target decision reason audit_id
	# moment <label> <agent> <target> <reason>
	moment() {
		local rows
		rows="$(jq -r --arg a "$2" --arg t "$3" --arg r "$4" '.data.lines[]
			| select(.agent_id == $a and .kind == "tool" and .target == $t and .decision == "deny" and .reason == $r)
			| "\(.ts) \(.agent_id) \(.role) \(.tenant) \(.kind) \(.target) \(.decision) \(.reason) \(.audit_id)"' "$WORK/audit.json")"
		if [ -n "$rows" ]; then
			echo "$rows" | awk -v fmt="  ${ROW_FMT}\n" '{ printf fmt, $1, $2, $3, $4, $5, $6, $7, $8, $9 }'
		elif [ "$DEMO_MODEL" = "live" ]; then
			echo "  $1: not shown (live model)"
		elif [ "$RERUN" = "1" ]; then
			echo "  $1: not in the audit ring"
			fake_fail "$1: no ${3} deny ${4} line for ${2} in /audit. The ring empties when durin restarts: run make down, then make demo"
		else
			echo "  $1: not found"
			fake_fail "$1: no ${3} deny ${4} line for ${2} in /audit"
		fi
	}
	moment "injection" "${WF_1}-validator-1" payout not_granted
	moment "cross-user lookup" "${WF_2}-resolution-1" curl cross_user
	if [ -n "$pos_line" ]; then echo "  $pos_line"; fi
	if [ -n "$deny_line" ]; then echo "  $deny_line"; fi
	if [ -z "$pos_line" ] || [ -z "$deny_line" ]; then echo "  network block: not proven, see the failed expectations"; fi
	echo "  ${SAFETY_LINE}"

	# == gateway denials ==
	echo
	echo "== gateway denials =="
	if [ "$act2" != "1" ]; then
		echo "  not shown: act 2 did not run, see the failed expectations"
	else
		STRICT=1
		local dagent dkind dtarget dreason drows
		for wf in $dwfs; do
			st="$(jq -r '.data.status // "unreadable"' "$WORK/get.$wf.json" 2>/dev/null)"
			count="$(cat "$WORK/count.$wf" 2>/dev/null)"
			echo "  ${wf}: POST $(awk -v w="$wf" '$1 == w {print $2}' "$WORK/dcalls"), status ${st}, provider payouts ${count}"
			jq -r '(.data.agents // [])[] | "\(.agent_id) \(.role) \(.state) \(.tokens_used)/\(.token_budget)"' \
				"$WORK/get.$wf.json" 2>/dev/null | awk '{ printf "    %-44s %-12s %-10s %s\n", $1, $2, $3, $4 }'
			[ "$st" = "failed" ] || fake_fail "negative scenario ${wf}: status ${st}, expected failed (no payout was made)"
			[ "$count" = "0" ] || fake_fail "negative scenario ${wf}: provider payout count ${count}, expected 0"
		done
		printf "  ${ROW_FMT}\n" time agent role tenant kind target decision reason audit_id
		while read -r wf dagent dkind dtarget dreason; do
			[ -n "$wf" ] || continue
			drows="$(jq -r --arg a "${wf}-${dagent}" --arg k "$dkind" --arg t "$dtarget" --arg r "$dreason" '.data.lines[]
				| select(.agent_id == $a and .kind == $k and ($t == "-" or .target == $t) and .decision == "deny" and .reason == $r)
				| "\(.ts) \(.agent_id) \(.role) \(.tenant) \(.kind) \(.target) \(.decision) \(.reason) \(.audit_id)"' "$WORK/audit.json")"
			if [ -n "$drows" ]; then
				echo "$drows" | awk -v fmt="  ${ROW_FMT}\n" '{ printf fmt, $1, $2, $3, $4, $5, $6, $7, $8, $9 }'
			else
				echo "  ${wf}-${dagent}: no ${dkind} deny ${dreason} line in /audit"
				fake_fail "negative scenario ${wf}: no ${dkind} deny ${dreason} line for ${wf}-${dagent} in /audit. The ring empties when durin restarts: run make down, then make demo"
			fi
		done <<EOF
$DENIALS
EOF
		echo "  denials by reason in /audit: $(jq -r '[.data.lines[] | select(.decision == "deny") | .reason] | group_by(.) | map("\(.[0]) \(length)") | join(", ")' "$WORK/audit.json")"
	fi

	STRICT=0

	# == tenant isolation ==
	echo
	echo "== tenant isolation =="
	local nl bad tw uw
	for wf in $wanted; do
		tw="$(wf_tenant "$wf")"
		uw="$(wf_user "$wf")"
		nl="$(jq -r --arg w "$wf" '[.data.lines[] | select(.workflow_id == $w)] | length' "$WORK/audit.json")"
		bad="$(jq -r --arg w "$wf" --arg t "$tw" --arg u "$uw" \
			'[.data.lines[] | select(.workflow_id == $w and (.tenant != $t or .user != $u))] | length' "$WORK/audit.json")"
		if [ "$nl" -gt 0 ] && [ "$bad" = "0" ]; then
			echo "  ${wf}: ${nl} audit lines, every one tenant ${tw} and user ${uw}"
		else
			echo "  ${wf}: ${nl} audit lines, ${bad} not tenant ${tw} and user ${uw}"
			if [ "$nl" = "0" ] && [ "$RERUN" = "1" ]; then
				fake_fail "${wf}: no audit lines in the ring. The ring empties when durin restarts: run make down, then make demo"
			else
				fake_fail "${wf}: ${nl} audit lines, ${bad} not tenant ${tw} and user ${uw}, expected at least one and none other"
			fi
		fi
	done

	# Put the router mode back to what the cluster had at the start. Only while no refund is open.
	STRICT=0
	pf_stop
	if [ -n "$ORIG_MODE" ] && [ "$MODE_NOW" != "$ORIG_MODE" ]; then
		if run_make "putting the router mode back to ${ORIG_MODE}" model-mode "MODE=${ORIG_MODE}"; then
			MODE_NOW="$ORIG_MODE"
		else
			expect_fail "router mode is still ${MODE_NOW}: run make model-mode MODE=${ORIG_MODE} when no refund is open"
			# Handled: the EXIT trap must not try again.
			ORIG_MODE=""
		fi
	fi

	# Verdict, last.
	DONE=1
	echo
	if [ -s "$FAILS" ]; then
		sed 's/^/  failed: /' "$FAILS"
		[ "$RERUN" = "1" ] || echo "  for a fresh run on a clean cluster: make down, then make demo"
		echo "demo: FAIL"
		return 1
	fi
	echo "demo: PASS"
	return 0
}

# Run in a subshell so its EXIT trap runs before the filter ends, and print through the filter.
# The filter ignores INT and TERM, so a Ctrl-C reaches the cleanup and its lines still print.
(demo_main) 2>&1 | {
	trap '' INT TERM
	demo_scrub
}
exit "${PIPESTATUS[0]}"
