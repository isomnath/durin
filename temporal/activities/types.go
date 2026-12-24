package activities

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// PodLauncher starts, watches and deletes one agent pod.
// Release deletes every pod of the agent and its service account. A missing pod or service account is not
// an error.
type PodLauncher interface {
	Launch(ctx context.Context, spec contracts.AgentPodSpec) (podName string, err error)
	Status(ctx context.Context, podName string) (contracts.PodState, error)
	Delete(ctx context.Context, podName string) error
	Release(ctx context.Context, agentID string) error
}

// AgentGateway is the workflow's seam to the gateway's in-memory state. *gateway.Service
// implements it.
//   - TenantOf returns the policy tenant of a user, else errs.ErrUserNotInTenant.
//   - AdmitRoot builds the coordinator identity, its grant, its budget and its registry entry for SA
//     agent-<agent_id>. A second call returns the stored grant.
//   - FinalResult returns the result of the agent's last recorded step when it has done true, scrubbed for
//     the agent's user. done is false otherwise. The result is agent-reported: it can end a run, never
//     widen a grant.
//   - EndGrant ends the agent's grant at once.
type AgentGateway interface {
	TenantOf(userID string) (string, error)
	AdmitRoot(ctx context.Context, workflowID, userID string) (contracts.Grant, error)
	FinalResult(ctx context.Context, agentID string) (result map[string]interface{}, done bool, err error)
	EndGrant(ctx context.Context, agentID string) error
}
