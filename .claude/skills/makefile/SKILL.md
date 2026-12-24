---
name: makefile
description: "Write and maintain make targets under mk/ for GNU Make 3.81: one-command bring-up, test, demo and teardown, with phony, idempotent targets and scripts for anything long. Use for any Makefile or scripts/ work."
---

# Makefile

This skill covers the repository's command surface. The root `Makefile` only includes `mk/*.mk`.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/makefile-principles.md`: It gives the rules for portable, idempotent and documented targets.

## Procedure

1. Add targets to the topic file under `mk/` that owns the area. The files today are `go.mk` for Go build and test, `infra.mk` for the cluster, the images, the infra probes, the model mode and the demo, `test.mk` for the safety and durability suites, `fixtures.mk` for test fixtures, and `obs.mk` for the audit, status, UI and receipts targets. Create a new topic file when a new area appears.
2. Start each topic file with a comment that names its owner and states that it is GNU Make 3.81 compatible.
3. Write for GNU Make 3.81. Do not use `.ONESHELL`, `&:` grouped targets, the `file` function, `.RECIPEPREFIX` or `undefine`.
4. Declare each non-file target in `.PHONY`, and put a comment above it that says what it does and whether it changes the cluster or only reads it.
5. Start each recipe with an `@echo` line that says what is about to happen, and keep the real work in one script call.
6. Call scripts by absolute path from the repository root, in the form `cd "$(CURDIR)" || exit 1` followed by `bash "$(CURDIR)/scripts/<name>.sh"`.
7. Treat every command-line variable as untrusted. Pin it with `override NAME := $(value NAME)` inside an `ifneq ($(origin NAME),undefined)` block, export it, read it in the recipe as `$$NAME`, and check its pattern in the script.
8. Write a target whose work is not built yet as a stub that prints a line and exits non-zero. Print a skip line for an optional part that is absent.
9. When order matters, call `$(MAKE) <target>` in sequence inside the recipe, so that the order holds under `make -j`.
10. Give every setup target a teardown target that fails when anything is left behind.
11. Move any recipe longer than a few lines into a script under `scripts/`, written as the `bash` skill describes.
12. Join dependent shell commands with `&&`, because each recipe line runs in its own shell.
13. Use `?=` for variables a user may override, and fail early with a clear message when a required one is missing.
14. Pass `--context kind-durin` in every target that calls kubectl or istioctl.
15. Make each target safe to run twice.
16. Test a new target from a cold state with `make -n <target>` first and then for real.

## Checklist before you report done

- [ ] Each new target is phony, documented and idempotent.
- [ ] No recipe prints a secret.
- [ ] The target works with `/usr/bin/make` on macOS.
- [ ] No recipe splices a command-line variable into its text.
- [ ] No stub exits zero.
- [ ] A failing check exits non-zero.
