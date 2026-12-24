# API design patterns in Go

## Handler structure

HTTP handlers are thin adapters. A controller in `controllers/` decodes the request, checks its shape, calls one service through a caller-side interface and writes the envelope. No business logic lives in a controller.

```go
func (c *RefundController) Status(rw http.ResponseWriter, r *http.Request) {
    refundID := mux.Vars(r)[pathVarID]
    notFound := fmt.Errorf("refund %s not found", refundID)
    if !refundIDRule.MatchString(refundID) {
        contracts.ErrorResponse(rw, notFound, contracts.ErrorNotFound)
        return
    }
    status, err := c.service.Status(r.Context(), refundID)
    if err != nil {
        if errors.Is(err, errs.ErrRefundNotFound) {
            contracts.ErrorResponse(rw, notFound, contracts.ErrorNotFound)
            return
        }
        c.writeError(rw, r, err)
        return
    }
    contracts.SuccessResponse(rw, status, contracts.SuccessOK)
}
```

## The response envelope

Every response uses the one envelope in `contracts/base.go`. A success carries `data`, and a failure carries `error.message`. A handler never writes a bare body.

```go
type BaseResponse struct {
    Success bool        `json:"success"`
    Error   *Err        `json:"error,omitempty"`
    Data    interface{} `json:"data,omitempty"`
}
```

A handler names a status constant and never an HTTP status code. `contracts.SuccessResponse` takes a `SUCCESS_*` constant and `contracts.ErrorResponse` takes an `ERROR_*` constant, and the `contracts` package maps each constant to its HTTP status. An audited gateway refusal adds `reason` and `audit_id` to the envelope.

The request and response types live in `contracts/` and mirror the specs under `api/`, including the JSON field names.

## Routing and middleware

Routing uses gorilla/mux, and the middleware chain uses Negroni. `server/router.go` builds one router per listener, and each router gets the health check and the not-found and method-not-allowed envelopes. `server/server.go` wraps each router in the same chain: the request logger, the request metrics and panic recovery, which answers with the `ERROR_INTERNAL_SERVER` envelope.

```go
func APIRouter(ctrl *controllers.RefundController) *mux.Router {
    router := newBaseRouter()
    router.HandleFunc("/refunds", ctrl.Submit).Methods(http.MethodPost)
    router.HandleFunc("/refunds/{id}", ctrl.Status).Methods(http.MethodGet)
    return router
}
```

The metrics label a request with the route template and never with the raw path, so a path value such as a refund ID never becomes a label.

## Error responses

A controller translates a typed sentinel from `errs/` into a status constant and a fixed public message. Internal error text is logged and never returned. An error that matches no sentinel becomes the 500 envelope with the message `internal server error`.

## Request validation

Validate the shape of a request in the controller, in a fixed order, and answer the first failure. The service validates the business rules. The spec documents the order of the checks and the message of each one.

```go
func checkRefund(req contracts.CreateRefundRequest) string {
    switch {
    case req.UserID == "":
        return msgUserIDRequired
    case req.OrderID == "":
        return msgOrderIDRequired
    case !userIDRule.MatchString(req.UserID):
        return msgUserIDInvalid
    case !orderIDRule.MatchString(req.OrderID):
        return msgOrderIDInvalid
    }
    return ""
}
```

Every request body is capped at 1 MiB by `contracts.ReadRequestBody`.

## Published contracts

A published contract is frozen. Add an optional field or a new route freely. Removing or renaming a field, changing a type or adding a required field is a breaking change and needs sign-off. The gateway and the executor daemon carry their version in the path as `/v1/`.
