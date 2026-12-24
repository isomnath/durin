---
name: blackbox-testing
description: "Check the deployed stack from the outside: cold-start gate runs, safety tests that attempt forbidden actions, and durability tests that kill pods. Use to gate a stage or to prove a system-level claim."
---

# Blackbox testing

This skill covers checks that treat the system as a black box. The tester never reads product code to decide a result.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/black-box-testing-principles.md`: It gives the rules for cold starts, evidence and verdicts.
- `.claude/principles/security-first-principles.md`: It lists the safety properties worth attacking.
- `.claude/principles/durable-execution-principles.md`: It lists the durability properties worth attacking.
- `.claude/principles/makefile-principles.md`: It explains why every check is a make target.

## Procedure

1. Tear the stack down and bring it up with the documented make target before every run.
2. Drive the system only through make targets, HTTP APIs, health endpoints, metrics, Temporal queries and read-only `kubectl get`, `describe` and `logs`. Pass `--context kind-durin` on every kubectl call.
3. Write each check as a script step that waits on a condition with a timeout. Do not sleep for a guessed time.
4. Expose each gate as a `check-<area>` or `test-<property>` make target. A gate run is `make test`, `make check-infra`, `make demo MODEL=fake`, `make test-safety` and `make test-durability`, in that order.
5. Support `OFFLINE=1`, which uses the local module cache for pinned tools.
6. Mark each check as read-only or cluster-changing. Run a cluster-changing check only inside a gate run.
7. Set fixtures up and remove them through the fixture make targets. Do not arm one fixture set over another, and treat anything left after teardown as a failure.
8. Reach in-cluster services through a read-only `kubectl port-forward`. A port-forward bypasses the mesh policies, so prove mesh policy with probe pods and not through a port-forward.
9. Split each check into a collector that saves live responses to files and a comparator that reads only those files.
10. Compare against pinned expected values exactly.
11. Report a criterion that has no make target as a failure. Label advisory checks and keep them out of the verdict.
12. For a crash test, delete the pod with `--grace-period=0 --force`, so that it is a crash and not a graceful stop.
13. For a safety check, attempt the forbidden action and assert the refusal, its reason and its audit record.
14. For a durability check, start a task, kill a pod or a worker mid-task, and assert resume, one completion and no repeated side effect.
15. Make gate runs cumulative, so that a later stage reruns every check of the earlier stages.
16. Record the command, its output and the expected value for every check.
17. End the report with one verdict line that reads pass or fail.

## Checklist before you report done

- [ ] Every run started from a cold cluster.
- [ ] No result was decided by reading product code, config or fixtures.
- [ ] No check was retried until it passed, and none was weakened.
- [ ] No mutating kubectl, kind or istioctl command was run directly. A missing make target was reported as a failure.
- [ ] No fixture is left in the cluster after the run.
- [ ] The verdict line is the last line of the report.
