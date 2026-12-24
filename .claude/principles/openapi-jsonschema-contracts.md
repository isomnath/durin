# Contracts with OpenAPI and JSON Schema

A contract is the single source of truth for a boundary. It is written and agreed before either side is implemented, so that both sides can be built and tested in parallel.

## What each format is for

1. OpenAPI describes every HTTP API: paths, methods, request and response bodies, status codes and security schemes.
2. JSON Schema describes every structured document that is not an HTTP body, such as a policy file, a config file or an audit record.
3. Go types in the `contracts` package mirror the specs exactly. The JSON field names in struct tags match the spec names.

## Rules

1. Write the spec first. Code follows the spec, and the spec is never reverse-engineered from code.
2. Every response uses one envelope with a success flag, a data payload on success and an error message on failure. There are no bare bodies.
3. Every response maps to a named status constant, and an audited refusal carries a stable machine-readable reason.
4. Mark required fields as required, give every string a format or a length bound, and give every number a range. A spec that accepts anything protects nothing.
5. Set `additionalProperties: false` on request bodies and on config documents, so that a typo is an error and not a silent no-op.
6. A versioned API carries its version in the path, for example `/v1/`.
7. A published contract is frozen. Adding an optional field or a new endpoint is allowed. Removing a field, renaming a field, changing a type or adding a required field is a breaking change and needs explicit sign-off.
8. Validate at the boundary. Inbound requests and loaded documents are validated against the schema before any logic runs.
9. Prove the contract with tests. A test validates example documents against the schema, and a round-trip test marshals each Go type and validates the result.

## Interfaces are contracts too

An interface between packages is declared by the consumer, lists only the methods the consumer needs, and ships with a hand-written mock. Its doc comment states the preconditions, the postconditions and the errors it can return.
