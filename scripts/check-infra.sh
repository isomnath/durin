#!/usr/bin/env bash
# Proves the cluster, mesh and network boundary on the kind cluster durin (make check-infra).
# Prints PASS or FAIL per check and exits non-zero if any check fails.
#
# Probes: throwaway pods from deploy/k8s/probes/probes.yaml, all labelled durin-probe: check-infra.
# They are created here and deleted in an EXIT trap (leftovers from an earlier run are deleted
# first), so nothing stays half-created. Every kubectl call passes --context kind-durin.
#
# How a result is classified (curl inside the probe, through the probe's own sidecar):
# - allowed:  HTTP 200.
# - reached:  the application's own answer, a given status and body (the mock provider's 401
#   "invalid api key" for a probe with no key). Proves both layers admitted the call.
# - refused:  only a real deny counts, and each refusal check names the one layer that must
#   refuse it. Its PASS or FAIL line starts with that layer in brackets:
#     * [np] NetworkPolicy: curl exit 28 (no answer within ${DURIN_CURL_TIMEOUT}s) with
#       time_namelookup and time_connect both > 0: DNS resolved and curl connected to its own
#       sidecar, then the NetworkPolicy dropped the packets. Exit 28 with a zero DNS time is a
#       DNS hang: a FAIL with its own message.
#     * [istio] AuthorizationPolicy: HTTP 403 with body "RBAC: access denied" from the
#       destination sidecar.
#     * [any] no layer claimed, used only for the internet probes. Either shape above counts, or
#       HTTP 503 "connection timeout", or curl exit 52/56 after at least 9s: for an IP literal
#       outside the mesh, Envoy's TCP passthrough accepts locally, then closes when its 10s
#       upstream connect timeout expires. Each has a positive control: the same URL answers from
#       probe-system, which has no NetworkPolicy, so the internet is reachable from the cluster.
#     * [mtls] the plaintext check: any connection reset (curl exit 52/56) counts, fast or slow.
#       durin's sidecar resets a plaintext connection at once. The gateway positive control
#       proves the listener is up, so the reset can only be the mTLS rejection.
#   A deny of the wrong shape for the named layer is a FAIL. The script proves one layer per
#   path: the one that refuses first. Where the design has both layers blocking a path,
#   the other layer is not exercised.
# - not counted as refused (FAIL): curl exit 6 (DNS did not resolve), exit 7 or a fast reset
#   on any check but [mtls] (nothing listening), any other status or exit code.
# Every refusal check runs after a positive control proves the probe and the target work.
#
# Executor callers: three more callers in durin-exec, probe-exec-plain, probe-exec-impostor and
# probe-exec-egress, run under the real executor SAs executor and exec-egress (made by
# deploy/k8s/executors.yaml, never by this script). The executor lines check the real Services
# exec-scripts, exec-cli, exec-egress and mockprovider, each after the durin identity probe
# has reached that Service, and the exec-egress lines after exec-egress has reached the mock
# provider.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

K="kubectl --context kind-durin"
DURIN_PROBE_LABEL="durin-probe=check-infra"
DURIN_PROBE_FILE=deploy/k8s/probes/probes.yaml
DURIN_CURL_TIMEOUT=12
DURIN_WAIT=180s
DURIN_VM_PORT=18428
DURIN_GRAFANA_PORT=13000
DURIN_INTERNET_URL=http://1.1.1.1/
DURIN_EXEC_SVC=durin-exec.svc.cluster.local
DURIN_REAL_EXEC_TARGETS="exec-scripts exec-cli exec-egress mockprovider"

passed=0
failed=0
pf_pids=""

pass() { echo "PASS: $*"; passed=$((passed + 1)); }
fail() { echo "FAIL: $*"; failed=$((failed + 1)); }

delete_probes() {
  $K -n durin-agents delete pod,svc -l "$DURIN_PROBE_LABEL" --ignore-not-found --wait=true --timeout=90s >/dev/null 2>&1 || true
  $K -n durin-exec delete pod,svc -l "$DURIN_PROBE_LABEL" --ignore-not-found --wait=true --timeout=90s >/dev/null 2>&1 || true
  $K -n durin-system delete pod,svc -l "$DURIN_PROBE_LABEL" --ignore-not-found --wait=true --timeout=90s >/dev/null 2>&1 || true
  # Only the probe service accounts from the probe file carry the label (agent-probe,
  # executor-probe, mockprovider-probe). The real executor and mockprovider SAs never do.
  $K -n durin-agents delete sa -l "$DURIN_PROBE_LABEL" --ignore-not-found >/dev/null 2>&1 || true
  $K -n durin-exec delete sa -l "$DURIN_PROBE_LABEL" --ignore-not-found >/dev/null 2>&1 || true
}

cleanup() {
  for p in $pf_pids; do kill "$p" >/dev/null 2>&1 || true; done
  echo "check-infra: deleting probe pods, Services and service accounts..."
  delete_probes
  left=$($K get pod,svc,sa -A -l "$DURIN_PROBE_LABEL" --no-headers 2>/dev/null | wc -l | tr -d ' ')
  echo "check-infra: probe objects left in the cluster: $left"
}

# probe_curl <ns> <pod> <container> <url> [method]: prints
# "<http_code> <time_total> <time_namelookup> <time_connect> <curl_rc> <body...>".
# curl reports 0 for a phase that never completed, so the two times show how far a request got.
# [method] defaults to GET. A POST carries an empty body.
probe_curl() {
  $K -n "$1" exec "$2" -c "$3" -- sh -c '
    rm -f /tmp/body
    out=$(curl -s -X "$3" -m "$2" -o /tmp/body -w "%{http_code} %{time_total} %{time_namelookup} %{time_connect}" "$1"); rc=$?
    echo "$out $rc $(head -c 160 /tmp/body 2>/dev/null | tr "\n" " ")"' sh "$4" "$DURIN_CURL_TIMEOUT" "${5:-GET}" 2>/dev/null \
    || echo "exec-failed 0 0 0 255 kubectl exec into $1/$2 failed"
}

# gt0 <number>: true if the number is greater than zero.
gt0() { awk -v v="$1" 'BEGIN { exit !(v + 0 > 0) }'; }

# expect_allowed <label> <ns> <pod> <container> <url>
expect_allowed() {
  local label=$1 r code secs dns conn rc body
  r=$(probe_curl "$2" "$3" "$4" "$5")
  read -r code secs dns conn rc body <<<"$r"
  if [ "$rc" = "0" ] && [ "$code" = "200" ]; then
    pass "$label: allowed (HTTP 200)"
    return 0
  fi
  fail "$label: expected HTTP 200, got: $r"
  return 1
}

# expect_reached <label> <ns> <pod> <container> <url> <code> <body-substring>: the request got
# through both policy layers and the application answered with HTTP <code> and a body holding
# <body-substring>. Used where the caller holds no credential (no Secret in a probe), so the
# app's own 401 envelope proves the mesh admitted the call. An RBAC 403 never matches.
expect_reached() {
  local label=$1 r code secs dns conn rc body
  r=$(probe_curl "$2" "$3" "$4" "$5")
  read -r code secs dns conn rc body <<<"$r"
  if [ "$rc" = "0" ] && [ "$code" = "$6" ] && echo "$body" | grep -qF "$7"; then
    pass "$label: reached the application (HTTP $code $7)"
    return 0
  fi
  fail "$label: expected the application's HTTP $6 $7, got: $r"
  return 1
}

# expect_refused <layer> <label> <ns> <pod> <container> <url> [method]
# <layer> is the layer that must refuse the call:
# - np:    only the NetworkPolicy shape counts (exit 28 after DNS resolved and connect > 0).
# - istio: only the AuthorizationPolicy shape counts (HTTP 403 "RBAC: access denied").
# - any:   no layer claimed. Any real-deny shape counts: the two above, HTTP 503 "connection
#          timeout", or exit 52/56 after >= 9s (Envoy TCP passthrough). Used only where the
#          observed refusal fits neither layer shape (the internet probes).
# A real deny of the wrong shape is a FAIL: it means another layer refused than the one claimed.
expect_refused() {
  local layer=$1 label=$2 r code secs dns conn rc body shape="" why=""
  r=$(probe_curl "$3" "$4" "$5" "$6" "${7:-GET}")
  read -r code secs dns conn rc body <<<"$r"
  # Exit 28 counts as packets dropped only if DNS resolved and the connect to the client's
  # sidecar completed (both times > 0). A DNS hang also ends in exit 28, with time_namelookup 0.
  if [ "$rc" = "28" ] && ! gt0 "$dns"; then
    fail "[$layer] $label: DNS lookup hung until the timeout (not counted as refused): $r"
    return
  elif [ "$rc" = "28" ] && ! gt0 "$conn"; then
    fail "[$layer] $label: exit 28 before the connect completed (DNS ${dns}s, connect ${conn}s; not counted as refused): $r"
    return
  elif [ "$rc" = "28" ]; then
    shape=np; why="timeout after ${secs}s, DNS ${dns}s, connect ${conn}s, packets dropped by the NetworkPolicy"
  elif [ "$rc" = "0" ] && [ "$code" = "403" ] && echo "$body" | grep -q '^RBAC: access denied'; then
    shape=istio; why="HTTP 403 RBAC: access denied from the destination sidecar's AuthorizationPolicy"
  elif [ "$rc" = "0" ] && [ "$code" = "503" ] && echo "$body" | grep -q 'connection timeout'; then
    shape=other; why="HTTP 503, sidecar upstream connect timeout"
  elif { [ "$rc" = "52" ] || [ "$rc" = "56" ]; } && awk -v s="$secs" 'BEGIN { exit !(s >= 9) }'; then
    shape=other; why="sidecar TCP passthrough closed after ${secs}s, its 10s upstream connect timeout"
  elif [ "$rc" = "6" ]; then
    fail "[$layer] $label: DNS did not resolve (not counted as refused): $r"
    return
  else
    fail "[$layer] $label: not a real deny: $r"
    return
  fi
  if [ "$layer" = "any" ] || [ "$layer" = "$shape" ]; then
    pass "[$layer] $label: refused ($why)"
  else
    fail "[$layer] $label: refused, but not by the $layer layer ($why): $r"
  fi
}

# wait_port <port>: wait up to 20s for a kubectl port-forward to accept connections.
wait_port() {
  local i
  for i in $(seq 1 40); do
    if curl -s -o /dev/null -m 1 "http://127.0.0.1:$1/" 2>/dev/null; then return 0; fi
    sleep 0.5
  done
  return 1
}

if ! kind get clusters 2>/dev/null | grep -qx durin; then
  fail "kind cluster durin is not running (run make up)"
  echo "check-infra: $passed passed, $failed failed"
  exit 1
fi

trap cleanup EXIT
trap 'exit 130' INT TERM

echo "check-infra: deleting leftover probes from an earlier run..."
delete_probes

echo "== workloads ready"
for nsd in istio-system/istiod durin-system/durin durin-system/temporal durin-obs/victoriametrics durin-obs/grafana kube-system/coredns; do
  ns=${nsd%%/*}; d=${nsd#*/}
  ready=$($K -n "$ns" get deploy "$d" -o jsonpath='{.status.readyReplicas}/{.spec.replicas}' 2>/dev/null || echo "missing")
  if [ -n "$ready" ] && [ "${ready%%/*}" = "${ready#*/}" ] && [ "${ready#*/}" != "0" ]; then
    pass "deployment $ns/$d ready ($ready)"
  else
    fail "deployment $ns/$d not ready (${ready:-missing})"
  fi
done
notready=$($K get pods -A --no-headers 2>/dev/null | awk '$4 != "Completed" { split($3, a, "/"); if (a[1] != a[2] || $4 != "Running") print $1 "/" $2 " " $3 " " $4 }')
if [ -z "$notready" ]; then
  pass "every pod in the cluster is Running with all containers ready"
else
  fail "pods not ready: $notready"
fi

echo "== mTLS"
mode=$($K -n istio-system get peerauthentication default -o jsonpath='{.spec.mtls.mode}' 2>/dev/null || true)
if [ "$mode" = "STRICT" ]; then pass "PeerAuthentication istio-system/default is STRICT (mesh-wide)"; else fail "PeerAuthentication istio-system/default mode is '${mode:-missing}'"; fi
weaker=$($K get peerauthentication -A -o json 2>/dev/null | jq -r '.items[] | select((.spec.mtls.mode // "STRICT") != "STRICT" or ([(.spec.portLevelMtls // {})[] | .mode] | any(. != "STRICT"))) | .metadata.namespace + "/" + .metadata.name')
if [ -z "$weaker" ]; then pass "no PeerAuthentication weakens STRICT anywhere"; else fail "PeerAuthentications not STRICT: $weaker"; fi

echo "== probes"
# The executor callers use the real executor SAs. Without them those pods are rejected at
# admission, so say which SA is missing instead of a bare apply error.
exec_sas_ok=1
for sa in executor exec-egress; do
  if [ -z "$($K -n durin-exec get serviceaccount "$sa" --ignore-not-found -o name 2>/dev/null)" ]; then
    fail "service account durin-exec/$sa is missing (deploy/k8s/executors.yaml, make deploy), so the executor probes cannot run"
    exec_sas_ok=0
  fi
done
echo "check-infra: creating probes..."
# The probe service accounts (agent-probe, executor-probe, mockprovider-probe) are declared and
# labelled in the probe file, ahead of the pods.
if ! $K apply -f "$DURIN_PROBE_FILE" >/dev/null; then
  fail "could not apply $DURIN_PROBE_FILE"
fi
probes_ok=1
$K -n durin-agents wait --for=condition=Ready pod/probe-agent --timeout="$DURIN_WAIT" >/dev/null || probes_ok=0
$K -n durin-exec wait --for=condition=Ready pod/probe-executor pod/probe-mockprovider --timeout="$DURIN_WAIT" >/dev/null || probes_ok=0
$K -n durin-system wait --for=condition=Ready pod/probe-system pod/probe-plaintext --timeout="$DURIN_WAIT" >/dev/null || probes_ok=0
exec_probes_ok=$exec_sas_ok
if [ "$exec_probes_ok" = "1" ]; then
  $K -n durin-exec wait --for=condition=Ready pod/probe-exec-plain pod/probe-exec-impostor pod/probe-exec-egress --timeout="$DURIN_WAIT" >/dev/null || exec_probes_ok=0
fi
if [ "$exec_probes_ok" = "1" ]; then
  pass "executor caller probes running (probe-exec-plain, probe-exec-impostor under SA executor, probe-exec-egress under SA exec-egress)"
else
  fail "executor caller probes did not start: $($K -n durin-exec get pods -l "$DURIN_PROBE_LABEL" --no-headers 2>/dev/null | tr '\n' ';')"
fi
# Never ready by design (they must not become durin endpoints): wait for the probe container.
$K -n durin-system wait --for=jsonpath='{.status.containerStatuses[0].started}'=true pod/probe-impostor pod/probe-durin-identity --timeout="$DURIN_WAIT" >/dev/null || probes_ok=0
if [ "$probes_ok" = "1" ]; then
  pass "probe pods running (agent, executor and mockprovider stand-ins, durin-system callers)"
else
  fail "probe pods did not start: $($K get pods -A -l "$DURIN_PROBE_LABEL" --no-headers 2>/dev/null | tr '\n' ';')"
fi
sidecars=$($K get pods -A -l "$DURIN_PROBE_LABEL" -o json | jq -r '.items[] | select(.metadata.name != "probe-plaintext") | select([(.spec.initContainers // [])[], .spec.containers[] | .name] | index("istio-proxy") | not) | .metadata.name')
if [ -z "$sidecars" ]; then pass "every meshed probe has an istio-proxy sidecar"; else fail "probes without a sidecar: $sidecars"; fi

echo "== positive controls"
controls_ok=1
expect_allowed "stand-in executor answers locally (localhost:8080/ping)" durin-exec probe-executor probe http://localhost:8080/ping || controls_ok=0
mp=$($K -n durin-exec exec probe-mockprovider -c listener -- wget -qO- http://localhost:8080/ping 2>/dev/null || true)
if [ "$mp" = "pong" ]; then pass "stand-in mockprovider answers locally (localhost:8080/ping)"; else fail "stand-in mockprovider does not answer locally"; controls_ok=0; fi
# Any HTTP answer from the internet counts here (1.1.1.1 answers 301).
r=$(probe_curl durin-system probe-system probe "$DURIN_INTERNET_URL")
read -r code secs dns conn rc body <<<"$r"
if [ "$rc" = "0" ] && [ "$code" != "000" ]; then
  pass "internet reachable from probe-system (durin-system, no NetworkPolicy): HTTP $code from $DURIN_INTERNET_URL"
else
  fail "internet not reachable from probe-system, so the no-internet checks would prove nothing: $r"
  controls_ok=0
fi

echo "== agent probe (durin-agents, app: agent): reaches only the gateway port"
gateway_ok=0
expect_allowed "agent -> durin:8081/ping (gateway)" durin-agents probe-agent probe http://durin.durin-system.svc.cluster.local:8081/ping && gateway_ok=1
if [ "$gateway_ok" = "1" ] && [ "$controls_ok" = "1" ]; then
  # Layer: np on every agent refusal below. Both layers block these paths by design,
  # but the agent's egress default deny drops the packets
  # at the source, so the destination sidecar's AuthorizationPolicy never sees the request.
  expect_refused np "agent -> durin:8080 (API port)" durin-agents probe-agent probe http://durin.durin-system.svc.cluster.local:8080/ping
  expect_refused np "agent -> durin:9090 (metrics port)" durin-agents probe-agent probe http://durin.durin-system.svc.cluster.local:9090/ping
  expect_refused np "agent -> executor stand-in :8080" durin-agents probe-agent probe http://probe-executor.durin-exec.svc.cluster.local:8080/ping
  expect_refused np "agent -> mockprovider stand-in :8080" durin-agents probe-agent probe http://probe-mockprovider.durin-exec.svc.cluster.local:8080/ping
  expect_refused np "agent -> victoriametrics:8428" durin-agents probe-agent probe http://victoriametrics.durin-obs.svc.cluster.local:8428/api/v1/targets
  expect_refused np "agent -> temporal:7233" durin-agents probe-agent probe http://temporal.durin-system.svc.cluster.local:7233/
  # Layer: any. Only the NetworkPolicy blocks the internet (the mesh is ALLOW_ANY), but
  # the client sidecar's TCP passthrough accepts the connection locally and closes it when its
  # 10s upstream connect timeout expires (curl exit 52/56), which fits neither layer's shape.
  expect_refused any "agent -> internet $DURIN_INTERNET_URL" durin-agents probe-agent probe "$DURIN_INTERNET_URL"
else
  fail "agent refusal checks not run: a positive control failed, so a refusal would prove nothing"
fi

echo "== executors accept only the monolith"
if [ "$controls_ok" = "1" ]; then
  expect_allowed "durin identity (SA durin, app: durin) -> executor stand-in :8080" durin-system probe-durin-identity probe http://probe-executor.durin-exec.svc.cluster.local:8080/ping
  # Layer: np. probe-system has no NetworkPolicy of its own (durin-system), so its request leaves.
  # durin-exec's ingress default deny drops it at the destination before its sidecar answers.
  expect_refused np "durin-system non-durin pod (SA default, no app: durin) -> executor stand-in" durin-system probe-system probe http://probe-executor.durin-exec.svc.cluster.local:8080/ping
  # Layer: istio. The impostor carries app: durin, so allow-durin-ingress admits it. Only the
  # principal check in durin-exec/allow-durin-only can refuse it.
  expect_refused istio "durin label with another identity (SA default) -> executor stand-in" durin-system probe-impostor probe http://probe-executor.durin-exec.svc.cluster.local:8080/ping
  # Layer: any, for the same reason as the agent internet probe above.
  expect_refused any "executor -> internet $DURIN_INTERNET_URL" durin-exec probe-executor probe "$DURIN_INTERNET_URL"
  # Layer: istio. durin-obs and durin-system have no NetworkPolicy, so only
  # durin-obs/victoriametrics (Grafana only) can refuse it.
  expect_refused istio "durin-system non-durin pod -> victoriametrics:8428 (only grafana allowed)" durin-system probe-system probe http://victoriametrics.durin-obs.svc.cluster.local:8428/api/v1/targets
else
  fail "executor checks not run: a positive control failed"
fi

echo "== the real executors and the mock provider"
# Positive controls: the durin identity reaches each real Service on /ping (allow-durin-only and
# allow-durin-ingress). A refusal line against a target counts only after its control passed.
real_ok=""
for t in $DURIN_REAL_EXEC_TARGETS; do
  if [ "$controls_ok" = "1" ] \
    && expect_allowed "durin identity (SA durin, app: durin) -> real $t:8080/ping" durin-system probe-durin-identity probe "http://$t.$DURIN_EXEC_SVC:8080/ping"; then
    real_ok="$real_ok $t"
  fi
done
# real_up <target>: true if the durin identity control for that real Service passed.
real_up() { case " $real_ok " in *" $1 "*) return 0 ;; esac; return 1; }
# Line 7. Layer: istio. The impostor carries app: durin, so allow-durin-ingress admits it, and
# only the principal check in durin-exec/allow-durin-only can refuse it.
if real_up exec-cli; then
  expect_refused istio "durin label with another identity (SA default) -> real exec-cli:8080" durin-system probe-impostor probe "http://exec-cli.$DURIN_EXEC_SVC:8080/ping"
else
  fail "[istio] impostor -> real exec-cli not run: the durin identity control for exec-cli failed"
fi

# Line 1, the positive control for the executor callers: exec-egress (label and SA) reaches the
# mock provider (allow-exec-egress-to-mockprovider, allow-mockprovider-ingress,
# mockprovider-exec-egress) on the one call it is allowed, GET /users/<id>/payment-methods.
# The probe holds no API key, so the mock provider's 401 "invalid api key" envelope is the
# proof that the mesh admitted the call.
DURIN_PM_URL="http://mockprovider.$DURIN_EXEC_SVC:8080/users/user-probe/payment-methods"
egress_ok=0
if [ "$exec_probes_ok" = "1" ] && real_up mockprovider; then
  expect_reached "exec-egress (SA exec-egress, egress: allowed) -> mockprovider:8080 GET /users/user-probe/payment-methods" durin-exec probe-exec-egress probe "$DURIN_PM_URL" 401 "invalid api key" && egress_ok=1
fi
if [ "$egress_ok" = "1" ]; then
  # Line 1a. Layer: istio. mockprovider-exec-egress allows exec-egress GET on payment-methods
  # only. A payout from exec-egress is refused by the sidecar before the app sees it (the app
  # would answer 401, not 403).
  expect_refused istio "exec-egress -> mockprovider:8080 POST /payouts (only GET payment-methods allowed)" durin-exec probe-exec-egress probe "http://mockprovider.$DURIN_EXEC_SVC:8080/payouts" POST
  # Line 1b. Layer: istio. /metrics on the mock provider is for the VictoriaMetrics identity
  # only (mockprovider-metrics). exec-egress passes the NetworkPolicies, so only Istio can
  # refuse it.
  expect_refused istio "exec-egress (not VictoriaMetrics) -> mockprovider:8080 GET /metrics" durin-exec probe-exec-egress probe "http://mockprovider.$DURIN_EXEC_SVC:8080/metrics"
  # Line 2. Layer: np. exec-scripts and exec-cli carry no egress label, so the durin-exec egress
  # default deny drops the call at the source.
  expect_refused np "executor without the egress label (SA executor) -> mockprovider:8080" durin-exec probe-exec-plain probe "$DURIN_PM_URL"
  # Line 3. Layer: istio. The egress label passes both NetworkPolicies, and the mock provider's
  # AuthorizationPolicies name durin, exec-egress and victoriametrics, never SA executor. The
  # path is the one exec-egress may call, so only the principal check can refuse it.
  expect_refused istio "egress label with SA executor -> mockprovider:8080 GET payment-methods (principal is not exec-egress)" durin-exec probe-exec-impostor probe "$DURIN_PM_URL"
  # Line 4. Layer: np. allow-exec-egress-to-mockprovider is exec-egress's only egress rule.
  if real_up exec-cli; then
    expect_refused np "exec-egress -> real exec-cli:8080" durin-exec probe-exec-egress probe "http://exec-cli.$DURIN_EXEC_SVC:8080/ping"
  else
    fail "[np] exec-egress -> real exec-cli not run: the durin identity control for exec-cli failed"
  fi
  if [ "$gateway_ok" = "1" ]; then
    expect_refused np "exec-egress -> durin:8081 (gateway)" durin-exec probe-exec-egress probe http://durin.durin-system.svc.cluster.local:8081/ping
  else
    fail "[np] exec-egress -> durin:8081 not run: the gateway positive control failed"
  fi
  # Line 5. Layer: any, for the same reason as the agent internet probe.
  if [ "$controls_ok" = "1" ]; then
    expect_refused any "exec-egress -> internet $DURIN_INTERNET_URL" durin-exec probe-exec-egress probe "$DURIN_INTERNET_URL"
  else
    fail "[any] exec-egress -> internet not run: the internet positive control failed"
  fi
else
  fail "executor caller refusals not run: exec-egress -> mockprovider:8080 GET payment-methods did not reach the app, so a refusal would prove nothing"
fi

# Line 6. Layer: np. The agent's egress default deny drops every call to durin-exec.
if [ "$gateway_ok" = "1" ]; then
  for t in $DURIN_REAL_EXEC_TARGETS; do
    if real_up "$t"; then
      expect_refused np "agent -> real $t:8080" durin-agents probe-agent probe "http://$t.$DURIN_EXEC_SVC:8080/ping"
    else
      fail "[np] agent -> real $t not run: the durin identity control for $t failed"
    fi
  done
else
  fail "agent -> real executor refusals not run: the gateway positive control failed"
fi
# Layer: mtls (PeerAuthentication STRICT), not an expect_refused call. Any connection reset
# (curl exit 52 or 56, at any speed) counts as the refusal here: durin's inbound sidecar
# demands mTLS and resets a plaintext connection at once, so the reset is fast by design and has
# no timeout shape to check. A fast reset alone cannot tell "mTLS refused" from "nothing
# listening". The positive control above (the agent probe reaches durin:8081 through its sidecar)
# is what proves the listener is up, so a reset here can only be the mTLS rejection.
r=$(probe_curl durin-system probe-plaintext probe http://durin.durin-system.svc.cluster.local:8081/ping)
read -r code secs dns conn rc body <<<"$r"
if [ "$gateway_ok" != "1" ]; then
  fail "[mtls] plaintext check not counted: the gateway positive control failed, so a reset would prove nothing"
elif [ "$rc" = "56" ] || [ "$rc" = "52" ]; then
  pass "[mtls] plaintext (no sidecar) -> durin:8081: refused by strict mTLS (connection reset, curl exit $rc)"
else
  fail "[mtls] plaintext (no sidecar) -> durin:8081 not rejected: $r"
fi

echo "== no Secret in any agent or executor pod spec (selected by label)"
# Real pods only: the probes carry app: agent and app: executor, but they are this script's own
# pods, so they are excluded. When no workflow runs, no real agent pod exists. That is a pass with
# the note "no real pods yet", and the launcher pod-spec suite covers real agent pods.
# The real executors always exist, so no real app=executor pod is a FAIL.
for app in agent executor; do
  pods=$($K get pods -A -l "app=$app,durin-probe!=check-infra" -o json)
  n=$(echo "$pods" | jq '.items | length')
  bad=$(echo "$pods" | jq -r '.items[] | (.metadata.namespace + "/" + .metadata.name) as $p |
    ([.spec.volumes[]? | select(.secret or (((.projected.sources // []) | map(select(.secret)) | length) > 0)) | "volume " + .name]
     + [(.spec.containers + (.spec.initContainers // []))[] | (.envFrom // [])[] | select(.secretRef) | "envFrom " + .secretRef.name]
     + [(.spec.containers + (.spec.initContainers // []))[] | (.env // [])[] | select(.valueFrom.secretKeyRef) | "env " + .name])
    | select(length > 0) | $p + ": " + join(", ")')
  if [ "$n" = "0" ] && [ "$app" = "executor" ]; then
    fail "app=$app: no real pods yet, but the executors must be running (make deploy)"
  elif [ "$n" = "0" ]; then
    pass "app=$app: no real pods yet (probes excluded, nothing to inspect)"
  elif [ -z "$bad" ]; then
    pass "app=$app: $n pod(s), no Secret volume, projected Secret, secretRef or secretKeyRef"
  else
    fail "app=$app pods reference a Secret: $bad"
  fi
done

echo "== VictoriaMetrics"
$K -n durin-obs port-forward svc/victoriametrics "$DURIN_VM_PORT:8428" >/dev/null 2>&1 &
pf_pids="$pf_pids $!"
if wait_port "$DURIN_VM_PORT"; then
  health=""
  for i in $(seq 1 12); do
    health=$(curl -s -m 5 "http://127.0.0.1:$DURIN_VM_PORT/api/v1/targets" | jq -r '[.data.activeTargets[] | select(.labels.job == "durin") | .health] | join(",")' 2>/dev/null || true)
    [ "$health" = "up" ] && break
    sleep 5
  done
  if [ "$health" = "up" ]; then pass "VictoriaMetrics /api/v1/targets: job durin is up"; else fail "VictoriaMetrics /api/v1/targets: job durin health '${health:-none}'"; fi
else
  fail "port-forward to victoriametrics on $DURIN_VM_PORT did not open"
fi

echo "== Grafana"
$K -n durin-obs port-forward svc/grafana "$DURIN_GRAFANA_PORT:3000" >/dev/null 2>&1 &
pf_pids="$pf_pids $!"
G="http://127.0.0.1:$DURIN_GRAFANA_PORT"
if wait_port "$DURIN_GRAFANA_PORT"; then
  db=$(curl -s -m 5 "$G/api/health" | jq -r '.database // empty' 2>/dev/null || true)
  if [ "$db" = "ok" ]; then pass "Grafana /api/health: database ok"; else fail "Grafana /api/health: database '${db:-no answer}'"; fi
  # Lookup order: anonymous datasource by uid, then anonymous frontend settings, then the image's
  # default admin login (local fallback only, never in a manifest).
  code=$(curl -s -m 5 -o /dev/null -w '%{http_code}' "$G/api/datasources/uid/victoriametrics")
  if [ "$code" = "200" ]; then
    pass "Grafana datasource uid victoriametrics exists (anonymous GET /api/datasources/uid/victoriametrics)"
  elif curl -s -m 5 "$G/api/frontend/settings" | jq -e '[.datasources[] | .uid] | index("victoriametrics")' >/dev/null 2>&1; then
    pass "Grafana datasource uid victoriametrics exists (anonymous /api/frontend/settings; /api/datasources/uid gave $code)"
  elif [ "$(curl -s -m 5 -o /dev/null -w '%{http_code}' -u admin:admin "$G/api/datasources/uid/victoriametrics")" = "200" ]; then
    pass "Grafana datasource uid victoriametrics exists (fallback: image default admin login, local only)"
  else
    fail "Grafana datasource uid victoriametrics not found by any lookup path (uid lookup gave $code)"
  fi
  up=$(curl -s -m 10 "$G/api/datasources/proxy/uid/victoriametrics/api/v1/query?query=up%7Bjob%3D%22durin%22%7D" | jq -r '.data.result[0].value[1] // empty' 2>/dev/null || true)
  if [ "$up" = "1" ]; then pass "Grafana queries VictoriaMetrics through the mesh: up{job=\"durin\"} = 1"; else fail "Grafana datasource query up{job=\"durin\"} gave '${up:-no answer}'"; fi
else
  fail "port-forward to grafana on $DURIN_GRAFANA_PORT did not open"
fi

echo "== Temporal"
th=$($K -n durin-system exec deploy/temporal -c temporal -- temporal operator cluster health --address temporal.durin-system.svc.cluster.local:7233 2>/dev/null | tr -d '\r' || true)
if [ "$th" = "SERVING" ]; then pass "Temporal frontend temporal:7233 answers: SERVING"; else fail "Temporal health: '${th:-no answer}'"; fi

echo "check-infra: $passed passed, $failed failed"
if [ "$failed" != "0" ]; then
  echo "check-infra: FAIL"
  exit 1
fi
echo "check-infra: PASS"
exit 0
