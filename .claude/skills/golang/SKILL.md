---
name: golang
description: "Write and structure Go code in this repository's house style: package layout, caller-side interfaces, constructor wiring, config, errors, HTTP handlers and concurrency. Use for any Go production code."
---

# Golang

This skill covers how Go code is laid out and written here. Use the `testing` skill alongside it for the tests.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/golang-idioms.md`: It sets naming, interfaces, receivers and package state.
- `.claude/principles/clean-architecture.md`: It sets the dependency rule and the package structure.
- `.claude/principles/composition-root-pattern.md`: It describes the `dependencies` constructor chain.
- `.claude/principles/design-by-contract.md`: It describes guard clauses and invariants.
- `.claude/principles/error-handling.md`: It describes wrapping, sentinels and boundary translation.
- `.claude/principles/api-design.md`: It describes handlers, the response envelope and middleware.
- `.claude/principles/viper-configuration.md`: It describes the single config package.
- `.claude/principles/concurrency-patterns.md`: It describes context, goroutine lifecycles and channels.
- `.claude/principles/pragmatic-programmer-notes.md`: It gives the general engineering habits.

## Procedure

1. Declare each interface in the package that consumes it, with only the methods that package needs.
2. Give every type a constructor that takes its dependencies as interfaces and returns the concrete type.
3. Wire all concrete types in the `dependencies` package and nowhere else.
4. Check untrusted input at the boundary that receives it, with guard clauses and early returns. A constructor or a boot step that gets a missing dependency or config panics, so the binary fails fast.
5. Wrap errors with `fmt.Errorf` and `%w`, and define typed sentinels in `errs/`. Log an error once, at the boundary that handles it.
6. Read config only through accessor functions in the `config` package, which uses viper.
7. Log only through the shared `log.Log` logrus logger, with structured fields.
8. Route HTTP with gorilla/mux and chain middleware with Negroni, including panic recovery that returns the 500 `ERROR_INTERNAL_SERVER` envelope.
9. Return every HTTP response through the `contracts` envelope with a named status constant.
10. Pass `context.Context` first, tie every goroutine to a context, and make sure each goroutine has a defined way to stop.
11. Group imports with `make imports`, which runs goimports with the module path as the local prefix.
12. Run `make build`, which runs imports, staticcheck, vet and compile, and then run `make test` before you report.

## Checklist before you report done

- [ ] No package imports a concrete type from another layer, apart from `dependencies`.
- [ ] No package-level mutable state exists, apart from the logger and the loaded config.
- [ ] Every boundary validates its untrusted input.
- [ ] No error is both logged and returned.
- [ ] No secret appears in a log line or an error message.
- [ ] The commands `make build` and `make test` are green.
