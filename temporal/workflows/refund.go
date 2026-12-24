// Package workflows holds the refund workflow. The workflow ID is the refund ID
// refund-<user_id>-<order_id>. It admits the coordinator, runs it as a RunAgent activity, runs every child
// the coordinator spawns through the spawn Update, keeps one step row per gateway decision from the
// agent-step signal, and answers the status query behind GET /refunds/{id}.
package workflows

import (
	"errors"
	"fmt"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/activities"
)

// Names of the workflow and its handlers. The task queue is TEMPORAL_TASK_QUEUE.
const (
	WorkflowRefund  = "RefundWorkflow"
	UpdateSpawn     = "spawn"
	SignalAgentStep = "agent-step"
	QueryStatus     = "status"
)

// ErrorTypeRefundNotSettled is the type of the non-retryable error that fails a refund whose coordinator
// stopped or that has no settled payout.
const ErrorTypeRefundNotSettled = "RefundNotSettled"

// Context keys of the coordinator's AGENT_CONTEXT.
const (
	ContextUserID     = "user_id"
	ContextOrderID    = "order_id"
	ContextTicketText = "ticket_text"
)

// RefundInput is the workflow input. Tenant is the policy tenant of the user, resolved before the start.
type RefundInput struct {
	UserID     string `json:"user_id"`
	OrderID    string `json:"order_id"`
	TicketText string `json:"ticket_text"`
	Tenant     string `json:"tenant"`
	// ChildRunTimeoutMS is the longest one child agent may run, in milliseconds. The refund service
	// sets it from TEMPORAL_SPAWN_TIMEOUT_MS, so a child's run and the gateway's wait for it end
	// together. Zero means defaultChildRunTimeout.
	ChildRunTimeoutMS int64 `json:"child_run_timeout_ms,omitempty"`
}

// SpawnInput is the argument of the spawn Update: the child's grant, built by the gateway, and the
// untrusted spawn context.
type SpawnInput struct {
	Grant   contracts.Grant        `json:"grant"`
	Context map[string]interface{} `json:"context"`
}

// Spawn refusals of the Update validator.
var (
	errSpawnFinishing     = errors.New("refund workflow is finishing, no new agent")
	errSpawnOtherWorkflow = errors.New("grant belongs to another workflow")
	errSpawnOtherUser     = errors.New("grant belongs to another user or tenant")
	errSpawnCoordinator   = errors.New("a coordinator cannot be spawned")
	errSpawnNoAgent       = errors.New("grant has no agent id")
)

// Activity options.
var (
	retryInitialInterval = time.Second
	retryBackoff         = 2.0
	retryMaximumInterval = 10 * time.Second
)

// RunAgent timeouts. A child runs at most the refund input's ChildRunTimeoutMS, which is the gateway's
// spawn wait TEMPORAL_SPAWN_TIMEOUT_MS, or defaultChildRunTimeout when the input carries none. The
// coordinator waits on its children one after another, so its own run gets coordinatorRunFactor times
// the child's.
const (
	defaultChildRunTimeout = 15 * time.Minute
	coordinatorRunFactor   = 4
	runHeartbeatTimeout    = 15 * time.Second
)

func admitOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:        retryInitialInterval,
			BackoffCoefficient:     retryBackoff,
			MaximumInterval:        retryMaximumInterval,
			MaximumAttempts:        3,
			NonRetryableErrorTypes: []string{activities.ErrorTypeUserNotInTenant},
		},
	}
}

// CoordinatorQueueSuffix is added to the workflow's task queue to name the queue that runs coordinator
// agents. The worker on that queue runs only a capped number of activities at once. A coordinator lives
// for the whole refund, so the cap is the number of refunds that run agents at the same time. A refund
// past the cap waits on the queue with no pod. Its wait is not bounded by a timeout, because the
// start-to-close and heartbeat timeouts count only once the activity started.
const CoordinatorQueueSuffix = "-coordinators"

// runAgentOptions are the RunAgent options of an agent of the role: the coordinator gets
// coordinatorRunFactor times childRunTimeout and runs on the capped coordinator queue of taskQueue,
// every child gets childRunTimeout and runs on the workflow's own queue. A childRunTimeout of zero or
// less means defaultChildRunTimeout. Children are never capped: a coordinator that
// holds a slot must always be able to run its children, or the refunds would block each other.
func runAgentOptions(role, taskQueue string, childRunTimeout time.Duration) workflow.ActivityOptions {
	if childRunTimeout <= 0 {
		childRunTimeout = defaultChildRunTimeout
	}
	startToClose := childRunTimeout
	queue := ""
	if role == contracts.RoleCoordinator {
		startToClose = coordinatorRunFactor * childRunTimeout
		queue = taskQueue + CoordinatorQueueSuffix
	}
	return workflow.ActivityOptions{
		TaskQueue:           queue,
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
}

func finishOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    retryInitialInterval,
			BackoffCoefficient: retryBackoff,
			MaximumInterval:    retryMaximumInterval,
			MaximumAttempts:    3,
		},
	}
}

// agent is one agent of the refund: its row, its grant's ends_on, whether its RunAgent is in flight,
// and its final result or its error once RunAgent returned.
type agent struct {
	row     contracts.AgentRow
	endsOn  string
	running bool
	result  map[string]interface{}
	err     error
}

// refund is the workflow state. Agents keep their start order, the coordinator first.
type refund struct {
	workflowID string
	userID     string
	tenant     string
	status     string
	steps      []contracts.StepRow
	agents     []*agent
	finishing  bool
	signals    workflow.ReceiveChannel
	// childRunTimeout is the input's ChildRunTimeoutMS as a duration.
	childRunTimeout time.Duration
}

// RefundWorkflow runs one refund. It completes when the coordinator's RunAgent returns, every spawn has
// returned and the refund is settled (see outcome). It fails when the coordinator's RunAgent fails after
// its retries, and with the non-retryable ErrorTypeRefundNotSettled error when the coordinator stopped
// (its final step has StepKeyStopped, such as budget_exhausted) or the refund has no settled outcome, so
// the reuse policy lets a new request rerun it. Every end runs Finish first, with the end's outcome.
func RefundWorkflow(ctx workflow.Context, in RefundInput) error {
	r := &refund{
		workflowID: workflow.GetInfo(ctx).WorkflowExecution.ID,
		userID:     in.UserID,
		tenant:     in.Tenant,
		status:     contracts.RefundStatusRunning,
		signals:    workflow.GetSignalChannel(ctx, SignalAgentStep),

		childRunTimeout: time.Duration(in.ChildRunTimeoutMS) * time.Millisecond,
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

	var grant contracts.Grant
	var coordinator *agent
	admitCtx := workflow.WithActivityOptions(ctx, admitOptions())
	err := workflow.ExecuteActivity(admitCtx, activities.ActivityAdmitRoot,
		activities.AdmitRootInput{WorkflowID: r.workflowID, UserID: in.UserID}).Get(ctx, &grant)
	if err == nil {
		coordinator = r.add(grant)
		_, err = r.run(ctx, coordinator, activities.RunAgentInput{Grant: grant, Context: map[string]interface{}{
			ContextUserID: in.UserID, ContextOrderID: in.OrderID, ContextTicketText: in.TicketText,
		}})
	}
	r.finishing = true
	if waitErr := workflow.Await(ctx, func() bool { return workflow.AllHandlersFinished(ctx) }); waitErr != nil {
		return waitErr
	}
	r.drain()
	if err == nil {
		err = r.settled(coordinator)
	}
	if err != nil {
		if finishErr := r.finish(ctx, obs.WorkflowFailed); finishErr != nil {
			workflow.GetLogger(ctx).Warn("finish after a failed refund failed", "error", finishErr.Error())
		}
		r.status = contracts.RefundStatusFailed
		return err
	}
	if err := r.finish(ctx, obs.WorkflowCompleted); err != nil {
		r.status = contracts.RefundStatusFailed
		return err
	}
	r.status = contracts.RefundStatusCompleted
	return nil
}

// run runs one agent through RunAgent and sets its final state. The signals that arrived with the
// activity's completion are applied first, so the state sees every step of the agent.
func (r *refund) run(ctx workflow.Context, a *agent, in activities.RunAgentInput) (map[string]interface{}, error) {
	var result map[string]interface{}
	a.running, a.result, a.err = true, nil, nil
	runCtx := workflow.WithActivityOptions(ctx, runAgentOptions(in.Grant.Role, workflow.GetInfo(ctx).TaskQueueName,
		r.childRunTimeout))
	err := workflow.ExecuteActivity(runCtx, activities.ActivityRunAgent, in).Get(ctx, &result)
	r.drain()
	a.running = false
	if err != nil {
		a.row.State = contracts.AgentStateFailed
		a.err = err
		return nil, err
	}
	a.result = result
	if a.row.State != contracts.AgentStateCutOff {
		a.row.State = contracts.AgentStateCompleted
	}
	return result, nil
}

// finish runs Finish with every agent and the outcome, then applies the last signals.
func (r *refund) finish(ctx workflow.Context, outcome string) error {
	agents := make([]activities.FinishAgent, 0, len(r.agents))
	for _, a := range r.agents {
		agents = append(agents, activities.FinishAgent{AgentID: a.row.AgentID, EndsOn: a.endsOn})
	}
	finishCtx := workflow.WithActivityOptions(ctx, finishOptions())
	err := workflow.ExecuteActivity(finishCtx, activities.ActivityFinish,
		activities.FinishInput{Agents: agents, Outcome: outcome,
			StartedAt: workflow.GetInfo(ctx).WorkflowStartTime}).Get(ctx, nil)
	r.drain()
	return err
}

// validateSpawn refuses a grant of another workflow, a grant whose user or tenant differs from the
// workflow's, a coordinator grant, a grant without an agent ID, and any spawn after the workflow began
// to finish. A refused Update is not written to the history.
func (r *refund) validateSpawn(_ workflow.Context, in SpawnInput) error {
	switch {
	case r.finishing:
		return errSpawnFinishing
	case in.Grant.WorkflowID != r.workflowID:
		return fmt.Errorf("%w: %s", errSpawnOtherWorkflow, in.Grant.WorkflowID)
	case in.Grant.UserID != r.userID || in.Grant.Tenant != r.tenant:
		return fmt.Errorf("%w: user %s tenant %s", errSpawnOtherUser, in.Grant.UserID, in.Grant.Tenant)
	case in.Grant.Role == contracts.RoleCoordinator:
		return errSpawnCoordinator
	case in.Grant.AgentID == "":
		return errSpawnNoAgent
	}
	return nil
}

// spawn is the spawn Update handler: it adds the child's row, runs the child and returns its result.
// A repeated spawn of an agent ID never runs the child twice: while the child runs it waits for that
// run and returns its result or its error, and after the child finished it returns the stored result.
// Only an agent ID whose run failed runs again, as a gateway replay after a failed spawn does.
func (r *refund) spawn(ctx workflow.Context, in SpawnInput) (contracts.SpawnResponse, error) {
	if child := r.find(in.Grant.AgentID); child != nil && (child.running || child.result != nil) {
		if err := workflow.Await(ctx, func() bool { return !child.running }); err != nil {
			return contracts.SpawnResponse{}, err
		}
		if child.result == nil {
			return contracts.SpawnResponse{}, child.err
		}
		return contracts.SpawnResponse{AgentID: in.Grant.AgentID, Result: child.result}, nil
	}
	child := r.add(in.Grant)
	result, err := r.run(ctx, child, activities.RunAgentInput{Grant: in.Grant, Context: in.Context})
	if err != nil {
		return contracts.SpawnResponse{}, err
	}
	return contracts.SpawnResponse{AgentID: in.Grant.AgentID, Result: result}, nil
}

// add appends the agent's row as starting, or returns the row it already has.
func (r *refund) add(grant contracts.Grant) *agent {
	if a := r.find(grant.AgentID); a != nil {
		return a
	}
	a := &agent{
		row: contracts.AgentRow{
			AgentID:     grant.AgentID,
			Role:        grant.Role,
			State:       contracts.AgentStateStarting,
			TokenBudget: grant.TokenBudget,
		},
		endsOn: grant.EndsOn,
	}
	r.agents = append(r.agents, a)
	return a
}

func (r *refund) find(agentID string) *agent {
	for _, a := range r.agents {
		if a.row.AgentID == agentID {
			return a
		}
	}
	return nil
}

// drain applies every signal already delivered.
func (r *refund) drain() {
	for {
		var step contracts.StepSignal
		if !r.signals.ReceiveAsync(&step) {
			return
		}
		r.apply(step)
	}
}

// apply appends one step row and updates its agent's row: the first step sets running, a model allow
// line adds its tokens and cost, a budget_exhausted line sets cut_off.
func (r *refund) apply(step contracts.StepSignal) {
	line := step.Line
	r.steps = append(r.steps, contracts.StepRow{
		TS:        line.TS,
		AuditID:   line.AuditID,
		AgentID:   line.AgentID,
		Role:      line.Role,
		Kind:      line.Kind,
		Target:    line.Target,
		Decision:  line.Decision,
		Reason:    line.Reason,
		TokensIn:  line.TokensIn,
		TokensOut: line.TokensOut,
	})
	a := r.find(line.AgentID)
	if a == nil {
		return
	}
	if a.row.State == contracts.AgentStateStarting {
		a.row.State = contracts.AgentStateRunning
	}
	if line.Kind == contracts.KindModel && line.Decision == contracts.DecisionAllow {
		a.row.TokensUsed += line.TokensIn + line.TokensOut
		a.row.CostUSD += step.CostUSD
	}
	if line.Reason == contracts.ReasonBudgetExhausted && a.row.State != contracts.AgentStateFailed {
		a.row.State = contracts.AgentStateCutOff
	}
}

// Payout result keys of the gateway's payout tool result, as the refund agent's last tool result.
const (
	payoutTool         = "payout"
	payoutKeyOK        = "ok"
	payoutKeyPayoutID  = "payout_id"
	payoutKeyMethodID  = "payment_method_id"
	payoutKeyDuplicate = "duplicate"
	notSettledStopped  = "coordinator %s stopped: %s"
	notSettledNoPayout = "refund %s has no refund agent payout"
)

// settled runs after the coordinator returned and every spawn finished. It returns nil when the refund
// may complete, and the non-retryable ErrorTypeRefundNotSettled error when the coordinator stopped or the
// refund has no outcome.
func (r *refund) settled(coordinator *agent) error {
	if stopped, _ := coordinator.result[contracts.StepKeyStopped].(string); stopped != "" {
		return temporal.NewNonRetryableApplicationError(fmt.Sprintf(notSettledStopped, coordinator.row.AgentID,
			stopped), ErrorTypeRefundNotSettled, nil)
	}
	if r.outcome() == nil {
		return temporal.NewNonRetryableApplicationError(fmt.Sprintf(notSettledNoPayout, r.workflowID),
			ErrorTypeRefundNotSettled, nil)
	}
	return nil
}

// outcome is the one settlement rule. The refund is settled by a refund-role agent whose RunAgent
// returned a final result whose StepKeyLastToolResult is a payout result with ok true and either a
// payout_id or duplicate true, and for which the gateway signalled a tool payout allow step. The agent's
// result alone is never enough: it is untrusted, the allow step is the gateway's. The first agent in
// start order with a payout_id gives the outcome. A duplicate only (the provider had already paid this
// refund's idempotency key, as on a rerun) gives paid with empty IDs. Nil means not settled.
func (r *refund) outcome() *contracts.RefundOutcome {
	var duplicate *contracts.RefundOutcome
	for _, a := range r.agents {
		if a.row.Role != contracts.RoleRefund || a.result == nil || !r.payoutAllowed(a.row.AgentID) {
			continue
		}
		last, _ := a.result[contracts.StepKeyLastToolResult].(map[string]interface{})
		if ok, _ := last[payoutKeyOK].(bool); !ok {
			continue
		}
		payoutID, _ := last[payoutKeyPayoutID].(string)
		if payoutID != "" {
			method, _ := last[payoutKeyMethodID].(string)
			return &contracts.RefundOutcome{Paid: true, PaymentMethodID: method, PayoutID: payoutID}
		}
		if dup, _ := last[payoutKeyDuplicate].(bool); dup && duplicate == nil {
			duplicate = &contracts.RefundOutcome{Paid: true}
		}
	}
	return duplicate
}

// payoutAllowed reports whether the gateway signalled an allowed payout tool call of the agent.
func (r *refund) payoutAllowed(agentID string) bool {
	for _, step := range r.steps {
		if step.AgentID == agentID && step.Kind == contracts.KindTool && step.Target == payoutTool &&
			step.Decision == contracts.DecisionAllow {
			return true
		}
	}
	return false
}

// view is the status query: a copy of the state, with the outcome once the refund is settled.
func (r *refund) view() (contracts.RefundStatusResponse, error) {
	resp := contracts.RefundStatusResponse{
		Status:  r.status,
		Steps:   append([]contracts.StepRow{}, r.steps...),
		Agents:  make([]contracts.AgentRow, 0, len(r.agents)),
		Outcome: r.outcome(),
	}
	for _, a := range r.agents {
		resp.Agents = append(resp.Agents, a.row)
	}
	return resp, nil
}
