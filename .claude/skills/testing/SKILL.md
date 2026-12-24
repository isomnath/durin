---
name: testing
description: "Write Go unit tests as testify suites with hand-written mocks, covering error paths, guard clauses and safety properties. Use for any unit test in this repository."
---

# Testing

This skill covers unit tests. Use the `blackbox-testing` skill for checks that run against the deployed stack.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/tdd-testify-patterns.md`: It describes suites, naming, table tests and assertions.
- `.claude/principles/testify-mock-patterns.md`: It describes hand-written mocks in `mocks.go`.
- `.claude/principles/design-by-contract.md`: It says which guard clauses need tests.
- `.claude/principles/security-first-principles.md`: It says that a safety property needs a test that attempts the forbidden action.

## Procedure

1. Write the test first when the behavior is clear, and watch it fail for the right reason.
2. Create one suite per unit, named `XxxTestSuite`, that embeds `suite.Suite` and has exactly one `suite.Run` entry point.
3. Build fresh mocks and the unit under test in `SetupTest`, and call `AssertExpectations` in `TearDownTest`.
4. Name each test as a sentence in camel case that states the behavior, for example `TestBodyOneByteOverTheCapFailsAsInvalidRequestBody`. Name the receiver `suite`.
5. Write mocks by hand with `testify/mock` in a `mocks.go` file beside the consuming interface. Do not use a generator.
6. Bound every expectation with `Once` or `Times`, and use `AssertNotCalled` to prove that a refused path had no side effect.
7. Cover every error branch and every guard clause with its own test.
8. Use a table-driven test with `suite.Run` when one function has many input variations.
9. For a secrecy claim, seed a canary value and assert that it is absent from every output and log the caller can see.
10. Run tests with `make test`. It clears the test cache, runs every package and then scans the tree for tracked config or secrets files and for secret-shaped values.
11. Use `make test-cover-report` for the coverage figure and `make test-cover-html` for the report.

## Checklist before you report done

- [ ] Every test fails when the behavior in its name is broken.
- [ ] No test depends on another test, on wall-clock time or on the network.
- [ ] Each safety claim has a test of the denied path as well as the allowed path.
- [ ] Assertions are specific, for example `suite.Equal` and `suite.ErrorIs` instead of `suite.True`.
- [ ] The command `make test` is green.
