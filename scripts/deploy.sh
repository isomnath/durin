#!/usr/bin/env bash
# Deploys the durin workload into kind-durin (make deploy). Runs after setup-local-infra and
# make images. It depends on no other make target.
# 1. ConfigMap durin-config from the git-ignored config.yaml (flat UPPER_SNAKE keys as env).
# 2. Secret durin-secrets from the git-ignored secrets.yaml, by file path only: the value is
#    never on a command line, in output or in a manifest. Both Secrets go in
#    with server-side apply (apply_secret), so no last-applied-configuration annotation holds
#    a base64 copy of the value.
# 3. ConfigMap durin-policy (key policy.yaml) from policy/policy.yaml when that file exists,
#    else a skip line. durin mounts it, optional, at /etc/durin-policy.
#    Then ConfigMap durin-fake-scripts from the top-level policy/fake-scripts/*.yaml only,
#    one key per file, created even when there is no file. durin mounts it read-only at /etc/durin-fake-scripts, the default
#    MODELROUTER_FAKE_SCRIPTS_DIR.
# 4. The durin ServiceAccount, TokenReview ClusterRoleBinding, Deployment and Service
#    (deploy/k8s/durin.yaml), then the agent launcher Role and RoleBinding in durin-agents
#    (deploy/k8s/agent-launcher-rbac.yaml).
# 5. A rollout restart, so a rebuilt durin:dev, a new config or a new secret takes effect,
#    then wait for the rollout.
# 6. Secret mockprovider-api-key in durin-exec, holding only
#    MOCKPROVIDER_API_KEY. awk reads it from secrets.yaml by file path into a 0600 temp file,
#    quotes stripped and no trailing newline, and kubectl reads that file (--from-file). The
#    value is never on a command line, in output or in a manifest. The temp files are removed
#    on exit. The awk parse is not a YAML parser: a value it reads differently from the
#    mock provider's yaml.Unmarshal fails closed (the provider rejects every key), it never
#    opens access.
# 7. deploy/k8s/mockprovider.yaml when it exists and mockprovider:dev is loaded, and
#    deploy/k8s/executors.yaml when it exists and exec-scripts:dev, exec-cli:dev and
#    exec-egress:dev are all loaded. Else a skip line. Each applied workload is
#    restarted, so a rebuilt image or a new key takes effect, and its rollout is awaited.
# Optional overrides, used by make demo. Both are checked first,
# so a bad value fails before any file check or cluster change. Empty or unset means none.
# - DURIN_MODELROUTER_MODE: exactly default or fake. Replaces MODELROUTER_MODE in the
#   generated durin-config ConfigMap only. The primary, the secondary and the token limit
#   always come from config.yaml.
# - DURIN_KILL_ANTHROPIC_KEY: exactly 1. The generated durin-secrets Secret gets the literal
#   killed-by-make-demo as ANTHROPIC_API_KEY, from a 0600 temp copy of secrets.yaml.
# Neither edits config.yaml or secrets.yaml, and no value is printed.
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1

DURIN_MODE_OVERRIDE="${DURIN_MODELROUTER_MODE:-}"
case "$DURIN_MODE_OVERRIDE" in
  "" | default | fake) ;;
  *)
    echo "deploy: FAIL, DURIN_MODELROUTER_MODE must be exactly default or fake. Nothing was changed."
    exit 1
    ;;
esac
DURIN_KILL_KEY="${DURIN_KILL_ANTHROPIC_KEY:-}"
case "$DURIN_KILL_KEY" in
  "" | 1) ;;
  *)
    echo "deploy: FAIL, DURIN_KILL_ANTHROPIC_KEY must be 1 or unset. Nothing was changed."
    exit 1
    ;;
esac
DURIN_KILLED_ANTHROPIC_KEY=killed-by-make-demo

DURIN_KUBECTL="kubectl --context kind-durin"
DURIN_NS=durin-system
DURIN_EXEC_NS=durin-exec
DURIN_TIMEOUT=180s

for f in config.yaml secrets.yaml; do
  if [ ! -f "$f" ]; then
    echo "deploy: FAIL, $f is missing; run make copy-config first"
    exit 1
  fi
done

if ! kind get clusters 2>/dev/null | grep -qx durin; then
  echo "deploy: FAIL, kind cluster durin is not running; run make up"
  exit 1
fi
# image_loaded <name>: true if <name>:dev is loaded into the kind node.
image_loaded() {
  docker exec durin-control-plane crictl inspecti "docker.io/library/$1:dev" >/dev/null 2>&1
}

if ! image_loaded durin; then
  echo "deploy: FAIL, image durin:dev is not loaded into kind cluster durin; run make images"
  exit 1
fi

# One trap for every temp file: a second trap call would replace the first.
umask 077
DURIN_ENV_FILE=$(mktemp)
DURIN_MOCKPROVIDER_KEY_FILE=$(mktemp)
DURIN_SECRETS_FILE=$(mktemp)
trap 'rm -f "$DURIN_ENV_FILE" "$DURIN_ENV_FILE.tmp" "$DURIN_MOCKPROVIDER_KEY_FILE" "$DURIN_SECRETS_FILE"' EXIT
chmod 600 "$DURIN_ENV_FILE" "$DURIN_MOCKPROVIDER_KEY_FILE" "$DURIN_SECRETS_FILE"

# apply_secret <namespace> <name> <from-file arg>: creates or refreshes a Secret with
# server-side apply under the field manager durin-deploy, which owns these Secrets alone
# (--force-conflicts takes over fields from an earlier client-side apply). Server-side apply
# writes no kubectl.kubernetes.io/last-applied-configuration annotation. One left by an older
# client-side apply is removed, and the script fails if it is still there. Every kubectl output
# goes to /dev/null, and jq -e prints nothing, so the value never reaches the terminal.
DURIN_LAST_APPLIED=kubectl.kubernetes.io/last-applied-configuration
# has_last_applied <namespace> <name>: true if the Secret carries the annotation. A failed read
# stops the script, so an unreadable Secret never counts as clean.
has_last_applied() {
  local json
  if ! json=$($DURIN_KUBECTL -n "$1" get secret "$2" -o json 2>/dev/null); then
    echo "deploy: FAIL, cannot read Secret $1/$2 to check for $DURIN_LAST_APPLIED"
    exit 1
  fi
  printf '%s' "$json" | jq -e --arg k "$DURIN_LAST_APPLIED" '.metadata.annotations[$k] != null' >/dev/null
}
apply_secret() {
  local ns=$1 name=$2 from=$3
  $DURIN_KUBECTL -n "$ns" create secret generic "$name" "$from" --dry-run=client -o yaml \
    | $DURIN_KUBECTL apply --server-side --field-manager=durin-deploy --force-conflicts -f - >/dev/null
  if has_last_applied "$ns" "$name"; then
    $DURIN_KUBECTL -n "$ns" annotate secret "$name" "$DURIN_LAST_APPLIED-" >/dev/null
  fi
  if has_last_applied "$ns" "$name"; then
    echo "deploy: FAIL, Secret $ns/$name still carries $DURIN_LAST_APPLIED"
    exit 1
  fi
  echo "deploy: Secret $ns/$name applied server-side, no $DURIN_LAST_APPLIED annotation"
}

# config.yaml holds flat KEY: value lines only. Turn them into KEY=value, dropping quotes.
awk '
  /^[A-Z][A-Z0-9_]*:/ {
    key = $0; sub(/:.*/, "", key)
    val = $0; sub(/^[^:]*:[ \t]*/, "", val); sub(/[ \t]+#.*$/, "", val)
    gsub(/^["\047]|["\047]$/, "", val)
    print key "=" val
  }
' config.yaml > "$DURIN_ENV_FILE"

# Drop every MODELROUTER_MODE line and append the override, so the key is set once
# even when config.yaml lacks it. The value is one of the two checked constants above.
if [ -n "$DURIN_MODE_OVERRIDE" ]; then
  awk -v v="$DURIN_MODE_OVERRIDE" '
    !/^MODELROUTER_MODE=/ { print }
    END { print "MODELROUTER_MODE=" v }
  ' "$DURIN_ENV_FILE" > "$DURIN_ENV_FILE.tmp"
  mv "$DURIN_ENV_FILE.tmp" "$DURIN_ENV_FILE"
  echo "deploy: MODELROUTER_MODE in durin-config is overridden by DURIN_MODELROUTER_MODE (config.yaml unchanged)"
fi

echo "deploy: creating or refreshing ConfigMap durin-config from config.yaml..."
$DURIN_KUBECTL -n "$DURIN_NS" create configmap durin-config --from-env-file="$DURIN_ENV_FILE" \
  --dry-run=client -o yaml | $DURIN_KUBECTL apply -f -

# With DURIN_KILL_ANTHROPIC_KEY=1 the Secret is built from a 0600 temp copy of
# secrets.yaml whose ANTHROPIC_API_KEY line holds the literal (appended when the key is absent).
# Every other line is copied unchanged. awk writes only into the temp file, nothing is printed.
DURIN_SECRETS_SOURCE=secrets.yaml
if [ "$DURIN_KILL_KEY" = "1" ]; then
  awk -v v="$DURIN_KILLED_ANTHROPIC_KEY" '
    /^ANTHROPIC_API_KEY:/ { if (!done) print "ANTHROPIC_API_KEY: \"" v "\""; done = 1; next }
    { print }
    END { if (!done) print "ANTHROPIC_API_KEY: \"" v "\"" }
  ' secrets.yaml > "$DURIN_SECRETS_FILE"
  DURIN_SECRETS_SOURCE="$DURIN_SECRETS_FILE"
  echo "deploy: ANTHROPIC_API_KEY in durin-secrets is replaced by the kill-key literal (secrets.yaml unchanged)"
fi

echo "deploy: creating or refreshing Secret durin-secrets from secrets.yaml (by file path)..."
apply_secret "$DURIN_NS" durin-secrets --from-file=secrets.yaml="$DURIN_SECRETS_SOURCE"

DURIN_POLICY_FILE=policy/policy.yaml
if [ -f "$DURIN_POLICY_FILE" ]; then
  echo "deploy: creating or refreshing ConfigMap durin-policy from $DURIN_POLICY_FILE..."
  $DURIN_KUBECTL -n "$DURIN_NS" create configmap durin-policy --from-file=policy.yaml="$DURIN_POLICY_FILE" \
    --dry-run=client -o yaml | $DURIN_KUBECTL apply -f -
else
  echo "deploy: skipping ConfigMap durin-policy, $DURIN_POLICY_FILE does not exist"
fi

# One --from-file=<name>=<path> per top-level yaml file, so a subdirectory or any other file is
# never packed. An unmatched glob stays literal, hence the -f test. The ${a[@]+...} form keeps
# an empty array safe under set -u on bash 3.2.
DURIN_FAKE_SCRIPTS_DIR=policy/fake-scripts
DURIN_FAKE_SCRIPTS_ARGS=()
for f in "$DURIN_FAKE_SCRIPTS_DIR"/*.yaml; do
  [ -f "$f" ] || continue
  DURIN_FAKE_SCRIPTS_ARGS+=("--from-file=$(basename "$f")=$f")
done
echo "deploy: creating or refreshing ConfigMap durin-fake-scripts from ${#DURIN_FAKE_SCRIPTS_ARGS[@]} file(s) in $DURIN_FAKE_SCRIPTS_DIR/*.yaml..."
$DURIN_KUBECTL -n "$DURIN_NS" create configmap durin-fake-scripts \
  ${DURIN_FAKE_SCRIPTS_ARGS[@]+"${DURIN_FAKE_SCRIPTS_ARGS[@]}"} \
  --dry-run=client -o yaml | $DURIN_KUBECTL apply -f -

echo "deploy: applying the durin workload..."
$DURIN_KUBECTL apply -f deploy/k8s/durin.yaml

echo "deploy: applying the agent launcher Role and RoleBinding in durin-agents..."
$DURIN_KUBECTL apply -f deploy/k8s/agent-launcher-rbac.yaml

echo "deploy: restarting durin so the current image, config, secret and policy take effect..."
$DURIN_KUBECTL -n "$DURIN_NS" rollout restart deploy/durin

echo "deploy: waiting for the durin rollout..."
$DURIN_KUBECTL -n "$DURIN_NS" rollout status deploy/durin --timeout="$DURIN_TIMEOUT"

# The value of MOCKPROVIDER_API_KEY goes from secrets.yaml straight into the temp file: awk
# prints it there with printf "%s" (no newline), and nothing echoes it. The provider compares
# the key byte for byte, so the quotes of the YAML value are stripped.
awk '
  /^MOCKPROVIDER_API_KEY:/ {
    val = $0; sub(/^[^:]*:[ \t]*/, "", val); sub(/[ \t]+#.*$/, "", val); sub(/[ \t]+$/, "", val)
    if (val ~ /^".*"$/ || val ~ /^\047.*\047$/) { val = substr(val, 2, length(val) - 2) }
    printf "%s", val
    exit
  }
' secrets.yaml > "$DURIN_MOCKPROVIDER_KEY_FILE"
if [ ! -s "$DURIN_MOCKPROVIDER_KEY_FILE" ]; then
  echo "deploy: FAIL, secrets.yaml has no MOCKPROVIDER_API_KEY value; run FORCE=1 make copy-config"
  exit 1
fi

echo "deploy: creating or refreshing Secret mockprovider-api-key in $DURIN_EXEC_NS from secrets.yaml (by file path)..."
apply_secret "$DURIN_EXEC_NS" mockprovider-api-key --from-file=MOCKPROVIDER_API_KEY="$DURIN_MOCKPROVIDER_KEY_FILE"

# apply_workload <manifest> <deployments> <images>: applies the manifest when it exists and every
# image is loaded, then restarts each Deployment and waits for its rollout. Else a skip line.
apply_workload() {
  local manifest=$1 deployments=$2 images=$3 img d missing=""
  if [ ! -f "$manifest" ]; then
    echo "deploy: skipping $manifest, it does not exist"
    return 0
  fi
  for img in $images; do
    image_loaded "$img" || missing="$missing $img:dev"
  done
  if [ -n "$missing" ]; then
    echo "deploy: skipping $manifest, not loaded into kind cluster durin:$missing (run make images)"
    return 0
  fi
  echo "deploy: applying $manifest..."
  $DURIN_KUBECTL apply -f "$manifest"
  for d in $deployments; do
    echo "deploy: restarting $DURIN_EXEC_NS/$d so the current image and Secret take effect..."
    $DURIN_KUBECTL -n "$DURIN_EXEC_NS" rollout restart "deploy/$d"
  done
  for d in $deployments; do
    echo "deploy: waiting for the $DURIN_EXEC_NS/$d rollout..."
    $DURIN_KUBECTL -n "$DURIN_EXEC_NS" rollout status "deploy/$d" --timeout="$DURIN_TIMEOUT"
  done
}

apply_workload deploy/k8s/mockprovider.yaml mockprovider mockprovider
apply_workload deploy/k8s/executors.yaml "exec-scripts exec-cli exec-egress" "exec-scripts exec-cli exec-egress"

echo "deploy: ready"
