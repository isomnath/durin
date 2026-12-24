---
name: bash
description: "Write bash scripts under scripts/ that back the make targets: strict mode, bash 3.2 compatibility, validated input, secrets kept off command lines, exit traps, explicit kube context and PASS or FAIL output. Use for any shell script work."
---

# Bash

This skill covers the scripts that make targets call. Use the `makefile` skill for the targets themselves.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/shell-scripting-principles.md`: It gives the rules for shape, input, secrets, cleanup and output.
- `.claude/principles/makefile-principles.md`: It explains how a target hands work and variables to a script.
- `.claude/principles/security-first-principles.md`: It gives the secret-handling rules.

## Procedure

1. Start with `#!/usr/bin/env bash` and a header comment that states the purpose, the usage, what the script changes and what it never touches.
2. Use `set -euo pipefail` for a script that performs steps. Use `set -uo pipefail` for a script that runs many checks and must report all of them.
3. Change to the repository root with `cd "$(dirname "$0")/.." || exit 1` before any other work.
4. Write for bash 3.2. Use parallel indexed arrays in place of associative arrays, and a `while read` loop in place of `mapfile`.
5. Validate every input from the environment with a `case` list or an anchored pattern before any call, and fail with a message that says nothing was changed.
6. Define the kubectl command once, as `kubectl --context kind-durin`, and use that variable for every call.
7. Keep secrets off command lines. Pass them by file path, through `awk` with `ENVIRON`, with `curl -H @file` or with `grep -qF -f file`.
8. Create temporary files in a `mktemp -d` directory under `umask 077`, and remove the directory in a `trap cleanup EXIT`.
9. Delete leftovers from an earlier run before starting, and select them by an exact label.
10. Restore any global state the script changes. For example, record the current kubeconfig context before `kind create cluster` and restore it on exit.
11. Wait with `kubectl rollout status --timeout` or `kubectl wait --timeout`. Do not use `sleep` to wait for readiness.
12. In a check script, define `pass` and `fail` functions that print `PASS` or `FAIL` lines and count them, and exit non-zero when the fail count is above zero.
13. Prefix progress lines with the script name.
14. Run `shellcheck` on the script when it is installed, and run `bash -n` on it in any case.

## Checklist before you report done

- [ ] The script runs from any directory and under `/bin/bash` on macOS.
- [ ] No input reaches a command before it is validated, and `eval` is not used on input.
- [ ] No secret appears in an argument, in output or in a saved log.
- [ ] Everything temporary is removed on success and on failure.
- [ ] Every kubectl and istioctl call names the context.
- [ ] A failed check gives a non-zero exit.
