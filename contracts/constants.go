package contracts

import "net/http"

// Success kinds, the SUCCESS_* constants that SuccessResponse maps to an HTTP status.
const (
	SuccessOK       = "SUCCESS_OK"
	SuccessAccepted = "SUCCESS_ACCEPTED"
)

// Error kinds, the ERROR_* constants that ErrorResponse and DenyErrorResponse map to an HTTP status.
const (
	ErrorBadRequest          = "ERROR_BAD_REQUEST"
	ErrorNotFound            = "ERROR_NOT_FOUND"
	ErrorInternalServer      = "ERROR_INTERNAL_SERVER"
	ErrorUnauthorized        = "ERROR_UNAUTHORIZED"
	ErrorGrantDenied         = "ERROR_GRANT_DENIED"
	ErrorCrossUser           = "ERROR_CROSS_USER"
	ErrorGrantExpired        = "ERROR_GRANT_EXPIRED"
	ErrorSpawnDenied         = "ERROR_SPAWN_DENIED"
	ErrorMethodNotAllowed    = "ERROR_METHOD_NOT_ALLOWED"
	ErrorConflict            = "ERROR_CONFLICT"
	ErrorBudgetExhausted     = "ERROR_BUDGET_EXHAUSTED"
	ErrorToolCallLimit       = "ERROR_TOOL_CALL_LIMIT"
	ErrorSpawnLimit          = "ERROR_SPAWN_LIMIT"
	ErrorUpstreamUnavailable = "ERROR_UPSTREAM_UNAVAILABLE"
)

var successStatuses = map[string]int{
	SuccessOK:       http.StatusOK,
	SuccessAccepted: http.StatusAccepted,
}

var errorStatuses = map[string]int{
	ErrorBadRequest:          http.StatusBadRequest,
	ErrorNotFound:            http.StatusNotFound,
	ErrorInternalServer:      http.StatusInternalServerError,
	ErrorUnauthorized:        http.StatusUnauthorized,
	ErrorGrantDenied:         http.StatusForbidden,
	ErrorCrossUser:           http.StatusForbidden,
	ErrorGrantExpired:        http.StatusForbidden,
	ErrorSpawnDenied:         http.StatusForbidden,
	ErrorMethodNotAllowed:    http.StatusMethodNotAllowed,
	ErrorConflict:            http.StatusConflict,
	ErrorBudgetExhausted:     http.StatusTooManyRequests,
	ErrorToolCallLimit:       http.StatusTooManyRequests,
	ErrorSpawnLimit:          http.StatusTooManyRequests,
	ErrorUpstreamUnavailable: http.StatusServiceUnavailable,
}

// SuccessStatus returns the HTTP status mapped to a SUCCESS_* constant and whether the constant is known.
func SuccessStatus(status string) (int, bool) {
	httpStatus, ok := successStatuses[status]
	return httpStatus, ok
}

// ErrorStatus returns the HTTP status mapped to an ERROR_* constant and whether the constant is known.
func ErrorStatus(status string) (int, bool) {
	httpStatus, ok := errorStatuses[status]
	return httpStatus, ok
}

// Audit reasons, one closed enum shared with api/audit.schema.json and the DenyResponse reason enum.
const (
	ReasonGranted         = "granted"
	ReasonUnauthenticated = "unauthenticated"
	ReasonNotGranted      = "not_granted"
	ReasonCrossUser       = "cross_user"
	ReasonGrantExpired    = "grant_expired"
	ReasonSpawnNotAllowed = "spawn_not_allowed"
	ReasonBudgetExhausted = "budget_exhausted"
	ReasonToolCallLimit   = "tool_call_limit"
	ReasonSpawnLimit      = "spawn_limit"
)

// AuditReasons lists every audit reason in the closed enum.
var AuditReasons = []string{
	ReasonGranted,
	ReasonUnauthenticated,
	ReasonNotGranted,
	ReasonCrossUser,
	ReasonGrantExpired,
	ReasonSpawnNotAllowed,
	ReasonBudgetExhausted,
	ReasonToolCallLimit,
	ReasonSpawnLimit,
}

// DenyReasons lists the audit reasons a gateway refusal may carry: every reason except granted.
var DenyReasons = []string{
	ReasonUnauthenticated,
	ReasonNotGranted,
	ReasonCrossUser,
	ReasonGrantExpired,
	ReasonSpawnNotAllowed,
	ReasonBudgetExhausted,
	ReasonToolCallLimit,
	ReasonSpawnLimit,
}

var reasonStatuses = map[string]string{
	ReasonUnauthenticated: ErrorUnauthorized,
	ReasonNotGranted:      ErrorGrantDenied,
	ReasonCrossUser:       ErrorCrossUser,
	ReasonGrantExpired:    ErrorGrantExpired,
	ReasonSpawnNotAllowed: ErrorSpawnDenied,
	ReasonBudgetExhausted: ErrorBudgetExhausted,
	ReasonToolCallLimit:   ErrorToolCallLimit,
	ReasonSpawnLimit:      ErrorSpawnLimit,
}

// ReasonStatus returns the ERROR_* constant of a deny reason and whether the reason is a deny reason.
// granted and any unknown reason return ok false.
func ReasonStatus(reason string) (status string, ok bool) {
	status, ok = reasonStatuses[reason]
	return status, ok
}

// Audit kinds, equal to the kind enum in api/audit.schema.json.
const (
	KindModel = "model"
	KindTool  = "tool"
	KindSpawn = "spawn"
)

// Kinds lists every audit kind.
var Kinds = []string{KindModel, KindTool, KindSpawn}

// Audit decisions, equal to the decision enum in api/audit.schema.json.
const (
	DecisionAllow = "allow"
	DecisionDeny  = "deny"
)

// Decisions lists every audit decision.
var Decisions = []string{DecisionAllow, DecisionDeny}

// Roles, equal to the role enum in api/audit.schema.json and api/policy.schema.json.
const (
	RoleCoordinator = "coordinator"
	RoleValidator   = "validator"
	RoleRefund      = "refund"
	RoleComms       = "comms"
	RoleResolution  = "resolution"
)

// Roles lists the role catalog. The audit schema's role enum is Roles plus Unknown.
var Roles = []string{RoleCoordinator, RoleValidator, RoleRefund, RoleComms, RoleResolution}

// Unknown fills every identity field an unauthenticated audit line cannot know.
const Unknown = "unknown"

// Refund statuses on the refund API.
const (
	RefundStatusRunning   = "running"
	RefundStatusCompleted = "completed"
	RefundStatusFailed    = "failed"
)

// RefundStatuses lists every refund status, equal to the status enum in api/refund-api.yaml.
var RefundStatuses = []string{RefundStatusRunning, RefundStatusCompleted, RefundStatusFailed}

// Agent states on the refund API. AgentStateCutOff means the token budget is spent.
const (
	AgentStateStarting  = "starting"
	AgentStateRunning   = "running"
	AgentStateCompleted = "completed"
	AgentStateFailed    = "failed"
	AgentStateCutOff    = "cut_off"
)

// AgentStates lists every agent state, equal to the AgentRow state enum in api/refund-api.yaml.
var AgentStates = []string{AgentStateStarting, AgentStateRunning, AgentStateCompleted, AgentStateFailed,
	AgentStateCutOff}
