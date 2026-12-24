package gateway

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
)

// refundIDRule is contracts.RefundIDPattern compiled. AdmitRoot accepts only a workflow ID that matches.
var refundIDRule = regexp.MustCompile(contracts.RefundIDPattern)

// The four methods below are the workflow's seam to the gateway (activities.AgentGateway). The
// compile-time assertion lives in dependencies/, so gateway/ never imports temporal/.

// TenantOf returns the policy tenant of a user. A user in no tenant wraps errs.ErrUserNotInTenant.
func (s *Service) TenantOf(userID string) (string, error) {
	tenant, ok := s.policies.TenantOf(userID)
	if !ok {
		return "", fmt.Errorf("%w: user %s", errs.ErrUserNotInTenant, userID)
	}
	return tenant, nil
}

// AdmitRoot admits the coordinator of a refund workflow: the workflow ID must match
// contracts.RefundIDPattern and start with refund-<user_id>-, the user must be in a policy tenant, and
// the coordinator ID <workflow_id>-coordinator must match contracts.AgentIDPattern. It then builds the
// grant (GrantForRoot), opens the budget and registers SA agent-<agent_id>.
//
// The RunID on ctx (contracts.RunIDFrom) tells a rerun from a retry. The first RunID seen for a
// workflow is recorded. A different RunID later is a rerun: the old run's own agents (resetWorkflow)
// are released and forgotten first, so the rerun starts with fresh budgets, pool, caps, spawn counts,
// steps, grants and registry entries. The same RunID, or none, changes nothing: a second call returns
// the stored grant unchanged and keeps the budget's used tokens (a retried activity).
func (s *Service) AdmitRoot(ctx context.Context, workflowID, userID string) (contracts.Grant, error) {
	if !refundIDRule.MatchString(workflowID) || !strings.HasPrefix(workflowID, "refund-"+userID+"-") {
		return contracts.Grant{}, fmt.Errorf("gateway: workflow %q is not a refund of user %q", workflowID, userID)
	}
	tenant, err := s.TenantOf(userID)
	if err != nil {
		return contracts.Grant{}, err
	}
	s.runsMu.Lock()
	defer s.runsMu.Unlock()
	if runID := contracts.RunIDFrom(ctx); runID != "" {
		if previous, seen := s.runs[workflowID]; seen && previous != runID {
			if err := s.resetWorkflow(ctx, workflowID); err != nil {
				return contracts.Grant{}, err
			}
		}
		s.runs[workflowID] = runID
	}
	agentID := contracts.CoordinatorAgentID(workflowID)
	if err := checkAgentID(agentID); err != nil {
		return contracts.Grant{}, err
	}
	grant, err := s.policies.GrantForRoot(ctx, contracts.AgentIdentity{
		AgentID:    agentID,
		Role:       contracts.RoleCoordinator,
		UserID:     userID,
		Tenant:     tenant,
		WorkflowID: workflowID,
	})
	if err != nil {
		return contracts.Grant{}, err
	}
	if err := s.admit(ctx, s.agentServiceAccount(agentID), grant); err != nil {
		return contracts.Grant{}, err
	}
	return grant, nil
}

// resetWorkflow releases the pods and service accounts of the workflow's own agents (no releaser: none),
// then forgets their grants, spawn counts, budgets and the pool, tool-call counts, steps and registry
// entries. A failed release returns before anything is forgotten and before the new RunID is recorded,
// so the retried AdmitRoot activity repeats the whole reset. The audit ring and the metrics keep the
// old run's lines and counts.
func (s *Service) resetWorkflow(ctx context.Context, workflowID string) error {
	agentIDs := s.policies.WorkflowAgents(workflowID)
	if s.releaser != nil {
		for _, agentID := range agentIDs {
			if err := s.releaser.Release(ctx, agentID); err != nil {
				return fmt.Errorf("gateway: release %s of the previous run of %s: %w", agentID, workflowID, err)
			}
		}
	}
	agentIDs = s.policies.ForgetWorkflow(workflowID)
	s.budgets.ForgetWorkflow(ctx, workflowID, agentIDs)
	s.calls.Forget(agentIDs)
	s.steps.Forget(ctx, agentIDs)
	s.registry.ForgetAgents(ctx, agentIDs)
	s.spawnsMu.Lock()
	for _, agentID := range agentIDs {
		delete(s.spawnOrdinals, agentID)
	}
	s.spawnsMu.Unlock()
	log.Log.For(log.ContextGateway, log.IDs{WorkflowID: workflowID}).Infof(
		"rerun of %s: %d agents of the previous run released and forgotten", workflowID, len(agentIDs))
	return nil
}

// FinalResult returns the result of the agent's last recorded step when that result has done set to
// the boolean true, scrubbed for the user of the agent's grant. done is false for an agent with no
// steps or whose last step is not done. The result is agent-reported: it can end a run, never widen a
// grant.
func (s *Service) FinalResult(ctx context.Context, agentID string) (map[string]interface{}, bool, error) {
	state, err := s.steps.State(ctx, agentID)
	if err != nil {
		return nil, false, err
	}
	var last map[string]interface{}
	for _, step := range state.Results {
		if step.Step == state.LastCompletedStep {
			last = step.Result
		}
	}
	if done, ok := last[contracts.StepKeyDone].(bool); !ok || !done {
		return nil, false, nil
	}
	grant, err := s.policies.Grant(ctx, agentID)
	if err != nil {
		return nil, false, err
	}
	scrubbed := map[string]interface{}{}
	if err := s.scrubber.ScrubInto(last, grant.UserID, &scrubbed); err != nil {
		return nil, false, err
	}
	return scrubbed, true, nil
}

// EndGrant ends the agent's grant at once. Every later call of the agent is denied grant_expired.
func (s *Service) EndGrant(ctx context.Context, agentID string) error {
	return s.policies.ExpireGrant(ctx, agentID)
}
