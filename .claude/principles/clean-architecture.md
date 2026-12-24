# Clean architecture in Go

## The dependency rule

Dependencies point inward. The types in `contracts/` and the sentinels in `errs/` know nothing about HTTP, Temporal or Kubernetes. Business logic depends on interfaces that it declares itself. The outer packages implement those interfaces, and `dependencies/` wires them together.

## Package structure

Each package owns one concern.

```
cmd/durin/       # main: load config, set up the log, build the graph, start the listeners
config/          # the one viper package
contracts/       # shared types, IDs, the response envelope, the audit reasons
errs/            # typed error sentinels and their status mapping
controllers/     # HTTP controllers of the refund API and the gateway
gateway/         # the enforcement point and its in-memory stores
modelrouter/     # providers, the limiter, the router, the scripted fake
temporal/        # the refund workflow, its activities, the orchestrator
k8s/             # the pod launcher and the TokenReview client
obs/             # the metrics registry
server/          # routers and listeners
dependencies/    # the composition root
```

## Ports and adapters

A port is an interface declared by the package that consumes it. It lists only the methods that package needs. An adapter is a concrete type in another package that happens to satisfy it. Interfaces live in a `types.go` or `<area>_types.go` file of the consuming package.

```go
// controllers/refund_types.go
// refundService is what the refund controller needs from orchestrator.RefundService.
type refundService interface {
    Submit(ctx context.Context, req contracts.CreateRefundRequest) (contracts.CreateRefundResponse, error)
    Status(ctx context.Context, refundID string) (contracts.RefundStatusResponse, error)
}
```

The `controllers` package never imports the `orchestrator` package. `dependencies/` passes the concrete `*orchestrator.RefundService` to `controllers.NewRefundController`.

## Dependency injection through constructors

Every type gets its dependencies through its constructor. There is no framework, no reflection and no service locator.

```go
func NewRefundController(service refundService, redactor secretRedactor) *RefundController {
    return &RefundController{service: service, redactor: redactor}
}
```

## The service layer

Services hold the business logic. A service coordinates its ports and never handles HTTP or serialization. `gateway.Service` decides every model call, tool call and spawn, and `orchestrator.RefundService` starts and reads refund workflows.

## Testing

Each port has a hand-written testify mock in a `mocks.go` or `*_mocks.go` file of the consuming package. A test builds the unit under test from mocks and checks its logic in isolation. `testify-mock-patterns.md` holds the mock rules.
