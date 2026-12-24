# Observability patterns: Prometheus, logrus and audit records

An operator must be able to answer three questions without reading code: what is the system doing now, what has it cost, and who did what. Metrics answer the first two. Audit records answer the third. Logs explain failures.

## Metrics are declared in one package

All metrics are declared in a single package, `obs/`, as fields of one `Metrics` struct that owns the registry. Each metric has a typed method that records it. `dependencies/` builds one `Metrics` and injects it. Business code calls the methods and never creates a metric inline. This keeps names consistent and makes the full metric surface readable in one file.

```go
// obs/metrics.go
package obs

import "github.com/prometheus/client_golang/prometheus"

// Metrics owns the registry and every metric.
type Metrics struct {
    registry         *prometheus.Registry
    gatewayDecisions *prometheus.CounterVec
}

func NewMetrics() *Metrics {
    m := &Metrics{
        registry: prometheus.NewRegistry(),
        gatewayDecisions: prometheus.NewCounterVec(prometheus.CounterOpts{
            Name: GatewayDecisionsTotal,
            Help: "Gateway decisions by role, tool and decision.",
        }, []string{"role", "tool", "decision"}),
    }
    m.registry.MustRegister(m.gatewayDecisions)
    return m
}

func (m *Metrics) IncGatewayDecision(role, tool, decision string) {
    m.gatewayDecisions.WithLabelValues(role, tool, decision).Inc()
}
```

## Metric rules

1. Name a metric as `<namespace>_<subject>_<unit>`, and end counters with `_total`.
2. Use base units, which means seconds and bytes.
3. Keep label values to a small, fixed set. Never use a request ID or free text as a label value, because each distinct value creates a new time series. The one exception is `durin_tokens_used_total`, which carries the agent ID and the user ID so that token use can be attributed per user and tenant. Its counters live in memory and reset on a restart, so the series count stays bounded.
4. Use a counter for events, a gauge for a current level and a histogram for latency or size.
5. Use the route template as a label, never the raw path.
6. Emit metrics only from trusted workloads. Measure untrusted workloads from outside.
7. Serve metrics on a listener that is separate from the public API, and allow the scraper only `GET /metrics` on it.
8. Scrape configuration, datasources and dashboards are files in git that the stack loads at start. A datasource has a fixed identifier so that dashboards can refer to it, and dashboards cannot be edited in the UI.

## Structured logging with logrus

All logging goes through the shared `log.Log` logger. Production code never calls `fmt.Println` or the standard library logger.

```go
// Good: structured and queryable.
log.Log.WithFields(logrus.Fields{
    "request_id": requestID,
    "duration":   elapsed.String(),
}).Info("request completed")

// Good: an error with context.
log.Log.WithError(err).WithField("request_id", requestID).Error("upstream call failed")

// Bad: unstructured and not queryable.
log.Log.Info(fmt.Sprintf("request %s completed in %s", requestID, elapsed))
```

Use Info for normal state changes, Warn for recoverable degradation and Error for failures that need attention. Log an error once, at the boundary where it is handled. Never log a secret, a token or a full request body.

## Audit records

An audit record is not a debug log. It is a structured statement that an actor attempted an action and what the system decided.

1. Every enforcement decision produces exactly one audit record, whether the decision is allow or deny.
2. A record carries the full attribution chain: who acted, on whose behalf, which action, which target, the decision, the reason and a timestamp.
3. A record has a unique ID, and that ID is returned to the caller on a denial so that the two can be joined.
4. A record is written on the error path as well as the success path.
5. A record never contains a credential or the payload of a secret.
6. Records are filterable by actor with one command.
