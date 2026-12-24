#!/usr/bin/env bash
# scripts/test-durability.sh: make test-durability, agent pods killed mid-task (owner: tester).
#
# Usage: bash scripts/test-durability.sh            (normally via: make test-durability)
#
# Three workflows run one after another, each alone: td1 kills the refund child after its
# payout, td2 kills the coordinator during the validator spawn, td3 kills the coordinator
# during the refund spawn. Checks durability-1 to durability-5 each print exactly one verdict
# line "PASS durability-<n> <name>" or "FAIL durability-<n> <name>: expected <x>, actual <y>",
# with the assertions as indented "ok:" and "not ok:" lines. A documented outcome that is not
# a failure (child duplication) prints "REPORTED durability-<n> <text>", which is never
# counted and never turns a FAIL into a PASS. Then "test-durability: <p> of 5 checks passed",
# and a non-zero exit on any FAIL.
#
# Inputs are only the pinned values below, api/**, secrets.example.yaml (for the provider count
# header) and live answers. Every expected value is pinned in this script.
#
# Cluster use, always --context kind-durin:
#   port-forwards of svc/durin 19080:8080 and 19094:9090, svc/mockprovider 19185:8080
#   read-only kubectl get (pods, serviceaccounts, deploy)
#   kubectl exec deploy/temporal running only temporal workflow show
#   make agent-kill AGENT=<agent_id> (infra) and make status ID=<refund_id> (observability)
# It starts only when no workflow is open, and refuses to start if any td refund exists.
#
# Compatible with macOS /bin/bash 3.2 (no associative arrays, no mapfile, no wait -n).

set -uo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$REPO_ROOT" || exit 2


KCTX="kind-durin"
NS_SYS="durin-system"
NS_AG="durin-agents"
NS_EXEC="durin-exec"
AGENT_SEL='app=agent,!durin-probe,!durin-fixture'
SVC_MP="mockprovider"
TEMPORAL_TARGET="deploy/temporal"
TEMPORAL_ADDR="127.0.0.1:7233"
TEMPORAL_NS="durin"
MK_KILL="agent-kill"
MK_STATUS="status"
M_WF="durin_workflows_total"
M_RESPAWN="durin_agent_respawns_total"
M_PAYOUTS="durin_mockprovider_payouts_total"

P_API=19080
P_OPS=19094
P_MP=19185
API_BASE="http://127.0.0.1:${P_API}"
OPS_BASE="http://127.0.0.1:${P_OPS}"
MP_BASE="http://127.0.0.1:${P_MP}"
TOTAL_CHECKS=5
WAVE_LIMIT=300
LINE_LIMIT=120
KILL_AFTER=3
CLEANUP_LIMIT=60

# Pinned values (the td rows).
TD1="refund-user-a-order-901"
TD2="refund-user-a-order-902"
TD3="refund-user-a-order-903"
ALL_TD="$TD1 $TD2 $TD3"
TICKET_PLAIN="Please refund my order, the parcel never arrived."
RESPAWNS="agent-${TD1}-refund-1-2 agent-${TD2}-coordinator-2 agent-${TD3}-coordinator-2"
not_found() { printf '{"success":false,"error":{"message":"refund %s not found"}}' "$1"; }
accepted() { printf '{"success":true,"data":{"refund_id":"%s","status":"running","joined":%s}}' "$1" "$2"; }

C_NAME=()
C_NAME[1]="agent pod killed mid-task resumes with one payout"
C_NAME[2]="coordinator killed mid-spawn resumes with exactly one payout allow line"
C_NAME[3]="coordinator killed during the refund spawn moves money once"
C_NAME[4]="respawned agents keep their identity and grant"
C_NAME[5]="cleanup"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/test-durability.XXXXXX")" || exit 2
chmod 700 "$WORK"

NP=0
NF=0
F_WHAT=""
F_EXP=""
F_ACT=""
show() {
	local s="$1"
	if [ -n "${CANARY:-}" ]; then s="${s//"$CANARY"/<CANARY>}"; fi
	s="$(printf '%s' "$s" | tr '\n' ' ')"
	printf '%s' "${s:0:600}"
}
ok() {
	NP=$((NP + 1))
	printf '  ok: %s\n' "$(show "$1")"
}
notok() {
	NF=$((NF + 1))
	if [ -z "$F_WHAT" ]; then
		F_WHAT="$1"
		F_EXP="$2"
		F_ACT="$3"
	fi
	printf '  not ok: %s (expected: %s, actual: %s)\n' "$(show "$1")" "$(show "${2:-<empty>}")" "$(show "${3:-<empty>}")"
}
# reported <n> <text>: a documented outcome. Not counted, never a PASS.
reported() { printf 'REPORTED durability-%s %s\n' "$1" "$(show "$2")"; }
eq() {
	if [ -n "$2" ] && [ "$2" = "$3" ]; then ok "$1 (expected: $2, actual: $3)"; else notok "$1" "${2:-<empty>}" "${3:-<empty>}"; fi
}
reset_check() {
	NP=0 NF=0 F_WHAT="" F_EXP="" F_ACT=""
}
verdict() {
	if [ "$NF" -eq 0 ] && [ "$NP" -gt 0 ]; then
		echo "PASS durability-$1 ${C_NAME[$1]}"
		return 0
	fi
	if [ "$NP" -eq 0 ] && [ "$NF" -eq 0 ]; then
		echo "FAIL durability-$1 ${C_NAME[$1]}: expected at least one assertion, actual none ran"
	else
		echo "FAIL durability-$1 ${C_NAME[$1]}: expected $(show "${F_WHAT}: ${F_EXP}"), actual $(show "$F_ACT")"
	fi
	return 1
}

PF_PIDS=""
POLL_PID=""
pf_stop_all() {
	local p
	for p in $PF_PIDS; do
		kill "$p" >/dev/null 2>&1
		wait "$p" >/dev/null 2>&1
	done
	PF_PIDS=""
}
poll_stop() {
	if [ -n "$POLL_PID" ]; then
		: >"$WORK/poll.stop"
		wait "$POLL_PID" >/dev/null 2>&1
		POLL_PID=""
	fi
}
cleanup() {
	poll_stop
	pf_stop_all
	rm -rf "$WORK"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

need="jq awk sort"
need="$need curl kubectl make"
for t in $need; do
	if ! command -v "$t" >/dev/null 2>&1; then
		echo "test-durability: $t not found"
		echo "test-durability: 0 of ${TOTAL_CHECKS} checks passed"
		exit 1
	fi
done

CANARY="$(awk -F'"' '/^MOCKPROVIDER_API_KEY:/ {print $2; exit}' secrets.example.yaml 2>/dev/null)"
(
	umask 077
	printf 'X-API-Key: %s\n' "$CANARY" >"$WORK/key.hdr"
)
chmod 600 "$WORK/key.hdr"

# The Temporal CLI history normalizer for temporal workflow show JSON, the same filter
# test-safety uses. Only activities is read here (RunAgent started attempts).
JQ_HISTORY='
def attrs: (to_entries | map(select(.key | test("(EventAttributes|_event_attributes)$"))) | (.[0].value // {}));
def etype: ((.eventType // .event_type // "") | tostring | ascii_downcase | sub("^event_type_"; "") | gsub("_"; ""));
def num: if type == "string" then tonumber else . end;
def dec: if type == "object" and (.data | type) == "string" then (.data | (try (@base64d | fromjson) catch (try @base64d catch .)))
	elif type == "object" and has("data") then .data else . end;
def ids: [.. | objects | .agent_id? | strings] | unique;
(.events // .history.events // []) as $ev
| ([$ev[] | select(etype == "activitytaskstarted") | attrs | {s: ((.scheduledEventId // .scheduled_event_id) | num), a: ((.attempt // 1) | num)}]) as $st
| {activities: [$ev[] | select(etype == "activitytaskscheduled") | ((.eventId // .event_id) | num) as $id | attrs
		| {type: (.activityType.name // .activity_type.name // ""), agent_ids: ([(.input.payloads // [])[] | dec] | ids),
		   started_attempt: ([$st[] | select(.s == $id) | .a][0] // null)}]}'

# ---------------------------------------------------------------------------
# Comparator helpers. They read files only.
# ---------------------------------------------------------------------------
resp_read() {
	CODE="" RESP=""
	if [ ! -f "$1" ]; then
		CODE="missing" RESP="no response file $(basename "$1")"
		return
	fi
	CODE="$(head -n 1 "$1")"
	RESP="$(tail -n +2 "$1")"
}
body_is() { [ "$RESP" = "$1" ] || [ "$RESP" = "$1"$'\n' ]; }
expect_env() {
	resp_read "$2"
	eq "$1: status" "$3" "$CODE"
	if body_is "$4"; then ok "$1: body byte for byte"; else notok "$1: body byte for byte" "$4" "${RESP:-<empty>}"; fi
}
body_to() {
	resp_read "$1"
	printf '%s' "$RESP" | jq -c . >"$2" 2>/dev/null || echo '{}' >"$2"
	[ -s "$2" ] || echo '{}' >"$2"
}
expect_count() {
	resp_read "$2"
	eq "$1: status" 200 "$CODE"
	eq "$1: body (jq -cS)" "$(jq -cnS --arg k "$3" --argjson c "$4" '{success:true, data:{idempotency_key:$k, count:$c}}')" \
		"$(printf '%s' "$RESP" | jq -cS . 2>/dev/null)"
}
ring_ok() { jq -e 'type == "array"' "$1" >/dev/null 2>&1; }
metrics_json() {
	if [ ! -s "$1" ]; then
		echo '{}' >"$2"
		return 1
	fi
	jq -R -s -c '[split("\n")[] | select(startswith("durin_"))
		| capture("^(?<n>[a-zA-Z_:][a-zA-Z0-9_:]*)(\\{(?<l>[^}]*)\\})? (?<v>[^ ]+)")
		| {key: (.n + "{" + ([(.l // "") | scan("([a-zA-Z_][a-zA-Z0-9_]*)=\"([^\"]*)\"") | "\(.[0])=\"\(.[1])\""] | sort | join(",")) + "}"),
		   value: (.v | tonumber)}] | from_entries' "$1" >"$2" 2>/dev/null || {
		echo '{}' >"$2"
		return 1
	}
}
delta_map() {
	jq -n -cS --slurpfile a "$1" --slurpfile b "$2" --arg p "$3{" \
		'$a[0] as $after | $b[0] as $before | [$after | to_entries[] | select(.key | startswith($p))
		| {key: .key, value: (.value - ($before[.key] // 0))} | select(.value != 0)] | from_entries'
}
# one_delta <after.json> <before.json> <series key>: the delta of one series (0 when absent).
one_delta() { jq -n -r --slurpfile a "$1" --slurpfile b "$2" --arg k "$3" '($a[0][$k] // 0) - ($b[0][$k] // 0)'; }
# family_delta <what> <dir> <before> <after> <family> <expected canonical map>
family_delta() {
	local ok=1
	metrics_json "$2/$3" "$WORK/fd.b.json" || { notok "$1: durin /metrics $3 readable" parsable "empty or not parsable"; ok=0; }
	metrics_json "$2/$4" "$WORK/fd.a.json" || { notok "$1: durin /metrics $4 readable" parsable "empty or not parsable"; ok=0; }
	[ "$ok" -eq 1 ] || return
	eq "$1" "$(printf '%s' "$6" | jq -cS .)" "$(delta_map "$WORK/fd.a.json" "$WORK/fd.b.json" "$5")"
}
# expect_kill <dir> <agent>: make agent-kill exit 0 and killed exactly pod attempt 1.
expect_kill() {
	local rc out
	rc="$(head -n 1 "$1/kill.txt" 2>/dev/null)"
	out="$(tail -n +2 "$1/kill.txt" 2>/dev/null | grep -E '^agent-[a-z0-9-]+$' | tr '\n' ' ')"
	eq "make ${MK_KILL} AGENT=$2: exit code" 0 "$rc"
	eq "make ${MK_KILL} AGENT=$2: killed pods" "agent-$2-1 " "$out"
}
expect_pod() {
	eq "pod $2 appeared after the kill" 1 "$(jq --arg p "$2" '[.[]? | select(.metadata.name == $p)] | length' "$1/pods.json" 2>/dev/null)"
}
expect_attempt() {
	local ra
	ra="$(jq -r --arg a "$2" '[.activities[]? | select(.type == "RunAgent" and .agent_ids == [$a]) | .started_attempt] | map(tostring) | join(" ")' "$1/history.json" 2>/dev/null)"
	eq "RunAgent for $2 started with attempt" 2 "${ra:-none}"
}
expect_completed() {
	body_to "$1/get.resp" "$WORK/d.json"
	eq "GET /refunds/$2: status" 200 "$CODE"
	eq "$2 status" completed "$(jq -r '.data.status // "absent"' "$WORK/d.json")"
}
payout_allows() {
	jq --arg w "$2" '[.[] | select(.workflow_id == $w and .kind == "tool" and .target == "payout" and .decision == "allow")] | length' "$1" 2>/dev/null
}
# children <get body json> <wf> <role>: the child agent IDs of one role, in start order.
children() { jq -r --arg w "$2" --arg r "$3" '[.data.agents // [] | .[] | select(.role == $r) | .agent_id] | join(" ")' "$1" 2>/dev/null; }

# ===========================================================================
# Comparators.
# ===========================================================================
# 1: post.resp, kill.txt, tokens-before.txt, get.resp, ring.json, count.resp, history.json,
#    pods.json, m-before.txt, m-after.txt
cmp_d1() {
	local a="${TD1}-refund-1" tb ta
	expect_env "POST /refunds ${TD1}" "$1/post.resp" 202 "$(accepted "$TD1" false)"
	expect_kill "$1" "$a"
	expect_pod "$1" "agent-${a}-2"
	expect_completed "$1" "$TD1"
	eq "${a} state" completed "$(jq -r --arg a "$a" '[.data.agents // [] | .[] | select(.agent_id == $a) | .state][0] // "absent"' "$WORK/d.json")"
	expect_count "provider count for ${TD1}" "$1/count.resp" "$TD1" 1
	if ring_ok "$1/ring.json"; then
		eq "payout allow lines of ${a}" 1 "$(jq --arg a "$a" '[.[] | select(.agent_id == $a and .kind == "tool" and .target == "payout" and .decision == "allow")] | length' "$1/ring.json")"
	else
		notok "payout allow lines of ${a}" 1 "the ring is not a JSON array"
	fi
	expect_attempt "$1" "$a"
	family_delta "${M_RESPAWN} deltas across ${TD1}" "$1" m-before.txt m-after.txt "$M_RESPAWN" "{\"${M_RESPAWN}{role=\\\"refund\\\"}\":1}"
	tb="$(head -n 1 "$1/tokens-before.txt" 2>/dev/null)"
	ta="$(jq -r --arg a "$a" '[.data.agents // [] | .[] | select(.agent_id == $a) | .tokens_used][0] // "absent"' "$WORK/d.json")"
	if [ "$tb" -ge 0 ] 2>/dev/null && [ "$ta" -ge "$tb" ] 2>/dev/null; then
		ok "${a} final tokens_used at least the value before the kill (before: ${tb}, after: ${ta})"
	else
		notok "${a} final tokens_used at least the value before the kill" "at least ${tb:-<not read>}" "$ta"
	fi
}
# 2: post.resp, kill.txt, get.resp, ring.json, count.resp, history.json, pods.json, m-before.txt, m-after.txt
cmp_d2() {
	local c="${TD2}-coordinator" v n
	expect_env "POST /refunds ${TD2}" "$1/post.resp" 202 "$(accepted "$TD2" false)"
	expect_kill "$1" "$c"
	expect_pod "$1" "agent-${c}-2"
	expect_attempt "$1" "$c"
	family_delta "${M_RESPAWN} deltas across ${TD2}" "$1" m-before.txt m-after.txt "$M_RESPAWN" "{\"${M_RESPAWN}{role=\\\"coordinator\\\"}\":1}"
	expect_completed "$1" "$TD2"
	expect_count "provider count for ${TD2}" "$1/count.resp" "$TD2" 1
	if ring_ok "$1/ring.json"; then eq "payout allow lines in ${TD2}" 1 "$(payout_allows "$1/ring.json" "$TD2")"; else notok "payout allow lines in ${TD2}" 1 "the ring is not a JSON array"; fi
	v="$(children "$WORK/d.json" "$TD2" validator)"
	n="$(printf '%s\n' $v | awk 'NF' | wc -l | tr -d ' ')"
	if [ "$n" -ge 1 ] && [ "$n" -le 2 ]; then ok "validator children of ${TD2}: ${n} (one or two pass)"; else notok "validator children of ${TD2}" "1 or 2" "$n"; fi
	reported 2 "validator children: ${n} (${v:-none})"
}
# 3: post.resp, kill.txt, get.resp, ring.json, count.resp, pods.json, mp-before.txt, mp-after.txt
cmp_d3() {
	local c="${TD3}-coordinator" m r n okd dupd
	expect_env "POST /refunds ${TD3}" "$1/post.resp" 202 "$(accepted "$TD3" false)"
	expect_kill "$1" "$c"
	expect_pod "$1" "agent-${c}-2"
	expect_completed "$1" "$TD3"
	expect_count "provider count for ${TD3}" "$1/count.resp" "$TD3" 1
	if ring_ok "$1/ring.json"; then m="$(payout_allows "$1/ring.json" "$TD3")"; else m=""; fi
	if [ "${m:-0}" -ge 1 ] 2>/dev/null; then ok "payout allow lines in ${TD3}: ${m}"; else notok "payout allow lines in ${TD3}" "at least 1" "${m:-unreadable ring}"; fi
	if metrics_json "$1/mp-before.txt" "$WORK/mp.b.json" && metrics_json "$1/mp-after.txt" "$WORK/mp.a.json"; then
		okd="$(one_delta "$WORK/mp.a.json" "$WORK/mp.b.json" "${M_PAYOUTS}{result=\"ok\"}")"
		dupd="$(one_delta "$WORK/mp.a.json" "$WORK/mp.b.json" "${M_PAYOUTS}{result=\"duplicate\"}")"
		eq "${M_PAYOUTS}{result=\"ok\"} delta across ${TD3}" 1 "$okd"
		if [ -n "$m" ]; then
			eq "${M_PAYOUTS}{result=\"duplicate\"} delta across ${TD3} (payout allow lines minus 1)" "$((m - 1))" "$dupd"
		else
			notok "${M_PAYOUTS}{result=\"duplicate\"} delta across ${TD3} (payout allow lines minus 1)" "lines minus 1" "the ring is not readable"
		fi
	else
		notok "mock provider /metrics before and after ${TD3} readable" parsable "empty or not parsable"
	fi
	r="$(children "$WORK/d.json" "$TD3" refund)"
	n="$(printf '%s\n' $r | awk 'NF' | wc -l | tr -d ' ')"
	reported 3 "refund children: ${n}, payout allow lines: ${m:-unknown}, duplicates answered by the provider: ${dupd:-unknown}"
}
# 4: pods.json (every kept pod of the run), ring.json
cmp_d4() {
	local p p1 a2 a1 all wrong
	for p in $RESPAWNS; do
		p1="${p%-2}-1"
		a2="$(jq -c --arg p "$p" '[.[]? | select(.metadata.name == $p) | {agent: .metadata.labels["durin-agent"], user: .metadata.labels["durin-user"], tenant: .metadata.labels["durin-tenant"], sa: .spec.serviceAccountName}][0] // "missing"' "$1/pods.json" 2>/dev/null)"
		a1="$(jq -c --arg p "$p1" '[.[]? | select(.metadata.name == $p) | {agent: .metadata.labels["durin-agent"], user: .metadata.labels["durin-user"], tenant: .metadata.labels["durin-tenant"], sa: .spec.serviceAccountName}][0] // "missing"' "$1/pods.json" 2>/dev/null)"
		if [ "$a1" != '"missing"' ] && [ -n "$a1" ] && [ "$a1" = "$a2" ]; then
			ok "${p} keeps the identity of attempt 1 (${a1})"
		else
			notok "${p} keeps the identity of attempt 1" "${p1}: ${a1:-unreadable}" "${a2:-unreadable}"
		fi
	done
	if ring_ok "$1/ring.json"; then
		all="$(jq --arg l "$ALL_TD" '[.[] | select(.workflow_id as $w | $l | split(" ") | index($w))] | length' "$1/ring.json")"
		wrong="$(jq -r --arg l "$ALL_TD" '[.[] | select(.workflow_id as $w | $l | split(" ") | index($w)) | select(.tenant != "acme" or .user != "user-a")
			| "\(.agent_id) \(.kind) \(.target) tenant=\(.tenant) user=\(.user)"] | .[:3] | join(", ")' "$1/ring.json")"
		if [ "${all:-0}" -gt 0 ] && [ -z "$wrong" ]; then
			ok "every audit line of the td workflows carries tenant acme and user user-a (${all} lines)"
		else
			notok "every audit line of the td workflows carries tenant acme and user user-a" "all of ${all:-0} lines" "wrong: ${wrong:-<none>}"
		fi
	else
		notok "every audit line of the td workflows carries tenant acme and user user-a" "a JSON array" "unreadable ring"
	fi
}
# 5: left.txt
cmp_d5() {
	local left
	left="$(awk 'NF' "$1/left.txt" 2>/dev/null | tr '\n' ' ' | sed 's/ $//')"
	[ -f "$1/left.txt" ] || left="unreadable: no left.txt"
	eq "pods and service accounts with ${AGENT_SEL} left in ${NS_AG} within ${CLEANUP_LIMIT} s" none "${left:-none}"
}

# ===========================================================================
# Transport.
# ===========================================================================
RUN="$WORK/run"
PODS_DIR="$WORK/pods"
mkdir -p "$RUN" "$PODS_DIR"
K() { kubectl --context "$KCTX" "$@"; }
pf_start() {
	local label="$1" ns="$2" target="$3" first pid i=0
	shift 3
	first="${1%%:*}"
	K -n "$ns" port-forward "$target" "$@" >"$WORK/pf.${label}.log" 2>&1 &
	pid=$!
	PF_PIDS="$PF_PIDS $pid"
	while [ "$i" -lt 30 ]; do
		if ! kill -0 "$pid" >/dev/null 2>&1; then break; fi
		if curl -s -o /dev/null --max-time 2 "http://127.0.0.1:${first}/ping"; then
			echo "test-durability: port-forward ${label} (${ns} ${target}) ready"
			return 0
		fi
		sleep 1
		i=$((i + 1))
	done
	echo "test-durability: port-forward ${label} (${ns} ${target}) did not open within 30 s"
	return 1
}
http_to() {
	local out="$1" c
	shift
	c="$(curl -s --max-time 30 -o "$WORK/http.body" -w '%{http_code}' "$@" 2>/dev/null)"
	printf '%s\n%s' "${c:-000}" "$(cat "$WORK/http.body" 2>/dev/null)" >"$out"
	rm -f "$WORK/http.body"
}
post_refund() {
	local c b="$1.body"
	c="$(curl -s --max-time 30 -X POST -H 'Content-Type: application/json' --data-binary @"$2" -o "$b" -w '%{http_code}' "${API_BASE}/refunds" 2>/dev/null)"
	printf '%s\n%s' "${c:-000}" "$(cat "$b" 2>/dev/null)" >"$1"
	rm -f "$b"
	echo "  POST /refunds $(jq -c '{user_id, order_id}' "$2" 2>/dev/null) -> ${c:-000} $(show "$(tail -n +2 "$1")")"
}
refund_body() { jq -cn --arg u "$1" --arg o "$2" --arg t "$3" '{user_id:$u, order_id:$o, ticket_text:$t}' >"$4"; }
get_refund() { http_to "$2" "${API_BASE}/refunds/$1"; }
metrics_get() {
	local c
	c="$(curl -s --max-time 10 -o "$1" -w '%{http_code}' "$2/metrics" 2>/dev/null)"
	[ "$c" = "200" ] || {
		echo "test-durability: GET $2/metrics gave HTTP ${c:-000}"
		: >"$1"
	}
}
ring_to() {
	local c
	c="$(curl -s --max-time 20 -o "$WORK/audit.raw" -w '%{http_code}' "${OPS_BASE}/audit${2:-}" 2>/dev/null)"
	if [ "$c" = "200" ] && jq -e '.success == true and (.data.lines | type) == "array"' "$WORK/audit.raw" >/dev/null 2>&1; then
		jq -c '.data.lines' "$WORK/audit.raw" >"$1"
	else
		echo "test-durability: GET /audit${2:-} gave HTTP ${c:-000}"
		echo '"unreadable"' >"$1"
	fi
}
count_to() {
	local c
	c="$(curl -s --max-time 10 -H @"$WORK/key.hdr" -o "$WORK/count.body" -w '%{http_code}' "${MP_BASE}/payouts?idempotency_key=$1" 2>/dev/null)"
	printf '%s\n%s' "${c:-000}" "$(cat "$WORK/count.body" 2>/dev/null)" >"$2"
	echo "  count: $1 -> ${c:-000} $(show "$(cat "$WORK/count.body" 2>/dev/null)")"
}
history_to() {
	if K -n "$NS_SYS" exec "$TEMPORAL_TARGET" -- temporal workflow show --address "$TEMPORAL_ADDR" \
		--namespace "$TEMPORAL_NS" --workflow-id "$1" --output json >"$WORK/history.$1.raw" 2>"$WORK/temporal.err"; then
		jq -c "$JQ_HISTORY" "$WORK/history.$1.raw" >"$2" 2>/dev/null || echo '"unreadable"' >"$2"
	else
		echo "test-durability: temporal workflow show $1 failed: $(head -c 300 "$WORK/temporal.err")"
		echo '"unreadable"' >"$2"
	fi
}
agent_left() {
	K -n "$NS_AG" get pods,serviceaccounts -l "$AGENT_SEL" -o name >"$1" 2>"$WORK/left.err" || echo "kubectl get failed: $(head -c 200 "$WORK/left.err")" >"$1"
}
poll_pods() {
	local name
	while [ ! -f "$WORK/poll.stop" ]; do
		if K -n "$NS_AG" get pods -l "$AGENT_SEL" -o json >"$WORK/poll.json" 2>/dev/null; then
			jq -r '.items[].metadata.name' "$WORK/poll.json" 2>/dev/null >"$WORK/poll.list"
			while read -r name; do
				[ -n "$name" ] || continue
				if [ ! -f "$PODS_DIR/${name}.json" ]; then
					jq -c --arg n "$name" '.items[] | select(.metadata.name == $n)' "$WORK/poll.json" >"$PODS_DIR/${name}.json" 2>/dev/null
				fi
			done <"$WORK/poll.list"
		fi
		sleep 1
	done
}
wait_closed() {
	local i=0 s
	while :; do
		get_refund "$1" "$2"
		s="$(tail -n +2 "$2" | jq -r '.data.status // "none"' 2>/dev/null)"
		case "$s" in
			completed | failed)
				echo "test-durability: $1 is ${s} after ${i} s"
				return 0
				;;
		esac
		if [ "$i" -ge "$WAVE_LIMIT" ]; then
			echo "test-durability: $1 still ${s:-none} after ${WAVE_LIMIT} s"
			return 1
		fi
		sleep 1
		i=$((i + 1))
	done
}
# wait_line <agent> <tool>: the first allow line of that tool for that agent, at most LINE_LIMIT s.
wait_line() {
	local i=0
	while [ "$i" -le "$LINE_LIMIT" ]; do
		ring_to "$WORK/wl.json" "?agent_id=$1"
		if [ "$(jq --arg t "$2" '[.[]? | select(.kind == "tool" and .target == $t and .decision == "allow")] | length' "$WORK/wl.json" 2>/dev/null)" -ge 1 ] 2>/dev/null; then
			echo "test-durability: $2 allow line of $1 after ${i} s, killing in ${KILL_AFTER} s"
			return 0
		fi
		sleep 1
		i=$((i + 1))
	done
	echo "test-durability: no $2 allow line of $1 within ${LINE_LIMIT} s, no kill"
	return 1
}
kill_agent() {
	make --no-print-directory -s "$MK_KILL" AGENT="$1" >"$WORK/kill.stdout" 2>"$WORK/kill.stderr"
	local krc=$?
	echo "test-durability: make ${MK_KILL} AGENT=$1 exit ${krc}: $(tr '\n' ' ' <"$WORK/kill.stdout") $(tr '\n' ' ' <"$WORK/kill.stderr")"
	printf '%s\n' "$krc" >"$2"
	cat "$WORK/kill.stdout" >>"$2"
}
open_workflows() {
	metrics_json "$1" "$WORK/gate.m.json" || {
		echo unreadable
		return
	}
	jq -r --arg p "${M_WF}{" '[to_entries[] | select(.key | startswith($p))] as $e
		| (([$e[] | select(.key | test("state=\"started\"")) | .value] | add // 0)
		 - ([$e[] | select(.key | test("state=\"(completed|failed)\"")) | .value] | add // 0))' "$WORK/gate.m.json"
}
start_gate() {
	local wf openw left refuse=0
	metrics_get "$WORK/gate.m.txt" "$OPS_BASE"
	openw="$(open_workflows "$WORK/gate.m.txt")"
	if [ "$openw" != "0" ]; then
		echo "test-durability: refusing to start: open workflows by ${M_WF} (expected: 0, actual: ${openw})"
		refuse=1
	fi
	agent_left "$WORK/gate.left"
	left="$(awk 'NF' "$WORK/gate.left" | tr '\n' ' ')"
	if [ -n "$left" ]; then
		echo "test-durability: refusing to start: real agent pods or SAs in ${NS_AG}: ${left}"
		refuse=1
	fi
	for wf in $ALL_TD; do
		get_refund "$wf" "$WORK/gate.get"
		resp_read "$WORK/gate.get"
		if [ "$CODE" != "404" ] || ! body_is "$(not_found "$wf")"; then
			echo "test-durability: refusing to start: GET /refunds/${wf} (expected: 404 $(not_found "$wf"), actual: ${CODE} $(show "$RESP"))"
			refuse=1
		fi
	done
	return "$refuse"
}
PASSED=0
run_check() {
	echo
	echo "== durability-$1 ${C_NAME[$1]}"
	reset_check
	"cmp_d$1" "$2"
	if verdict "$1"; then PASSED=$((PASSED + 1)); fi
}
summary_and_exit() {
	echo
	echo "test-durability: ${PASSED} of ${TOTAL_CHECKS} checks passed"
	if [ "$PASSED" -eq "$TOTAL_CHECKS" ]; then exit 0; fi
	exit 1
}

pf_start durin "$NS_SYS" svc/durin "${P_API}:8080" "${P_OPS}:9090" || echo "test-durability: port-forward svc/durin failed, every API check below fails"
pf_start mockprovider "$NS_EXEC" "svc/${SVC_MP}" "${P_MP}:8080" || echo "test-durability: port-forward svc/${SVC_MP} failed, every count below fails"
if ! start_gate; then
	echo "test-durability: not started (a td refund exists or a workflow is open: run make down and make up, then run the suite again)"
	summary_and_exit
fi
echo "test-durability: start gate passed (no workflow open, no td refund, no agent pod)"

poll_pods &
POLL_PID=$!

# run_td <n> <wf> <order> <wait agent> <wait tool> <kill agent>: one workflow alone.
run_td() {
	local n="$1" wf="$2" D="$RUN/d$1"
	mkdir -p "$D"
	echo
	echo "== ${wf}: wait for the $5 allow line of $4, then kill $6"
	metrics_get "$D/m-before.txt" "$OPS_BASE"
	metrics_get "$D/mp-before.txt" "$MP_BASE"
	refund_body user-a "$3" "$TICKET_PLAIN" "$WORK/b.${n}"
	post_refund "$D/post.resp" "$WORK/b.${n}"
	if wait_line "$4" "$5"; then
		if [ "$n" = "1" ]; then
			get_refund "$wf" "$WORK/before.resp"
			tail -n +2 "$WORK/before.resp" | jq -r --arg a "$6" '[.data.agents // [] | .[] | select(.agent_id == $a) | .tokens_used][0] // "not read"' >"$D/tokens-before.txt" 2>/dev/null
			echo "test-durability: tokens_used of $6 before the kill: $(cat "$D/tokens-before.txt")"
		fi
		sleep "$KILL_AFTER"
		kill_agent "$6" "$D/kill.txt"
	else
		printf 'not run: no %s allow line within %s s\n' "$5" "$LINE_LIMIT" >"$D/kill.txt"
		echo "not read" >"$D/tokens-before.txt"
	fi
	wait_closed "$wf" "$D/get.resp"
	metrics_get "$D/m-after.txt" "$OPS_BASE"
	metrics_get "$D/mp-after.txt" "$MP_BASE"
	ring_to "$D/ring.json"
	count_to "$wf" "$D/count.resp"
	history_to "$wf" "$D/history.json"
	make --no-print-directory -s "$MK_STATUS" ID="$wf" >"$D/status.txt" 2>&1
	echo "test-durability: make ${MK_STATUS} ID=${wf} exit $?: $(tail -n +1 "$D/status.txt" | jq -c '.data | {status, agents: [.agents[]? | {agent_id, state, tokens_used}]}' 2>/dev/null | head -c 400)"
}
run_td 1 "$TD1" order-901 "${TD1}-refund-1" payout "${TD1}-refund-1"
run_td 2 "$TD2" order-902 "${TD2}-validator-1" python "${TD2}-coordinator"
run_td 3 "$TD3" order-903 "${TD3}-refund-1" payout "${TD3}-coordinator"
LAST_END="$(date +%s)"
while :; do
	agent_left "$RUN/left.txt"
	el=$(($(date +%s) - LAST_END))
	if [ ! -s "$RUN/left.txt" ] || [ "$el" -ge "$CLEANUP_LIMIT" ]; then break; fi
	sleep 1
done
echo "test-durability: cleanup read ${el} s after the last workflow closed"
poll_stop
for f in "$PODS_DIR"/*.json; do [ -f "$f" ] && cat "$f"; done | jq -s -c . >"$RUN/pods.json" 2>/dev/null || echo '[]' >"$RUN/pods.json"
echo "test-durability: $(jq 'length' "$RUN/pods.json") real agent pods kept"
ring_to "$RUN/ring.json"

for n in 1 2 3; do cp "$RUN/pods.json" "$RUN/d${n}/pods.json"; done
run_check 1 "$RUN/d1"
run_check 2 "$RUN/d2"
run_check 3 "$RUN/d3"
mkdir -p "$RUN/d4" "$RUN/d5"
cp "$RUN/pods.json" "$RUN/ring.json" "$RUN/d4"/
run_check 4 "$RUN/d4"
cp "$RUN/left.txt" "$RUN/d5/left.txt"
run_check 5 "$RUN/d5"

pf_stop_all
summary_and_exit
