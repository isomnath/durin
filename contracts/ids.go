package contracts

import (
	"context"
	"fmt"
)

// Refund API input rules. A workflow ID refund-{user_id}-{order_id} built from IDs that match
// UserIDPattern and OrderIDPattern has at most 39 characters and matches RefundIDPattern.
const (
	UserIDPattern       = `^user-[a-z0-9]{1,10}$`
	OrderIDPattern      = `^order-[a-z0-9]{1,10}$`
	RefundIDPattern     = `^refund-user-[a-z0-9]{1,10}-order-[a-z0-9]{1,10}$`
	UserIDMaxLength     = 15
	OrderIDMaxLength    = 16
	RefundIDMaxLength   = 39
	TicketTextMaxLength = 2000
)

// AgentIDPattern is the rule for every agent ID the gateway builds. It is a subset of
// ExecAgentIDPattern. It admits up to 54 characters, and the longest real ID, a resolution child with a two-digit n, has 53, so
// SA agent-<agent_id> and pod agent-<agent_id>-<attempt> stay within 63 characters for attempts 1 to 9.
const AgentIDPattern = `^[a-z0-9][a-z0-9-]{0,53}$`

// SpawnToolName is the reserved tool name the agent runtime sends to POST /v1/agents/spawn.
const SpawnToolName = "spawn"

// EndsOnRefundSettled is the grant ends_on value of api/policy.schema.json. Such a grant ends when the
// refund workflow finishes.
const EndsOnRefundSettled = "refund_settled"

// Step result keys the agent runtime writes in RecordStepRequest.Result. Every step has
// StepKeyMessages. The final step has StepKeyDone true, StepKeyContent and StepKeyLastToolResult, and
// StepKeyStopped when the run was cut off.
const (
	StepKeyMessages       = "messages"
	StepKeyDone           = "done"
	StepKeyContent        = "content"
	StepKeyLastToolResult = "last_tool_result"
	StepKeyStopped        = "stopped"
)

// CoordinatorAgentID returns the coordinator's agent ID <workflow_id>-coordinator. It does not check the
// result against AgentIDPattern. The gateway does that.
func CoordinatorAgentID(workflowID string) string {
	return workflowID + "-" + RoleCoordinator
}

// ChildAgentID returns a child's agent ID <workflow_id>-<role>-<n>, n counting the distinct spawns of
// that role in the workflow run from 1. A spawn the parent repeats when it replays a step keeps its n
// (gateway SpawnKey). It does not check the result against AgentIDPattern. The gateway does that.
func ChildAgentID(workflowID, role string, n int) string {
	return fmt.Sprintf("%s-%s-%d", workflowID, role, n)
}

// AgentServiceAccount returns the service account name agent-<agent_id> of one agent.
func AgentServiceAccount(agentID string) string {
	return "agent-" + agentID
}

// AgentPodName returns the pod name agent-<agent_id>-<attempt> of one agent attempt.
func AgentPodName(agentID string, attempt int) string {
	return fmt.Sprintf("agent-%s-%d", agentID, attempt)
}

// runIDKey is the context key of a workflow run's RunID.
type runIDKey struct{}

// WithRunID returns ctx carrying the Temporal RunID of the refund workflow run that admits its root. The
// AdmitRoot activity sets it, so the gateway can tell a rerun of a workflow ID from a retried activity
// without a new parameter on the activity seam.
func WithRunID(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, runIDKey{}, runID)
}

// RunIDFrom returns the RunID WithRunID put on ctx, empty when there is none.
func RunIDFrom(ctx context.Context) string {
	runID, _ := ctx.Value(runIDKey{}).(string)
	return runID
}
