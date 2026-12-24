package activities

import (
	"time"

	"github.com/isomnath/durin/contracts"
)

// Activity type names. The worker registers each method under its name and the workflow calls
// it by name, so the history shows exactly these.
const (
	ActivityAdmitRoot = "AdmitRoot"
	ActivityRunAgent  = "RunAgent"
	ActivityFinish    = "Finish"
)

// Application error types of the errors no retry can fix. The activities return them as non-retryable
// application errors, because a Go sentinel does not survive the activity boundary.
const (
	ErrorTypeUserNotInTenant = "UserNotInTenant"
	ErrorTypeInvalidPodSpec  = "InvalidPodSpec"
)

// RunAgentMaxAttempts is the most attempts of one RunAgent. The pod name agent-<agent_id>-<attempt>
// stays within 63 characters for it. The workflow's retry policy and the activity's last-attempt
// release both use it.
const RunAgentMaxAttempts = 3

// AdmitRootInput is the input of AdmitRoot: the refund workflow and its user.
type AdmitRootInput struct {
	WorkflowID string `json:"workflow_id"`
	UserID     string `json:"user_id"`
}

// RunAgentInput is the input of RunAgent: the agent's grant, from AdmitRoot or from a spawn, and its
// untrusted context, which the launcher passes to the pod as AGENT_CONTEXT.
type RunAgentInput struct {
	Grant   contracts.Grant        `json:"grant"`
	Context map[string]interface{} `json:"context"`
}

// FinishAgent is one agent of a finishing workflow: its ID and its grant's ends_on.
type FinishAgent struct {
	AgentID string `json:"agent_id"`
	EndsOn  string `json:"ends_on"`
}

// FinishInput is the input of Finish: every agent the workflow started and the outcome to count
// (obs.WorkflowCompleted or obs.WorkflowFailed).
type FinishInput struct {
	Agents  []FinishAgent `json:"agents"`
	Outcome string        `json:"outcome"`
	// StartedAt is the workflow start time, for the workflow duration metric. Zero records none.
	StartedAt time.Time `json:"started_at"`
}
