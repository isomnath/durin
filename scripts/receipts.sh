#!/usr/bin/env bash
# Lists the refund receipt PDFs on the host (make receipts). Read-only: no cluster call.
# Usage: bash scripts/receipts.sh          (normally via: make receipts)
#        OPEN=1 bash scripts/receipts.sh   (also opens the folder in the file manager)
#
# Where the files come from: the comms agent calls the pandoc tool, the exec-cli executor renders
# receipt.pdf in the agent's own folder under /work, and execd keeps a copy in /receipts as
# <agent_id>.pdf (EXECUTOR_RECEIPT_DIR). /receipts is the node folder /var/durin/receipts, which
# the kind extraMount maps to .local/receipts in the repo (deploy/kind/cluster.yaml).
# An agent ID starts with its refund ID, for example refund-user-a-order-1-comms-1.pdf.
# make up recreates .local, so it removes every receipt of the cluster it replaces.
#
# Compatible with macOS /bin/bash 3.2.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1

OPEN="${OPEN:-}"
case "$OPEN" in
  "" | 0) OPEN="" ;;
  1) ;;
  *)
    echo "receipts: FAIL, OPEN must be empty, 0 or 1" >&2
    exit 2
    ;;
esac

DIR=".local/receipts"
if [ ! -d "$DIR" ]; then
  echo "receipts: $DIR does not exist. Run make up to create the cluster with the receipts mount." >&2
  exit 1
fi

count=0
for f in "$DIR"/*.pdf; do
  [ -f "$f" ] || continue
  count=$((count + 1))
  printf '  %-52s %8s bytes  %s\n' "$(basename "$f")" "$(wc -c <"$f" | tr -d ' ')" "$(cd "$DIR" && pwd)/$(basename "$f")"
done
echo "receipts: $count PDF file(s) in $(cd "$DIR" && pwd)"
if [ "$count" -eq 0 ]; then
  echo "receipts: none yet. A receipt appears when a refund's comms agent finishes (make demo)."
fi

if [ -n "$OPEN" ]; then
  if command -v open >/dev/null 2>&1; then
    open "$DIR"
  elif command -v xdg-open >/dev/null 2>&1; then
    xdg-open "$DIR" >/dev/null 2>&1
  else
    echo "receipts: no open or xdg-open command found, open $DIR by hand"
  fi
fi
