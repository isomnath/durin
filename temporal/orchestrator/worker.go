package orchestrator

import (
	"context"
	"sync"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/temporal/activities"
	"github.com/isomnath/durin/temporal/workflows"
)

const (
	// workerRetryInterval is the wait between two tries to reach Temporal before the worker starts.
	workerRetryInterval = 5 * time.Second
	// healthTimeout bounds one health check of the Temporal frontend.
	healthTimeout = 5 * time.Second
)

// Worker runs the refund workflow and its activities on the task queue. It starts once Temporal
// answers, so durin boots and serves /ping with Temporal down, and it stops with durin.
type Worker struct {
	client        client.Client
	taskQueue     string
	maxRefunds    int
	activities    *activities.Activities
	observer      activityObserver
	retryInterval time.Duration
	healthTimeout time.Duration
	stop          chan struct{}
	done          chan struct{}
	stopOnce      sync.Once
	mu            sync.Mutex
	started       bool
	running       worker.Worker
	coordinators  worker.Worker
}

// NewWorker builds the worker over the Temporal client. It does not connect until Start. A non-nil
// observer gets every activity attempt's type, result and duration. maxRefunds caps how many coordinator
// agents, and so how many refunds, run at the same time.
func NewWorker(c client.Client, taskQueue string, maxRefunds int, acts *activities.Activities, observer activityObserver) *Worker {
	return &Worker{
		client:        c,
		taskQueue:     taskQueue,
		maxRefunds:    maxRefunds,
		activities:    acts,
		observer:      observer,
		retryInterval: workerRetryInterval,
		healthTimeout: healthTimeout,
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}
}

// Start tries to reach Temporal in the background and starts the worker once it answers. It returns at
// once.
func (w *Worker) Start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started {
		return
	}
	w.started = true
	go w.loop()
}

func (w *Worker) loop() {
	defer close(w.done)
	entry := log.Log.For(log.ContextTemporal, log.IDs{})
	for {
		started, err := w.tryStart()
		if err == nil {
			if started {
				entry.Infof("temporal worker started on task queue %s, at most %d refunds at once", w.taskQueue, w.maxRefunds)
			}
			return
		}
		entry.Warnf("temporal worker not started, retrying in %s: %s", w.retryInterval, err.Error())
		select {
		case <-w.stop:
			return
		case <-time.After(w.retryInterval):
		}
	}
}

// tryStart starts the worker when Temporal answers. started is false when Stop came first.
func (w *Worker) tryStart() (started bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), w.healthTimeout)
	defer cancel()
	if _, err := w.client.CheckHealth(ctx, &client.CheckHealthRequest{}); err != nil {
		return false, err
	}
	options := worker.Options{}
	if w.observer != nil {
		options.Interceptors = []interceptor.WorkerInterceptor{newActivityMetrics(w.observer)}
	}
	running := worker.New(w.client, w.taskQueue, options)
	running.RegisterWorkflowWithOptions(workflows.RefundWorkflow, workflow.RegisterOptions{Name: workflows.WorkflowRefund})
	running.RegisterActivity(w.activities)
	// The coordinator queue: activities only, at most maxRefunds at once. See workflows.CoordinatorQueueSuffix.
	options.MaxConcurrentActivityExecutionSize = w.maxRefunds
	coordinators := worker.New(w.client, w.taskQueue+workflows.CoordinatorQueueSuffix, options)
	coordinators.RegisterActivity(w.activities)
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case <-w.stop:
		return false, nil
	default:
	}
	if err := running.Start(); err != nil {
		return false, err
	}
	if err := coordinators.Start(); err != nil {
		running.Stop()
		return false, err
	}
	w.running = running
	w.coordinators = coordinators
	return true, nil
}

// Stop ends the start loop, stops a running worker and closes the Temporal client. It is safe to call
// more than once.
func (w *Worker) Stop() {
	w.stopOnce.Do(func() {
		close(w.stop)
		w.mu.Lock()
		started := w.started
		w.mu.Unlock()
		if started {
			<-w.done
		}
		w.mu.Lock()
		running, coordinators := w.running, w.coordinators
		w.mu.Unlock()
		if coordinators != nil {
			coordinators.Stop()
		}
		if running != nil {
			running.Stop()
		}
		w.client.Close()
		log.Log.For(log.ContextTemporal, log.IDs{}).Infof("temporal worker stopped")
	})
}
