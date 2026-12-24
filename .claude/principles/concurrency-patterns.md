# Go concurrency patterns

## Context propagation

Every function that does I/O or can be cancelled takes `context.Context` as its first parameter. The context carries the deadline and the cancellation of the caller. An outbound call gets its own timeout from config, for example one timeout per provider attempt in the model router.

## Goroutine lifecycle

Never start a goroutine and forget it. Every goroutine has an owner, a way to stop and a way to tell that it has stopped. The Temporal worker is the pattern: a `stop` channel ends its start loop, and a `done` channel closes when the loop has returned.

```go
func (w *Worker) loop() {
    defer close(w.done)
    for {
        started, err := w.tryStart()
        if err == nil {
            return
        }
        select {
        case <-w.stop:
            return
        case <-time.After(w.retryInterval):
        }
    }
}
```

`Stop` closes `stop` inside a `sync.Once`, so it is safe to call more than once.

## Waiting instead of sleeping

Wait on a channel or a context with a timeout in a `select`. A bare `time.Sleep` cannot be cancelled.

## Shared state behind a mutex

The gateway's stores live in memory and are shared by every request: grants, budgets, steps, the audit ring and the token limiter. Each store guards its state with its own `sync.Mutex`.

1. Hold the lock for the shortest time, and never across an outbound call.
2. Make a check and the change that depends on it one step under the lock. The spawn cap is an example: the check of `max_spawns` and the count are one step, so of several spawns that arrive together only the allowed number get a grant.
3. Inject the clock as a `now func() time.Time`, so that a test controls time without sleeping.

## Mutex or channel

Use a mutex to guard data. Use a channel to signal or to coordinate, for example a `chan struct{}` for stop and done, or a `chan os.Signal` for shutdown.

## Graceful shutdown

The server waits for SIGINT or SIGTERM, then shuts every listener down with a timeout, so that in-flight requests finish. The worker stops after the listeners.
