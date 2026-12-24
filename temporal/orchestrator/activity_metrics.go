package orchestrator

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
)

// activityObserver records one finished activity attempt. obs.Metrics implements it.
type activityObserver interface {
	ObserveActivity(activity string, failed bool, duration time.Duration)
}

// activityMetrics is the worker interceptor that times every activity attempt and counts it as ok or
// error under its activity type. It wraps activities only. Workflow code is replayed, so a metric
// recorded there would be counted again on every replay.
type activityMetrics struct {
	interceptor.WorkerInterceptorBase
	observer activityObserver
}

func newActivityMetrics(observer activityObserver) *activityMetrics {
	return &activityMetrics{observer: observer}
}

// InterceptActivity wraps the inbound activity call of one attempt.
func (m *activityMetrics) InterceptActivity(_ context.Context, next interceptor.ActivityInboundInterceptor) interceptor.ActivityInboundInterceptor {
	inbound := &activityMetricsInbound{observer: m.observer}
	inbound.Next = next
	return inbound
}

type activityMetricsInbound struct {
	interceptor.ActivityInboundInterceptorBase
	observer activityObserver
}

// ExecuteActivity runs the attempt and records its type, result and duration.
func (i *activityMetricsInbound) ExecuteActivity(ctx context.Context, in *interceptor.ExecuteActivityInput) (interface{}, error) {
	startTime := time.Now()
	result, err := i.Next.ExecuteActivity(ctx, in)
	i.observer.ObserveActivity(activity.GetInfo(ctx).ActivityType.Name, err != nil, time.Since(startTime))
	return result, err
}
