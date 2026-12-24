# Fake external service principles

A fake stands in for a third-party service in tests and demos. It is useful only when it behaves enough like the real thing to make assertions meaningful.

1. A fake is a separate program with its own module. It imports nothing from the system under test, so that it remains a true external.
2. A fake enforces the same authentication as the real service. A call without the right credential is refused, which lets a test prove that the credential was attached.
3. A fake compares credentials in constant time and never logs them.
4. A fake is deterministic. Its data is seeded, and the same request gives the same response on every run.
5. A fake has a scenario for the success path and for each failure the system must handle, such as a not-found, a validation error, a rate limit and an outage.
6. A fake that accepts writes honors an idempotency key. A repeated key does not repeat the side effect and returns the first result.
7. A fake is observable. It exposes metrics and a test-only view of what it received and how many times, so that a test can assert on effects and not only on responses.
8. A fake holds at least two principals, so that a test can show that one cannot read the other's data.
9. A fake says that it is a fake. Its name, its responses and its documentation make it impossible to mistake for the real service.
10. A fake stays small. It implements only the endpoints the system uses.
