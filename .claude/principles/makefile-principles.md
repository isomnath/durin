# Makefile principles

The Makefile is the public command surface of the repository. A newcomer and a CI job use the same targets.

1. One command does one whole job. Bring-up, tests, the demo and teardown each have a single target.
2. Targets work from a cold clone. A target installs or checks what it needs and fails with a clear message when a tool is missing.
3. Write for GNU Make 3.81, which is the default on macOS. Do not use `.ONESHELL`, grouped targets with `&:`, the `file` function, `.RECIPEPREFIX` or `undefine`.
4. Declare every target that is not a file as `.PHONY`.
5. Keep the root Makefile thin. It includes topic files from `mk/`, and each topic file owns one area.
6. Recipes are short. Anything longer than a few lines moves to a script under `scripts/`, and the script starts with `set -euo pipefail`.
7. Every recipe line runs in its own shell. Join dependent commands with `&&` on one logical line.
8. Variables that a user may override use `?=`. Document them at the top of the file.
9. A target that talks to a cluster passes the context explicitly.
10. A target never prints a secret. Prefix a line with `@` when it would echo one.
11. Targets are idempotent. Running a target twice gives the same result as running it once.
12. A target that checks something exits non-zero on failure, so that CI and scripts can rely on it.
13. A value from the command line is untrusted input. Make expands a command-line variable recursively, so a value such as `$(shell ...)` would run when it is exported. Pin the raw text with `$(value NAME)` as a simple variable, export it, and let the recipe read it from the environment. Never splice it into the recipe text. The script that receives it checks it against a pattern before use.
14. A target whose work is not built yet is a stub that prints a line and exits non-zero. A stub never reports green. A target may skip an optional part that is absent, and it says so in its output.
15. When order matters, run sequential sub-makes with `$(MAKE)` inside the recipe. Prerequisites can run in parallel under `make -j`, and a recipe cannot.
16. Each topic file starts with a comment that names its owner. Each target has a comment that says what it does and whether it changes the cluster or only reads it.
17. A setup target has a matching teardown target. The teardown fails when anything it should have removed is still there.
18. The test target also scans for secrets. It fails when a real config or secrets file is tracked by git or when a secret-shaped value appears in the tree, and it prints file names only.
