---
name: contracts
description: "Define boundaries before implementation: OpenAPI specs, JSON Schemas, mirrored Go types, the response envelope, typed error sentinels, and caller-side interfaces with hand-written mocks. Use before building any API or cross-package boundary and for any contract change."
---

# Contracts

This skill covers pinning a boundary so that both sides can be built in parallel.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/openapi-jsonschema-contracts.md`: It gives the rules for specs, versioning and frozen contracts.
- `.claude/principles/design-by-contract.md`: It describes preconditions, postconditions and invariants.
- `.claude/principles/api-design.md`: It describes the envelope, error responses and validation.
- `.claude/principles/error-handling.md`: It describes typed sentinels and stable error codes.
- `.claude/principles/testify-mock-patterns.md`: It describes the mock that ships with every interface.

## Procedure

1. Write the OpenAPI spec for each HTTP API and the JSON Schema for each structured document before any implementation.
2. Mark required fields, bound every string and number, and set `additionalProperties: false` on request bodies and config documents.
3. Define one response envelope and named status constants in the `contracts` package, and use them for every response.
4. Define every error as a typed sentinel in `errs/`, with a row in its table that maps it to a status constant, an audit reason and a public message.
5. Write Go request and response types that mirror the spec exactly, including JSON field names.
6. Declare each cross-package interface in the consuming package, with a doc comment that states its preconditions, postconditions and errors.
7. Write a testify mock for each interface in that package's `mocks.go`.
8. Add a test that validates example documents against each schema, and a round-trip test for each Go type. The repository uses `santhosh-tekuri/jsonschema`.
9. Treat a published contract as frozen. Make additive changes freely, and escalate anything breaking to the lead.

## Checklist before you report done

- [ ] Every boundary in the brief has a spec, Go types, an interface and a mock.
- [ ] Every spec validates, and every example passes its schema.
- [ ] No handler returns a body outside the envelope.
- [ ] No breaking change was made without sign-off.
- [ ] The command `make lint test` is green.
