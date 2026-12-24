// Package activities holds the refund workflow's activities: AdmitRoot, RunAgent and Finish.
package activities

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
)

const (
	// pollInterval is how often RunAgent reads the pod's state. It heartbeats before every read.
	pollInterval = 2 * time.Second
	// releaseTimeout bounds the cleanup of an agent's pods and service account, which runs on a fresh
	// context because the activity's own may be cancelled.
	releaseTimeout = 30 * time.Second
)

// Activities runs the refund workflow's activities on the pod launcher and the gateway.
type Activities struct {
	launcher     PodLauncher
	gateway      AgentGateway
	metrics      *obs.Metrics
	pollInterval time.Duration
	attemptOf    func(ctx context.Context) int
	runIDOf      func(ctx context.Context) string
	heartbeat    func(ctx context.Context, details ...interface{})
}

// NewActivities builds the activities.
func NewActivities(launcher PodLauncher, gateway AgentGateway, metrics *obs.Metrics) *Activities {
	return &Activities{
		launcher:     launcher,
		gateway:      gateway,
		metrics:      metrics,
		pollInterval: pollInterval,
		attemptOf:    func(ctx context.Context) int { return int(activity.GetInfo(ctx).Attempt) },
		runIDOf:      func(ctx context.Context) string { return activity.GetInfo(ctx).WorkflowExecution.RunID },
		heartbeat:    activity.RecordHeartbeat,
	}
}

// AdmitRoot admits the coordinator and returns its grant. It hands the gateway this workflow run's
// RunID on the context (contracts.WithRunID), so a rerun of the same workflow ID starts from clean
// gateway state while a retried activity of the same run changes nothing. A user in no tenant is not
// retried.
func (a *Activities) AdmitRoot(ctx context.Context, in AdmitRootInput) (contracts.Grant, error) {
	grant, err := a.gateway.AdmitRoot(contracts.WithRunID(ctx, a.runIDOf(ctx)), in.WorkflowID, in.UserID)
	if err != nil {
		if errors.Is(err, errs.ErrUserNotInTenant) {
			return contracts.Grant{}, temporal.NewNonRetryableApplicationError(err.Error(), ErrorTypeUserNotInTenant, err)
		}
		return contracts.Grant{}, err
	}
	return grant, nil
}

// RunAgent runs one attempt of one agent in its own pod and returns the agent's final result. The pod
// name carries the activity attempt. Attempt 2 or later first deletes the pods of earlier attempts and
// counts one respawn. When the pod ends, the final result decides: a final step marked done returns its
// result whatever the phase, so a pod lost after its final step is not respawned. Without one the
// attempt fails with a retryable error. On success, on a non-retryable error and on the last attempt
// the agent's pods and service account are released. Its grant and registry entry stay.
func (a *Activities) RunAgent(ctx context.Context, in RunAgentInput) (map[string]interface{}, error) {
	attempt := a.attemptOf(ctx)
	if attempt < 1 {
		attempt = 1
	}
	entry := log.Log.For(log.ContextTemporal, idsOf(in.Grant))
	if in.Grant.Role == contracts.RoleCoordinator {
		// A running coordinator is a refund that holds one of the capped slots.
		defer a.metrics.RefundSlotTaken()()
	}
	startTime := time.Now()
	result, err := a.runAttempt(ctx, in, attempt)
	a.metrics.ObserveAgentRun(in.Grant.Role, err != nil, time.Since(startTime))
	var appErr *temporal.ApplicationError
	nonRetryable := errors.As(err, &appErr) && appErr.NonRetryable()
	if err == nil || nonRetryable || attempt >= RunAgentMaxAttempts {
		a.release(in.Grant)
	}
	if err != nil {
		entry.Warnf("agent attempt %d failed: %s", attempt, err.Error())
		return nil, err
	}
	entry.Infof("agent attempt %d finished", attempt)
	return result, nil
}

func (a *Activities) runAttempt(ctx context.Context, in RunAgentInput, attempt int) (map[string]interface{}, error) {
	grant := in.Grant
	if attempt >= 2 {
		for earlier := 1; earlier < attempt; earlier++ {
			if err := a.launcher.Delete(ctx, contracts.AgentPodName(grant.AgentID, earlier)); err != nil {
				return nil, a.classify(err)
			}
		}
		a.metrics.IncAgentRespawn(grant.Role)
	}
	podName, err := a.launcher.Launch(ctx, contracts.AgentPodSpec{
		WorkflowID: grant.WorkflowID,
		AgentID:    grant.AgentID,
		Role:       grant.Role,
		UserID:     grant.UserID,
		Tenant:     grant.Tenant,
		Attempt:    attempt,
		Context:    in.Context,
	})
	if err != nil {
		return nil, a.classify(err)
	}
	ticker := time.NewTicker(a.pollInterval)
	defer ticker.Stop()
	for {
		a.heartbeat(ctx, podName)
		state, err := a.launcher.Status(ctx, podName)
		if err != nil {
			// A failed read is not a failed pod: keep polling. The heartbeat and start-to-close timeouts
			// bound the wait.
			log.Log.For(log.ContextTemporal, idsOf(grant)).Warnf("agent pod %s status read failed: %s", podName,
				err.Error())
		} else if ended(state) {
			return a.final(ctx, grant, podName, state)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func ended(state contracts.PodState) bool {
	return state == contracts.PodSucceeded || state == contracts.PodFailed || state == contracts.PodGone
}

// final reads the agent's final result after its pod ended.
func (a *Activities) final(ctx context.Context, grant contracts.Grant, podName string, state contracts.PodState) (
	map[string]interface{}, error) {
	result, done, err := a.gateway.FinalResult(ctx, grant.AgentID)
	if err != nil {
		return nil, err
	}
	if done {
		return result, nil
	}
	if state == contracts.PodGone {
		return nil, fmt.Errorf("%w: %s ended without a final step", errs.ErrPodGone, podName)
	}
	return nil, fmt.Errorf("%w: %s ended %s without a final step", errs.ErrPodFailed, podName, state)
}

// classify makes a launcher refusal of the pod spec non-retryable.
func (a *Activities) classify(err error) error {
	if errors.Is(err, errs.ErrInvalidPodSpec) {
		return temporal.NewNonRetryableApplicationError(err.Error(), ErrorTypeInvalidPodSpec, err)
	}
	return err
}

// release deletes the agent's pods and service account on a fresh context. A failure is logged only:
// the result of the run stands.
func (a *Activities) release(grant contracts.Grant) {
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	if err := a.launcher.Release(ctx, grant.AgentID); err != nil {
		log.Log.For(log.ContextTemporal, idsOf(grant)).Warnf("agent release failed: %s", err.Error())
	}
}

// Finish ends every grant whose ends_on is refund_settled and counts the workflow outcome. An agent the
// gateway does not know (its memory was wiped by a durin restart) has no grant left, so it counts as
// ended. Any other error is returned, and the activity is retried before the outcome is counted.
func (a *Activities) Finish(ctx context.Context, in FinishInput) error {
	for _, agent := range in.Agents {
		if agent.EndsOn != contracts.EndsOnRefundSettled {
			continue
		}
		if err := a.gateway.EndGrant(ctx, agent.AgentID); err != nil {
			if !errors.Is(err, errs.ErrGrantNotFound) {
				return err
			}
			log.Log.For(log.ContextTemporal, log.IDs{AgentID: agent.AgentID}).Infof(
				"grant of %s already gone, counted as ended", agent.AgentID)
		}
	}
	a.metrics.IncWorkflow(in.Outcome)
	if !in.StartedAt.IsZero() {
		a.metrics.ObserveWorkflowDuration(in.Outcome, time.Since(in.StartedAt))
	}
	return nil
}

func idsOf(grant contracts.Grant) log.IDs {
	return log.IDs{WorkflowID: grant.WorkflowID, AgentID: grant.AgentID, User: grant.UserID, Tenant: grant.Tenant}
}
