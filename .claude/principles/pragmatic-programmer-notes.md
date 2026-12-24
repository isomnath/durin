# Pragmatic programmer: distilled principles

## DRY: do not repeat yourself

Every piece of knowledge has one authoritative representation in the system. DRY is about duplicated knowledge, not duplicated code. Two functions with similar code that stand for different concepts are not a violation. One rule written in two places is. An example of one home for one rule is the sentinel table in `errs/`, which is the only place that maps an error to its status, its audit reason and its public message.

## Orthogonality

A change in one module should not force a change in another. Interfaces, clear package boundaries and no shared mutable state give that. A test for it: if the payment provider changed, how many packages would change? The answer should be one.

## Tracer bullets

Build a thin slice through the whole system first, however crude, and then fill in the details. A slice that runs end to end finds integration problems while they are cheap.

## Broken windows

Fix a bad design, a wrong decision or poor code when you see it. One broken window left alone invites the next. A function without its guard or a test without an assertion is fixed now, not noted for later.

## Rubber duck debugging

Explain the problem aloud, step by step. Putting it into words forces order on the thinking, and the answer often shows up before the explanation ends.

## Reversibility

Keep decisions reversible. An interface hides an infrastructure choice, and configuration hides a deployment choice. The model providers sit behind one interface, so swapping the primary and the secondary is a config change.

## Estimating

Break a task into units of one to four hours. A larger unit hides complexity that has not been found yet.

## Programming by coincidence

Do not assume that something works because it worked once. Know why it works, and write a test that proves the contract. Code that relies on map iteration order, on timing or on leftover state works by coincidence.

## The power of plain text

Configuration is YAML, contracts are OpenAPI and JSON Schema, and documents are Markdown with Mermaid diagrams. Plain text can be read, diffed, versioned and searched.
