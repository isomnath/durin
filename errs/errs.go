// Package errs holds Durin's typed sentinel errors per layer as package variables.
// The table below maps each sentinel to its contracts status constant, its audit reason and its public
// message. A sentinel's Error() text is internal and never goes to an agent.
//
// The executor run sentinels are not in Table. An executor refusal or failure is a 200 result with an
// ExecResult error code, not an HTTP error, so ExecTable maps each of them to its code instead.
// ErrInvalidAgentID is in Table, because execd answers it with a 400.
package errs

import (
	"errors"

	"github.com/isomnath/durin/contracts"
)

// GatewayErrors are the errors the gateway returns to an agent.
type GatewayErrors error

// WorkflowErrors are the errors of the refund workflow layer.
type WorkflowErrors error

// RouterErrors are the errors of the model router.
type RouterErrors error

// K8sErrors are the errors of the Kubernetes layer.
type K8sErrors error

// ExecutorErrors are the errors of one executor run, each the twin of an ExecResult error code.
type ExecutorErrors error

// Gateway sentinels.
var (
	ErrInvalidRequest  GatewayErrors = errors.New("invalid request")
	ErrUnauthenticated GatewayErrors = errors.New("unauthenticated")
	ErrGrantDenied     GatewayErrors = errors.New("grant denied")
	ErrCrossUser       GatewayErrors = errors.New("cross-user access denied")
	ErrGrantExpired    GatewayErrors = errors.New("grant expired")
	ErrSpawnDenied     GatewayErrors = errors.New("spawn not allowed")
	ErrBudgetExhausted GatewayErrors = errors.New("token budget exhausted")
	ErrToolCallLimit   GatewayErrors = errors.New("tool call limit reached")
	ErrSpawnLimit      GatewayErrors = errors.New("spawn limit reached")
	// ErrGrantNotFound means the gateway holds no grant for the agent ID. It is an internal lookup
	// fault, never a decision, so it has no row in Table.
	ErrGrantNotFound       GatewayErrors = errors.New("no grant for agent")
	ErrUpstreamUnavailable GatewayErrors = errors.New("upstream unavailable")
)

// Workflow sentinels.
var (
	ErrRefundNotFound  WorkflowErrors = errors.New("refund not found")
	ErrRefundCompleted WorkflowErrors = errors.New("refund already completed")
	// ErrUserNotInTenant is a refund request for a user in no policy tenant, a 400 before any workflow starts.
	ErrUserNotInTenant WorkflowErrors = errors.New("user in no tenant")
	// ErrWorkflowUnavailable is the Temporal service unreachable, a 503 on the refund API.
	ErrWorkflowUnavailable WorkflowErrors = errors.New("workflow service unavailable")
)

// Router sentinels.
var (
	ErrRateLimited         RouterErrors = errors.New("model provider rate limited")
	ErrProviderUnavailable RouterErrors = errors.New("model provider unavailable")
	ErrAllProvidersFailed  RouterErrors = errors.New("all model providers failed")
	// ErrProviderRejected is a provider 4xx other than 401, 403, 408 and 429: the request itself was
	// refused, so the router returns it and never tries another provider.
	ErrProviderRejected RouterErrors = errors.New("model provider rejected the request")
)

// K8s sentinels.
var (
	ErrPodFailed K8sErrors = errors.New("agent pod failed")
	ErrPodGone   K8sErrors = errors.New("agent pod gone")
	// ErrInvalidPodSpec is a pod spec the launcher refuses: an agent ID outside contracts.AgentIDPattern or a
	// pod name longer than 63 characters. RunAgent does not retry it.
	ErrInvalidPodSpec K8sErrors = errors.New("invalid agent pod spec")
)

// Executor sentinels, one per contracts executor error code, plus ErrExecFailed for the gateway-side code.
var (
	ErrCommandNotAllowed ExecutorErrors = errors.New("command not allowed")
	ErrInvalidArgs       ExecutorErrors = errors.New("invalid tool arguments")
	ErrRunTimeout        ExecutorErrors = errors.New("tool run timed out")
	ErrOutputLimit       ExecutorErrors = errors.New("tool output over the limit")
	ErrExitNonzero       ExecutorErrors = errors.New("tool exited non-zero")
	ErrExecFailed        ExecutorErrors = errors.New("tool run failed")
)

// ErrInvalidAgentID is the execd 400 for an agent_id outside contracts.ExecAgentIDPattern.
var ErrInvalidAgentID ExecutorErrors = errors.New("invalid agent id")

// Public messages. The gateway sends only this text to an agent, never the internal error text.
const (
	PublicUnauthenticated     = "agent not authenticated"
	PublicGrantDenied         = "tool not granted"
	PublicCrossUser           = "request outside the agent user scope"
	PublicGrantExpired        = "grant expired"
	PublicSpawnDenied         = "spawn not allowed"
	PublicBudgetExhausted     = "token budget exhausted"
	PublicToolCallLimit       = "tool call limit reached"
	PublicSpawnLimit          = "spawn limit reached"
	PublicUpstreamUnavailable = "upstream unavailable"
	PublicInvalidRequest      = "invalid request body"
	PublicRefundNotFound      = "refund not found"
	PublicRefundCompleted     = "refund already completed"
	PublicInternalServer      = "internal server error"
	PublicInvalidAgentID      = "invalid agent_id"
	PublicUserNotInTenant     = "user is in no tenant"
	PublicWorkflowUnavailable = "workflow service unavailable"
	PublicModelRejected       = "model request rejected"
)

// Mapping is one row of the sentinel table: the sentinel, its status constant, its audit reason and its
// public message. Reason is empty where no audit reason applies.
type Mapping struct {
	Err    error
	Status string
	Reason string
	Public string
}

// Table maps every sentinel to its status constant, audit reason and public message.
var Table = []Mapping{
	{Err: ErrInvalidRequest, Status: contracts.ErrorBadRequest, Public: PublicInvalidRequest},
	{Err: ErrUnauthenticated, Status: contracts.ErrorUnauthorized, Reason: contracts.ReasonUnauthenticated,
		Public: PublicUnauthenticated},
	{Err: ErrGrantDenied, Status: contracts.ErrorGrantDenied, Reason: contracts.ReasonNotGranted,
		Public: PublicGrantDenied},
	{Err: ErrCrossUser, Status: contracts.ErrorCrossUser, Reason: contracts.ReasonCrossUser, Public: PublicCrossUser},
	{Err: ErrGrantExpired, Status: contracts.ErrorGrantExpired, Reason: contracts.ReasonGrantExpired,
		Public: PublicGrantExpired},
	{Err: ErrSpawnDenied, Status: contracts.ErrorSpawnDenied, Reason: contracts.ReasonSpawnNotAllowed,
		Public: PublicSpawnDenied},
	{Err: ErrBudgetExhausted, Status: contracts.ErrorBudgetExhausted, Reason: contracts.ReasonBudgetExhausted,
		Public: PublicBudgetExhausted},
	{Err: ErrToolCallLimit, Status: contracts.ErrorToolCallLimit, Reason: contracts.ReasonToolCallLimit,
		Public: PublicToolCallLimit},
	{Err: ErrSpawnLimit, Status: contracts.ErrorSpawnLimit, Reason: contracts.ReasonSpawnLimit,
		Public: PublicSpawnLimit},
	{Err: ErrUpstreamUnavailable, Status: contracts.ErrorUpstreamUnavailable, Public: PublicUpstreamUnavailable},
	{Err: ErrRefundNotFound, Status: contracts.ErrorNotFound, Public: PublicRefundNotFound},
	{Err: ErrRefundCompleted, Status: contracts.ErrorConflict, Public: PublicRefundCompleted},
	{Err: ErrUserNotInTenant, Status: contracts.ErrorBadRequest, Public: PublicUserNotInTenant},
	{Err: ErrWorkflowUnavailable, Status: contracts.ErrorUpstreamUnavailable, Public: PublicWorkflowUnavailable},
	{Err: ErrRateLimited, Status: contracts.ErrorUpstreamUnavailable, Public: PublicUpstreamUnavailable},
	{Err: ErrProviderUnavailable, Status: contracts.ErrorUpstreamUnavailable, Public: PublicUpstreamUnavailable},
	{Err: ErrAllProvidersFailed, Status: contracts.ErrorUpstreamUnavailable, Public: PublicUpstreamUnavailable},
	{Err: ErrProviderRejected, Status: contracts.ErrorBadRequest, Public: PublicModelRejected},
	{Err: ErrPodFailed, Status: contracts.ErrorInternalServer, Public: PublicInternalServer},
	{Err: ErrPodGone, Status: contracts.ErrorInternalServer, Public: PublicInternalServer},
	{Err: ErrInvalidPodSpec, Status: contracts.ErrorInternalServer, Public: PublicInternalServer},
	{Err: ErrInvalidAgentID, Status: contracts.ErrorBadRequest, Public: PublicInvalidAgentID},
}

// Classify returns the status constant and audit reason of the first table sentinel that err matches
// with errors.Is, so it works through any %w wrap. ok is false when err matches no sentinel.
func Classify(err error) (status, reason string, ok bool) {
	if err == nil {
		return "", "", false
	}
	for _, mapping := range Table {
		if errors.Is(err, mapping.Err) {
			return mapping.Status, mapping.Reason, true
		}
	}
	return "", "", false
}

// Public returns the fixed public message of the first table sentinel that err matches with errors.Is.
// An error that matches no sentinel, and a nil error, get the internal server error message.
func Public(err error) string {
	if err == nil {
		return PublicInternalServer
	}
	for _, mapping := range Table {
		if errors.Is(err, mapping.Err) {
			return mapping.Public
		}
	}
	return PublicInternalServer
}

// ExecMapping is one row of the executor table: the sentinel and its ExecResult error code.
type ExecMapping struct {
	Err  error
	Code string
}

// ExecTable maps every executor sentinel to its error code. The first five rows are contracts.ExecErrorCodes
// in order. ErrExecFailed maps to the gateway-side contracts.ExecErrorExecFailed.
var ExecTable = []ExecMapping{
	{Err: ErrCommandNotAllowed, Code: contracts.ExecErrorCommandNotAllowed},
	{Err: ErrInvalidArgs, Code: contracts.ExecErrorInvalidArgs},
	{Err: ErrRunTimeout, Code: contracts.ExecErrorTimeout},
	{Err: ErrOutputLimit, Code: contracts.ExecErrorOutputLimit},
	{Err: ErrExitNonzero, Code: contracts.ExecErrorExitNonzero},
	{Err: ErrExecFailed, Code: contracts.ExecErrorExecFailed},
}

// ExecCode returns the error code of the first executor sentinel that err matches with errors.Is, so it
// works through any %w wrap. ok is false for a nil error and for an error that matches no executor sentinel.
func ExecCode(err error) (code string, ok bool) {
	if err == nil {
		return "", false
	}
	for _, mapping := range ExecTable {
		if errors.Is(err, mapping.Err) {
			return mapping.Code, true
		}
	}
	return "", false
}
