---
name: githubci
description: "Write GitHub Actions workflows that run the repository's make targets: lint, test with the race detector, build and image checks, with pinned actions and least-privilege tokens. Use for any CI pipeline work."
---

# Githubci

This skill covers continuous integration on GitHub Actions.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/ci-pipeline-principles.md`: It gives the rules for fast, hermetic and safe pipelines.
- `.claude/principles/makefile-principles.md`: It explains why CI calls make targets and holds no logic of its own.
- `.claude/principles/security-first-principles.md`: It gives the least-privilege and secret-handling rules.

## Procedure

1. Put workflows under `.github/workflows/`, and trigger them on pull requests and on pushes to the main branch.
2. Set `permissions: contents: read` at the top of the workflow, and widen it per job only when a job needs more.
3. Pin every third-party action to a full commit SHA, with the version in a comment.
4. Set up Go with `go-version-file: go.mod`, and cache modules and the build cache keyed on `go.sum`.
5. Run `make setup` first, because it installs goimports and staticcheck.
6. Order the jobs to fail fast: `make fmt vet lint` first, then `make test`, then `make compile`, then any integration job.
7. Call make targets only. If a step needs logic, add a make target for it.
8. Pass any pull request text to a script through `env`, never by interpolating it into `run`.
9. Give every job a `timeout-minutes`, and add a `concurrency` group that cancels older runs on the same ref.
10. Upload test output and coverage as artifacts.
11. Never push or enable a workflow that uses secrets without Som's explicit approval.

## Checklist before you report done

- [ ] The workflow passes on a clean branch and fails on a deliberate lint or test error.
- [ ] No action is referenced by a mutable tag.
- [ ] No secret is echoed, and no untrusted input reaches a shell unquoted.
- [ ] Every step is a make target that also works locally.
