---
name: temporal
description: "Write Temporal workflows, activities, signals, updates and queries in Go, with deterministic workflow code, idempotent activities, retry and timeout policies and replay-safe changes. Use for any durable workflow work."
---

# Temporal

This skill covers durable orchestration with the Temporal Go SDK.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/temporal-workflow-patterns.md`: It gives the determinism rules and the signal, update, query and activity patterns.
- `.claude/principles/durable-execution-principles.md`: It gives the engine-independent rules for idempotency, retries and bounded work.
- `.claude/principles/concurrency-patterns.md`: It gives the context and goroutine rules that activities follow.
- `.claude/principles/error-handling.md`: It says which errors are retried and which are not.

## Procedure

1. Keep workflow code deterministic. Use `workflow.Now`, `workflow.Go` and workflow channels, and do no I/O.
2. Put every side effect in an activity. Make each activity idempotent, and pass it an idempotency key derived from the workflow.
3. Derive the workflow ID from the business key of the request. Set the ID reuse and conflict policies so that a duplicate joins the running execution and a completed one is not rerun.
4. Set a start-to-close timeout and a retry policy on every activity. Add a heartbeat timeout to long activities and call `RecordHeartbeat`.
5. Return `temporal.NewNonRetryableApplicationError` for permanent failures, so that they are not retried.
6. Use signals for one-way external events, updates for validated requests that return a result, and queries for read-only state.
7. Run the cleanup activity on every end of the workflow, the failed ends included.
8. Bound every loop by step count, duration and spend.
9. Keep large payloads out of history.
10. Test workflows with the `testsuite` environment and mocked activities, inside a testify suite.

## Checklist before you report done

- [ ] No workflow function uses `time.Now`, `rand`, a native goroutine or a direct network call.
- [ ] Every activity has timeouts, a retry policy and an idempotent effect.
- [ ] A duplicate start request is shown by a test to join and not to rerun.
- [ ] A worker killed mid-task is shown to end in a resumed, completed run.
- [ ] Every loop has a bound.
