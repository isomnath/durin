# Error handling in Go

## Wrap errors with context

Wrap an error with what was being done, using `fmt.Errorf` and `%w`. The chain then reads as what happened where, and `errors.Is` still finds the cause.

```go
data, err := os.ReadFile(path)
if err != nil {
    return Policy{}, fmt.Errorf("gateway: read policy %s: %w", path, err)
}
```

## Typed sentinels in one package

Every condition a caller must handle is a sentinel in `errs/`, grouped by layer with a named error type. Callers test for it with `errors.Is`.

```go
// Gateway sentinels.
var (
    ErrInvalidRequest  GatewayErrors = errors.New("invalid request")
    ErrUnauthenticated GatewayErrors = errors.New("unauthenticated")
    ErrGrantDenied     GatewayErrors = errors.New("grant denied")
)
```

One table in `errs/` maps each sentinel to its status constant, its audit reason and its public message. `errs.Classify` reads the table through any `%w` wrap. The text of a sentinel is internal and never goes to an agent.

## Error types that carry data

Use a struct type when the caller needs more than the cause. Implement `Error` and `Unwrap`, and let the caller extract it with `errors.As`.

```go
// Denial is an audited refusal: the errs sentinel of the reason, the reason and the audit line's ID.
type Denial struct {
    Err     error
    Reason  string
    AuditID string
}

func (d *Denial) Error() string { return d.Err.Error() }
func (d *Denial) Unwrap() error { return d.Err }
```

## Retryable and permanent errors

Classify a failure by whether a retry can help.

- The model router fails over to the secondary provider only on an error that wraps `errs.ErrRateLimited` or `errs.ErrProviderUnavailable`. A request that a provider rejects wraps `errs.ErrProviderRejected` and stops the call.
- An activity returns `temporal.NewNonRetryableApplicationError` for a failure that a retry cannot fix, such as a user in no tenant. Every other activity error is retried under the activity's retry policy.

## Do not log and return

Either handle an error and log it, or return it for the caller to handle. Doing both produces duplicate log lines. An error is logged once, at the boundary that turns it into a response.

## Translate at the boundary

At a boundary, translate an internal error into the external form. A controller maps a sentinel to a status constant and a fixed public message, logs the internal text with secrets redacted, and answers 500 for anything it does not recognize.

```go
func (c *RefundController) writeError(rw http.ResponseWriter, r *http.Request, err error) {
    if errors.Is(err, errs.ErrWorkflowUnavailable) {
        log.Log.HTTPErrorf(r, "refund workflow service unavailable: %s", c.redactor.Redact(err.Error()))
        contracts.ErrorResponse(rw, errors.New(errs.PublicWorkflowUnavailable), contracts.ErrorUpstreamUnavailable)
        return
    }
    log.Log.HTTPErrorf(r, "refund API fault: %s", c.redactor.Redact(err.Error()))
    contracts.ErrorResponse(rw, errors.New(errs.PublicInternalServer), contracts.ErrorInternalServer)
}
```
