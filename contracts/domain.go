package contracts

import "time"

// AgentIdentity is what the gateway learns from a verified agent token.
type AgentIdentity struct {
	AgentID    string `json:"agent_id"`
	Role       string `json:"role"`
	UserID     string `json:"user_id"`
	Tenant     string `json:"tenant"`
	WorkflowID string `json:"workflow_id"`
}

// Decision is the policy answer for one tool or spawn check. Reason is an audit reason.
type Decision struct {
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
}

// Grant is the per-agent tool config built from the role template, narrowed to one user and tenant.
// MaxToolCalls is the tool-call cap. A zero ExpiresAt means no TTL. EndsOn names the event that ends the grant early.
type Grant struct {
	AgentID      string    `json:"agent_id"`
	Role         string    `json:"role"`
	UserID       string    `json:"user_id"`
	Tenant       string    `json:"tenant"`
	WorkflowID   string    `json:"workflow_id"`
	Tier         string    `json:"tier"`
	Tools        []string  `json:"tools"`
	MaySpawn     []string  `json:"may_spawn"`
	TokenBudget  int       `json:"token_budget"`
	MaxToolCalls int       `json:"max_tool_calls"`
	ExpiresAt    time.Time `json:"expires_at"`
	EndsOn       string    `json:"ends_on,omitempty"`
}

// AuditLine is one gateway decision, the 13 fields of api/audit.schema.json.
// No field is omitempty because the schema requires all of them.
type AuditLine struct {
	TS         time.Time `json:"ts"`
	AuditID    string    `json:"audit_id"`
	WorkflowID string    `json:"workflow_id"`
	AgentID    string    `json:"agent_id"`
	Role       string    `json:"role"`
	Tenant     string    `json:"tenant"`
	User       string    `json:"user"`
	Kind       string    `json:"kind"`
	Target     string    `json:"target"`
	Decision   string    `json:"decision"`
	Reason     string    `json:"reason"`
	TokensIn   int       `json:"tokens_in"`
	TokensOut  int       `json:"tokens_out"`
}

// StepSignal is one decided step the gateway sends to the refund workflow. Line is the audit line
// as written. CostUSD is the model cost of that step, 0 for a tool or spawn step. The audit schema keeps
// its 13 fields, so the cost travels next to the line.
type StepSignal struct {
	Line    AuditLine `json:"line"`
	CostUSD float64   `json:"cost_usd"`
}

// Model tiers from the policy file.
const (
	TierLarge = "large"
	TierSmall = "small"
)

// Tiers lists every model tier, equal to the tier enum in api/policy.schema.json.
var Tiers = []string{TierLarge, TierSmall}

// ModelRequest is what the gateway asks the model router and a model provider for.
// AgentID and Role name the calling agent. WorkflowID, UserID and Tenant come from the verified identity
// and are for log fields only. No provider sends them upstream. MaxTokens is the output
// allowance of this turn: the budget hold minus the gateway's input estimate.
type ModelRequest struct {
	AgentID    string     `json:"agent_id"`
	Role       string     `json:"role"`
	WorkflowID string     `json:"workflow_id"`
	UserID     string     `json:"user_id"`
	Tenant     string     `json:"tenant"`
	Tier       string     `json:"tier"`
	MaxTokens  int        `json:"max_tokens"`
	Messages   []Message  `json:"messages"`
	Tools      []ToolSpec `json:"tools"`
	// EstimatedInputTokens is the gateway's estimate of the prompt size. The router adds it to the
	// primary provider's last minute of tokens to decide where the call goes. No provider sees it.
	EstimatedInputTokens int `json:"-"`
}

// ModelResponse is one model turn with the provider and model that served it and its usage.
type ModelResponse struct {
	Provider  string     `json:"provider"`
	Model     string     `json:"model"`
	Message   Message    `json:"message"`
	ToolCalls []ToolCall `json:"tool_calls"`
	Usage     Usage      `json:"usage"`
}

// ExecRequest is one tool run sent to an executor.
// IdempotencyKey is set by the gateway. For a payout it is the verified workflow ID, and the agent's
// idempotency_key is ignored. Credentials holds the secrets the gateway injects. It is never marshalled:
// the executor and payout clients send each credential as a header themselves, and no credential
// goes back to an agent.
type ExecRequest struct {
	AgentID        string                 `json:"agent_id"`
	WorkflowID     string                 `json:"workflow_id"`
	Tool           string                 `json:"tool"`
	Args           map[string]interface{} `json:"args"`
	IdempotencyKey string                 `json:"idempotency_key"`
	Credentials    map[string]string      `json:"-"`
}

// ExecResult is the raw outcome of one tool run. OK false with Error set is a run that failed.
type ExecResult struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	ExitCode int    `json:"exit_code"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
}

// AgentPodSpec is what the pod launcher needs to start one agent pod.
// The launcher derives deterministic names from AgentID and Attempt (AgentServiceAccount, AgentPodName).
// Context is the untrusted spawn context or, for the coordinator, {user_id, order_id, ticket_text}. The
// launcher passes it to the pod as the AGENT_CONTEXT env value. It is never a secret.
type AgentPodSpec struct {
	WorkflowID string                 `json:"workflow_id"`
	AgentID    string                 `json:"agent_id"`
	Role       string                 `json:"role"`
	UserID     string                 `json:"user_id"`
	Tenant     string                 `json:"tenant"`
	Attempt    int                    `json:"attempt"`
	Image      string                 `json:"image"`
	Context    map[string]interface{} `json:"context"`
}

// PodState is the phase of an agent pod as the pod launcher reports it.
type PodState string

// Pod states. PodGone means the pod no longer exists.
const (
	PodPending   PodState = "pending"
	PodRunning   PodState = "running"
	PodSucceeded PodState = "succeeded"
	PodFailed    PodState = "failed"
	PodGone      PodState = "gone"
)
