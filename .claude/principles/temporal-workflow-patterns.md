# Temporal workflow patterns in Go

## Workflow determinism rules

Temporal replays a workflow from its history, so workflow code must be deterministic.

- Do not call `time.Now()`. Use `workflow.Now(ctx)`.
- Do not start a goroutine. Use `workflow.Go`.
- Do no I/O. All I/O happens in activities.
- Do not change global state.

## Workflow identity

The workflow ID comes from the business key of the request. The refund workflow ID is `refund-<user>-<order>`. A duplicate request then joins the running workflow, and only a failed refund may run again.

## Signals, updates and queries

Use a signal for a one-way event, an update for a validated request that returns a result, and a query for read-only state. The refund workflow uses all three.

```go
func RefundWorkflow(ctx workflow.Context, in RefundInput) error {
    r := &refund{
        workflowID: workflow.GetInfo(ctx).WorkflowExecution.ID,
        signals:    workflow.GetSignalChannel(ctx, SignalAgentStep),
    }
    if err := workflow.SetQueryHandler(ctx, QueryStatus, r.view); err != nil {
        return err
    }
    if err := workflow.SetUpdateHandlerWithOptions(ctx, UpdateSpawn, r.spawn,
        workflow.UpdateHandlerOptions{Validator: r.validateSpawn}); err != nil {
        return err
    }
    workflow.Go(ctx, func(gctx workflow.Context) {
        for {
            var step contracts.StepSignal
            r.signals.Receive(gctx, &step)
            r.apply(step)
        }
    })
    // The workflow then admits the coordinator and runs it as an activity.
}
```

The gateway signals every decision as a step, the status API reads the query, and a spawn is an update whose ID makes a replayed spawn return the first outcome.

## Activity options

Every activity has a start-to-close timeout and a bounded retry policy. A long activity also has a heartbeat timeout and records heartbeats, so that a dead worker is detected quickly.

```go
workflow.ActivityOptions{
    StartToCloseTimeout: startToClose,
    HeartbeatTimeout:    runHeartbeatTimeout,
    RetryPolicy: &temporal.RetryPolicy{
        InitialInterval:        retryInitialInterval,
        BackoffCoefficient:     retryBackoff,
        MaximumInterval:        retryMaximumInterval,
        MaximumAttempts:        activities.RunAgentMaxAttempts,
        NonRetryableErrorTypes: []string{activities.ErrorTypeInvalidPodSpec},
    },
}
```

## Activities are where I/O lives

Activities are methods of one struct that gets its dependencies through its constructor, as caller-side interfaces. An activity is idempotent, because Temporal may run it more than once. A failure that a retry cannot fix is returned as `temporal.NewNonRetryableApplicationError`.

```go
type Activities struct {
    launcher PodLauncher
    gateway  AgentGateway
    metrics  *obs.Metrics
}

func NewActivities(launcher PodLauncher, gateway AgentGateway, metrics *obs.Metrics) *Activities {
    return &Activities{launcher: launcher, gateway: gateway, metrics: metrics}
}
```

The fields and the constructor body are shortened here.

## Worker registration

The worker registers the workflow under a fixed name and the activities struct as a whole. A second worker on the coordinator queue registers the activities only and caps how many run at once, which caps how many refunds run agents at the same time.

```go
running := worker.New(w.client, w.taskQueue, options)
running.RegisterWorkflowWithOptions(workflows.RefundWorkflow, workflow.RegisterOptions{Name: workflows.WorkflowRefund})
running.RegisterActivity(w.activities)

options.MaxConcurrentActivityExecutionSize = w.maxRefunds
coordinators := worker.New(w.client, w.taskQueue+workflows.CoordinatorQueueSuffix, options)
coordinators.RegisterActivity(w.activities)
```

## Testing

Test a workflow with the SDK `testsuite` environment and mocked activities, inside a testify suite.
