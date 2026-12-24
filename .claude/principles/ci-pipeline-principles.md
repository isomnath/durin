# CI pipeline principles

Continuous integration exists to give a fast, trustworthy answer to one question: is this commit safe to merge?

1. CI runs the same make targets that a developer runs. There is no logic that lives only in the pipeline.
2. The pipeline fails fast. Formatting, vetting and linting run first, then unit tests, then the build, then the slower integration checks.
3. A pipeline run is hermetic. Tool versions are pinned, the Go version comes from `go.mod`, and third-party actions are pinned to a commit SHA.
4. The workflow token has the least permission that works. Set `permissions` explicitly, and start from read-only.
5. Secrets are never printed and never exposed to workflows triggered by forks.
6. Untrusted input, such as a pull request title or a branch name, is never interpolated into a shell command. Pass it through an environment variable.
7. Caches speed the run up and never change its result. The module cache and the build cache are keyed on `go.sum`.
8. Tests run with the race detector.
9. A red main branch is fixed before anything else merges.
10. A flaky job is treated as a failing job. It is fixed or removed, and it is not retried until it passes.
11. Every job has a timeout, and a newer run on the same branch cancels the older one.
12. The pipeline produces evidence. Test output and coverage are kept as artifacts.
