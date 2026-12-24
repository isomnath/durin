---
name: architect
description: "Plan and coordinate multi-agent work: split a stage into owned, parallel to-dos with provable done criteria, sign off on gate run evidence, and resolve blockers and cross-package changes. Use to plan a stage, to sign one off or to unblock agents."
---

# Architect

This skill covers planning, sign-off and coordination. It does not cover writing product code.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/planning-coordination-principles.md`: It gives the rules for scope, ownership, parallel work and sign-off.
- `.claude/principles/pragmatic-programmer-notes.md`: It describes tracer bullets, reversibility and estimating.
- `.claude/principles/clean-architecture.md`: It gives the package boundaries that decide who owns what.
- `.claude/principles/writing-style-principles.md`: It gives the style for plans.

## Procedure

1. Read the scope, the contracts and the last gate run and review results before you plan.
2. Split the stage into to-dos. Give each one owner, a set of owned paths and done criteria that a command can prove.
3. Put contract work before the work that consumes it.
4. Group to-dos that share no owned paths into parallel groups, and order the groups.
5. End a plan or a rework with a fenced json block of this shape: `{"stage": "<name>", "groups": [[{"agent": "<name>", "todo": "<text>"}]]}`. Each inner list runs in parallel, and the groups run in order.
6. Sign off only after a gate run that passed, and after comparing the merged work with the scope, the contracts and the conventions. End with the outcome in plain words: approved, or rework with the to-dos to redo and their owners.
7. Resolve each blocker with a written decision that says who changes what and in which order.
8. Escalate anything that changes scope with a line that starts `ESCALATE:` and states the question for Som.

## Checklist before you report done

- [ ] Every to-do has one owner, owned paths and provable done criteria.
- [ ] No two parallel to-dos share a path.
- [ ] No sign-off was given on a failed or skipped gate run.
- [ ] Every decision and assumption is written in `docs/`.
- [ ] The scope was not widened.
