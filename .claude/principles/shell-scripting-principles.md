# Shell scripting principles

Scripts carry the real work behind the make targets. They create clusters, handle secrets and decide whether a gate run passes, so they are held to the same standard as product code.

## Shape

1. A script starts with a header comment that states what it does, how it is called, what it changes and what it never touches.
2. A script that performs steps starts with `set -euo pipefail`, so that the first failure stops it.
3. A script that runs many checks uses `set -uo pipefail` without `-e`. It records each failure, runs the remaining checks and exits non-zero at the end.
4. A cleanup script tolerates every error and always exits zero, so that it is safe to run when there is nothing to clean.
5. A script changes to the repository root with `cd "$(dirname "$0")/.."` before it does anything, so that it works from any directory.
6. Scripts run on the default macOS bash, which is version 3.2. Do not use associative arrays, `mapfile` or other features of later versions.

## Input

7. Every value from the environment or the command line is untrusted. Check it against an exact pattern or a `case` list before any other work, and fail with a message that says nothing was changed.
8. Never use `eval` on input. Never build a selector, a path or a command from a value that has not been checked.
9. A script that takes a mode flag accepts only the listed values and rejects everything else.

## Secrets

10. A secret value is never placed on a command line, because the process list shows it.
11. Pass a secret by file path, or through the environment into a tool that reads the environment, such as `awk` with `ENVIRON`.
12. Write secret files with `umask 077` and mode `0600`, keep temporary copies in a `mktemp` directory, and remove them in an exit trap.
13. Send a secret header with `curl -H @file`, and search for a secret with `grep -qF -f file`, so that the value is never an argument.
14. Never print a secret. Mask it in any output that is shown or saved.

## Cleanup and safety

15. Anything a script creates temporarily is removed in a `trap ... EXIT`, so that it is removed on failure too.
16. A script deletes leftovers from an earlier run before it starts, so that a crashed run does not poison the next one.
17. Select what to delete by an exact label or an exact name. Never delete by a name substring.
18. A script restores any global state it changed, such as the current kubeconfig context.
19. Every kubectl and istioctl call passes the context explicitly. Keep the command and its context in one variable and use that variable everywhere.
20. A script waits on a condition with a timeout, such as `rollout status --timeout`. It does not sleep for a guessed time.

## Output

21. A check prints one `PASS` or `FAIL` line per check, counts both, and exits non-zero when any check failed.
22. A failure line says what was expected and what was seen.
23. Progress lines are prefixed with the script name, so that interleaved output can be read.
