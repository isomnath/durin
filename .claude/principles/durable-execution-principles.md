# Durable execution principles

A durable system finishes what it started, exactly as intended, even when processes, pods and nodes die in the middle. These rules are independent of any workflow engine. The Temporal-specific rules are in `temporal-workflow-patterns.md`.

1. Assume every process dies at the worst moment. Design each step so that the system can recover from a crash immediately before it, during it and immediately after it.
2. State lives outside the process. A worker holds nothing that cannot be rebuilt from the durable record.
3. Delivery is at least once, so every side effect is idempotent. A step that runs twice has the same result as a step that runs once.
4. An idempotency key is derived from the business identity of the request, not generated at random on each attempt. The same request always produces the same key.
5. A duplicate request joins the work already in progress or returns the stored result. It never starts a second run.
6. Completed work is never repeated. The record of completion is written durably before the result is reported.
7. Separate deciding from doing. Orchestration logic is deterministic and replayable. All I/O happens in steps that can be retried.
8. Every step has a timeout. A step with no timeout can hang forever and take its caller with it.
9. Retries are bounded and backed off with jitter. An error is classified as retryable or permanent, and a permanent error is not retried.
10. A long step reports progress with heartbeats, so that a dead worker is detected quickly and the step is rescheduled.
11. Waiting costs nothing. A unit of work that waits on a human or a timer holds no process, no pod and no connection.
12. Cancellation is a first-class path. A cancelled unit stops its children, releases its resources and records why it stopped.
13. Cleanup is itself durable. Resources created by a unit of work are released by a compensating step that also survives a crash.
14. A loop is bounded. Any unit of work has a maximum number of steps, a maximum duration and a maximum spend, and it is stopped when it passes one.
15. History is bounded too. A long-lived unit checkpoints and starts fresh before its record grows without limit, and large payloads are stored by reference.

## Verification

16. Durability is proven by killing things. A test kills a worker and a pod in the middle of a task and asserts that the task resumes, completes once and repeats no side effect.
