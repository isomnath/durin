# Design by contract in Go

## Core idea

Every boundary declares a contract: what it requires, what it guarantees and what it keeps true. In Go the contract is the doc comment of the function or the interface, plus guard clauses that enforce the preconditions.

## Preconditions

Untrusted input is checked at the boundary that receives it, before any work is done. A guard returns early with a fixed answer.

- A controller checks the request shape in the order the spec lists, and answers the first failure with a 400.
- The gateway takes identity only from the verified token, and checks the cap, the expiry, the grant and the user scope before a tool runs.
- The executor daemon checks the tool against its allowlist and the arguments against the tool's rules before anything runs.

Wiring faults are different. A missing required config key, a policy file that does not parse or a config that was not loaded is a programming or deployment error, so the boot step panics and the binary fails fast.

## Postconditions

When a function returns a nil error, the caller can rely on what the doc comment promises. State those promises on the interface.

```go
// PolicyEngine decides every tool and spawn call against the policy file and the agent's grant.
// A deny comes back as a Decision with Allow false and a Reason, and a nil error. An error means a fault only.
type PolicyEngine interface {
    CheckTool(ctx context.Context, id contracts.AgentIdentity, tool string, args map[string]interface{}) (contracts.Decision, error)
}
```

## Invariants

An invariant is a property that holds for the whole life of a value. Enforce it where the value is built and in every method that changes it. The policy loader is an example: `Policy.check` refuses a policy with an unknown tier, a budget below one or a grant of `bash` or `node`, so no loaded policy ever violates those rules.

## Contracts in tests

Each guard has a test that triggers it and asserts the answer. A deny path asserts the reason, the audit line and that no side effect happened.

## Error message convention

An internal error names the package and what went wrong, for example `gateway: policy version 2, want 1`. A wrapped error adds context with `%w`. A message that leaves the process boundary is one of the fixed public messages in `errs/`.
