#!/usr/bin/env bash
# Creates the git-ignored config.yaml and secrets.yaml from the committed samples (make copy-config).
# - An existing real file is kept unless FORCE=1.
# - If ANTHROPIC_API_KEY is set, it is written into secrets.yaml only. awk reads it through
#   ENVIRON, so the value is never echoed, logged or placed on any command line.
set -euo pipefail
cd "$(dirname "$0")/.." || exit 1
umask 077

CONFIG_SAMPLE=config.sample.yaml
CONFIG_FILE=config.yaml
SECRETS_SAMPLE=secrets.example.yaml
SECRETS_FILE=secrets.yaml

# keep_existing <file>: true (and prints a skip line) when <file> exists and FORCE is not 1.
keep_existing() {
  if [[ -f "$1" && "${FORCE:-}" != "1" ]]; then
    echo "copy-config: $1 exists, keeping it (FORCE=1 to overwrite)"
    return 0
  fi
  return 1
}

if ! keep_existing "$CONFIG_FILE"; then
  cp "$CONFIG_SAMPLE" "$CONFIG_FILE"
  echo "copy-config: wrote $CONFIG_FILE from $CONFIG_SAMPLE"
fi

if ! keep_existing "$SECRETS_FILE"; then
  if [[ -n "${ANTHROPIC_API_KEY:-}" ]]; then
    # The key's value only ever travels through the environment into awk.
    if ! awk '
      /^ANTHROPIC_API_KEY:/ {
        v = ENVIRON["ANTHROPIC_API_KEY"]
        if (v !~ /^[A-Za-z0-9_-]+$/) { bad = 1; exit 4 }
        print "ANTHROPIC_API_KEY: \"" v "\""
        found = 1
        next
      }
      { print }
      END { if (bad) exit 4; if (!found) exit 3 }
    ' "$SECRETS_SAMPLE" > "$SECRETS_FILE"; then
      rm -f "$SECRETS_FILE"
      echo "copy-config: FAIL, could not write ANTHROPIC_API_KEY into $SECRETS_FILE (unexpected characters or no key line in $SECRETS_SAMPLE)"
      exit 1
    fi
    echo "copy-config: wrote $SECRETS_FILE from $SECRETS_SAMPLE, ANTHROPIC_API_KEY taken from the environment"
  else
    cp "$SECRETS_SAMPLE" "$SECRETS_FILE"
    echo "copy-config: wrote $SECRETS_FILE from $SECRETS_SAMPLE, ANTHROPIC_API_KEY not set (dummy value kept; calls routed to anthropic will fail until it is set, router mode fake needs no key)"
  fi
  chmod 600 "$SECRETS_FILE"
fi
