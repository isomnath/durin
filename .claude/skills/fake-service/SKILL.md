---
name: fake-service
description: "Build a deterministic fake of a third-party HTTP API as a separate Go module: API-key auth, idempotent writes, seeded success and failure scenarios, metrics and a test-only call log. Use when a test or demo needs a realistic external dependency."
---

# Fake service

This skill covers fakes of external services.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/fake-external-service-principles.md`: It gives the rules that make a fake worth asserting against.
- `.claude/principles/durable-execution-principles.md`: It gives the idempotency rules that the fake must honor.
- `.claude/principles/api-design.md`: It describes the handler and envelope style that the fake reuses.

## Procedure

1. Create the fake as its own Go module with its own `go.mod`. Import nothing from the main module.
2. Require an API key header on every endpoint, compare it with `subtle.ConstantTimeCompare`, and never log it.
3. Seed fixed data for at least two principals at startup.
4. Implement only the endpoints the system uses.
5. Make every write take an `Idempotency-Key` header. Store the first result, and return it for a repeat without repeating the effect.
6. Add a deterministic scenario for each failure the system must handle, selected by seeded data and not by chance.
7. Expose `/metrics` and an endpoint that reports how many times each idempotency key caused the effect.
8. Name the service and its responses so that it is clearly a fake.
9. Document each scenario in the fake's OpenAPI spec under `api/`.

## Checklist before you report done

- [ ] A call without the key is refused.
- [ ] A test shows that a repeated idempotency key causes one side effect.
- [ ] Each seeded scenario is reachable and documented.
- [ ] The fake builds and tests on its own, with no import from the main module.
