# Black-box testing principles

A black-box test checks the system the way an outside reviewer would run it. It knows the public surface and nothing else.

1. Test through the public surface only. That surface is the documented commands, the HTTP APIs, the health endpoints, the metrics and read-only cluster queries.
2. Never read product code, config or fixtures to decide whether a check passed. If the public surface cannot show the result, the missing visibility is itself a finding.
3. Start cold. Tear everything down, bring it up with the documented command and then check. A test that depends on leftover state proves nothing.
4. Checks are cumulative. A later gate run reruns the earlier ones, so that a regression is caught when it happens.
5. A safety test attempts the forbidden action. It asserts the refusal, the reason and the audit record. A test of only the allowed path says nothing about safety.
6. A durability test injects the failure. It kills a pod or a worker mid-task and asserts resume, a single completion and no repeated side effect.
7. A scale test states its load, its duration and its percentiles. A claim without numbers is not a result.
8. A check is deterministic. It waits on a condition with a timeout and never sleeps for a guessed duration.
9. A failing check is reported, not retried until it passes. A flaky check is a bug in the product or in the test, and either one needs a fix.
10. A check is never weakened to make it pass.
11. Every result is evidence. It records the command, the output and the expected value, so that someone else can reproduce it.
12. A missing command is a failure. If the tester has to reach around the documented interface, the interface is incomplete.
13. The final line of a run is a single machine-readable verdict.
14. Test the tests. A check that cannot fail is not a check, so each comparator is tried against a bad input before its result is trusted.
15. A check that changes the cluster says so, and it runs only inside a gate run. A check that only reads can run at any time.
16. Fixtures are set up and removed by make targets. Setup refuses to run over the fixtures of another check, and teardown fails when anything is left behind.
17. Tools that a check needs are pinned, and the check can run from a local cache without the network.
18. Split each check into a collector and a comparator. The collector saves live responses to files, and the comparator reads only those files.
19. Compare against pinned expected values exactly. A loose match hides drift.
20. A criterion with no command to check it is a loud failure. It is never a silent skip.
21. An advisory check is reported and kept out of the verdict, and it is labelled as advisory.
22. A crash test kills without grace. A graceful stop tests shutdown handling, not crash recovery.
