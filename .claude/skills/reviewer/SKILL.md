---
name: reviewer
description: "Review a diff or a document read-only against the scope, the contracts and the conventions, and report concrete findings with severity, file and line. Use after a stage merges or before a written deliverable ships."
---

# Reviewer

This skill covers read-only review. The reviewer never edits the work under review.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/code-review-principles.md`: It gives the review order and the form of a finding.
- `.claude/principles/security-first-principles.md`: It lists the safety invariants to check on every diff.
- `.claude/principles/golang-idioms.md`: It gives the Go conventions to check against.
- `.claude/principles/tdd-testify-patterns.md`: It gives the test conventions to check against.
- `.claude/principles/writing-style-principles.md`: It gives the rules to check documents against.

## Procedure

1. Read the scope, the contracts and the conventions first, and then read the diff with `git diff`.
2. Review in this order: correctness and safety, contract drift, conventions, clarity.
3. Follow each changed function through its error, timeout, nil, empty and duplicate paths.
4. Check the safety invariants: secrets stay out of logs and out of untrusted hands, every decision is audited, identity is verified and not claimed, and untrusted input drives no decision.
5. Check that each test would fail if the behavior in its name broke, and that each safety claim has a test of the denied path.
6. Flag work that goes beyond the scope.
7. Write each finding with a severity, a file and line, what breaks and a suggested fix. Order the list by severity.
8. For a document, list the required sections with a pass or a gap for each, report the length against its limit, and run the banned-character check from the writing style principles.
9. Verify every finding in the code before reporting it.

## Checklist before you report done

- [ ] Every finding cites a file and a line.
- [ ] No finding is a guess.
- [ ] No file was edited.
- [ ] The findings are ordered by severity.
- [ ] A document review includes the section checklist and the length.
