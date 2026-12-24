# Go idiomatic principles

## Accept interfaces, return structs

A constructor takes its dependencies as interfaces and returns a concrete type. The caller says what behavior it needs, and the implementer provides the concrete type. This is what lets a test inject a mock without any framework.

```go
// Good: interface parameters, concrete return.
func NewRefundController(service refundService, redactor secretRedactor) *RefundController { ... }

// Avoid: concrete parameters, interface return.
func NewRefundController(service *orchestrator.RefundService) Controller { ... }
```

## Caller-side interfaces

Define an interface where it is consumed, not where it is implemented. Each package declares the interfaces it needs in its `types.go` or `<area>_types.go` file, with only the methods it calls. The implementation lives in another package and satisfies the interface implicitly.

```go
// gateway/types.go
// TokenReviewer asks the Kubernetes TokenReview API who a token belongs to.
type TokenReviewer interface {
    Review(ctx context.Context, token string) (username string, err error)
}
```

## Naming

Names should be clear at the call site.

- Package names are short, lowercase and singular.
- An exported name does not repeat its package name. `gateway.Service` is better than `gateway.GatewayService`.
- Unexported names are short. `cfg`, `ctx` and `err` are idiomatic inside a function.
- A single-method interface ends in `-er`, for example `TokenReviewer`. A wider interface names the role, for example `PolicyEngine`.
- A boolean has an affirmative name, for example `requirePeer`.

## Useful zero values

Design a type so that its zero value is usable where that is natural. A `sync.Mutex` field needs no constructor, and a zero limit can mean no limit.

## Keep the happy path left-aligned

Put guard clauses first and return early on an error. The main logic is never nested inside an `if err == nil` block.

```go
func (c *RefundController) Submit(rw http.ResponseWriter, r *http.Request) {
    var req contracts.CreateRefundRequest
    if err := contracts.UnmarshalRequest(r, &req); err != nil {
        contracts.ErrorResponse(rw, errors.New(errs.PublicInvalidRequest), contracts.ErrorBadRequest)
        return
    }
    if msg := checkRefund(req); msg != "" {
        contracts.ErrorResponse(rw, errors.New(msg), contracts.ErrorBadRequest)
        return
    }
    // The happy path continues at base indentation.
}
```

## Import organization

Group imports as the standard library, then external packages, then this module. A blank line separates the groups. `make imports` runs `goimports` with the module path as the local prefix.

```go
import (
    "context"
    "fmt"

    "github.com/gorilla/mux"

    "github.com/isomnath/durin/contracts"
    "github.com/isomnath/durin/errs"
)
```

## Struct initialization

Use named fields. Positional initialization breaks when a field is added or reordered.

## Package-level state

Pass dependencies through constructors. The only package-level mutable state is the logger `log.Log` and the loaded config in `config/`, and both are set once at boot. Business logic never runs in an `init()` function.

## Method receivers

Use a pointer receiver for a method that changes state or when the struct is large. Use a value receiver for a small, immutable type. Do not mix the two on one type.
