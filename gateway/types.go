package gateway

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// TokenVerifier checks an agent's projected service account token and returns who the agent is.
// peerServiceAccount is the service account from the Istio X-Forwarded-Client-Cert URI, empty when the
// header is absent. When it is set it must name the same service account as the token.
type TokenVerifier interface {
	Verify(ctx context.Context, token, peerServiceAccount string) (contracts.AgentIdentity, error)
}

// TokenReviewer asks the Kubernetes TokenReview API who a token belongs to.
// It returns the username system:serviceaccount:<ns>:<name>.
type TokenReviewer interface {
	Review(ctx context.Context, token string) (username string, err error)
}

// AgentRegistry maps a service account username to the agent identity registered for it.
// ForgetAgents drops every entry registered for one of the agent IDs (a rerun of their workflow).
type AgentRegistry interface {
	Register(ctx context.Context, serviceAccount string, id contracts.AgentIdentity) error
	Lookup(ctx context.Context, serviceAccount string) (contracts.AgentIdentity, error)
	ForgetAgents(ctx context.Context, agentIDs []string)
}

// AgentReleaser deletes every pod of an agent and its service account. A missing pod or service account
// is not an error. On a rerun the gateway releases the old run's agents through it, so no stale pod
// keeps a token for an agent ID the new run reuses. *k8s.Launcher implements it.
type AgentReleaser interface {
	Release(ctx context.Context, agentID string) error
}

// PolicyEngine decides every tool and spawn call against the policy file and the agent's grant.
// A deny comes back as a Decision with Allow false and a Reason, and a nil error. An error means a fault only.
// GrantForRoot builds the grant of an agent with no parent (the coordinator and seeded agents).
// Grant looks up an agent's current grant, for its tier and expiry.
type PolicyEngine interface {
	CheckTool(ctx context.Context, id contracts.AgentIdentity, tool string, args map[string]interface{}) (contracts.Decision, error)
	CheckSpawn(ctx context.Context, id contracts.AgentIdentity, role string) (contracts.Decision, error)
	GrantFor(ctx context.Context, parent contracts.AgentIdentity, role string) (contracts.Grant, error)
	GrantForRoot(ctx context.Context, id contracts.AgentIdentity) (contracts.Grant, error)
	Grant(ctx context.Context, agentID string) (contracts.Grant, error)
	ExpireGrant(ctx context.Context, agentID string) error
}

// SecretStore reads one secret by key. The gateway uses it to inject credentials into tool calls.
type SecretStore interface {
	Get(key string) (string, error)
}

// Budget reserves tokens before a model call and settles the real usage after it.
// Open sets an agent's budget and opens its workflow's pool, which every reserve of the workflow's
// agents also draws on. Both are idempotent: a second Open keeps used (respawn) and the pool's size.
type Budget interface {
	Open(ctx context.Context, agentID, workflowID string, budget, poolBudget int) error
	Reserve(ctx context.Context, agentID string, tokens int) (reservationID string, err error)
	Settle(ctx context.Context, reservationID string, usage contracts.Usage) error
	Remaining(ctx context.Context, agentID string) (used, budget int, err error)
}

// Auditor records one audit line per gateway decision and assigns its audit_id.
type Auditor interface {
	Record(ctx context.Context, line contracts.AuditLine) (auditID string, err error)
}

// Executor runs one allowed tool call in an executor pod.
type Executor interface {
	Run(ctx context.Context, req contracts.ExecRequest) (contracts.ExecResult, error)
}

// ModelRouter serves one model turn for an agent. The request's tier picks the model, and the router
// picks the provider.
type ModelRouter interface {
	Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error)
}

// Orchestrator is the gateway's seam to the refund workflow. Spawn starts a sub-agent with its grant and
// waits for its result. SignalStep records one decided step, its audit line and its model cost, in the
// workflow history.
type Orchestrator interface {
	Spawn(ctx context.Context, parent contracts.AgentIdentity, child contracts.Grant,
		spawnContext map[string]interface{}) (contracts.SpawnResponse, error)
	SignalStep(ctx context.Context, workflowID string, step contracts.StepSignal) error
}

// StepStore keeps each agent's recorded steps, keyed by agent ID, for self/state and self/steps.
// Forget drops the steps of the agent IDs (a rerun of their workflow).
type StepStore interface {
	State(ctx context.Context, agentID string) (contracts.SelfStateResponse, error)
	Record(ctx context.Context, agentID string, req contracts.RecordStepRequest) error
	Forget(ctx context.Context, agentIDs []string)
}
