// Package obs declares every Durin metric. Other packages never create Prometheus metrics
// themselves. They take a *Metrics through their constructor and call its typed accessors.
package obs

// Metric names. Every name starts with durin_.
const (
	GatewayDecisionsTotal         = "durin_gateway_decisions_total"
	TokensUsedTotal               = "durin_tokens_used_total"
	TokenBudget                   = "durin_token_budget"
	ModelCallsTotal               = "durin_model_calls_total"
	WorkflowsTotal                = "durin_workflows_total"
	WorkflowDuplicatesJoinedTotal = "durin_workflow_duplicates_joined_total"
	AgentRespawnsTotal            = "durin_agent_respawns_total"
	// ToolCallsTotal counts gateway tool-call attempts per agent, allowed or denied.
	ToolCallsTotal = "durin_tool_calls_total"
	// MockProviderPayoutsTotal is emitted by mockprovider/ (its own module), never by the monolith,
	// so it has a name here for the dashboard but no accessor on Metrics.
	MockProviderPayoutsTotal = "durin_mockprovider_payouts_total"
)

// Metric names of the dashboard sections: API layer, Temporal workflow, Temporal activities, agents,
// gateway and model router. Every duration is a histogram in seconds.
const (
	HTTPRequestsTotal          = "durin_http_requests_total"
	HTTPRequestDurationSeconds = "durin_http_request_duration_seconds"
	WorkflowDurationSeconds    = "durin_workflow_duration_seconds"
	ActivityExecutionsTotal    = "durin_activity_executions_total"
	ActivityDurationSeconds    = "durin_activity_duration_seconds"
	AgentRunsTotal             = "durin_agent_runs_total"
	AgentRunDurationSeconds    = "durin_agent_run_duration_seconds"
	ModelRoutesTotal           = "durin_model_routes_total"
	ModelPrimaryTokensWindow   = "durin_model_primary_tokens_window"
	ModelPrimaryTokenLimit     = "durin_model_primary_token_limit"
	RefundsActive              = "durin_refunds_active"
	RefundConcurrencyLimit     = "durin_refund_concurrency_limit"
	GatewayDenialsTotal        = "durin_gateway_denials_total"
	ModelCallDurationSeconds   = "durin_model_call_duration_seconds"
	ModelInputTokensTotal      = "durin_model_input_tokens_total"
	ModelOutputTokensTotal     = "durin_model_output_tokens_total"
	ModelCostUSDTotal          = "durin_model_cost_usd_total"
	ModelProviderFailuresTotal = "durin_model_provider_failures_total"
)

// Label names.
const (
	LabelRole      = "role"
	LabelTool      = "tool"
	LabelDecision  = "decision"
	LabelAgent     = "agent"
	LabelUser      = "user"
	LabelTenant    = "tenant"
	LabelProvider  = "provider"
	LabelModel     = "model"
	LabelSecondary = "secondary"
	LabelState     = "state"
	LabelResult    = "result"
	LabelListener  = "listener"
	LabelRoute     = "route"
	LabelMethod    = "method"
	LabelCode      = "code"
	LabelActivity  = "activity"
	LabelReason    = "reason"
	LabelKind      = "kind"
)

// Label values for result, and the route of a request no route matched. An unmatched path never
// becomes a label value, so a caller cannot grow the series count.
const (
	ResultOK    = "ok"
	ResultError = "error"

	RouteUnmatched = "unmatched"
)

// Label values for decision (matching the audit line) and workflow state.
// Running workflows are started minus completed minus failed, computed in the dashboard query.
const (
	DecisionAllow = "allow"
	DecisionDeny  = "deny"

	WorkflowStarted   = "started"
	WorkflowCompleted = "completed"
	WorkflowFailed    = "failed"
)
