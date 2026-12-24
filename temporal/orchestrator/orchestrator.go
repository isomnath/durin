// Package orchestrator holds durin's two Temporal-facing services: Orchestrator, the gateway's seam to
// the refund workflow, and RefundService, behind the refund API. Neither gateway/ nor k8s/ imports it.
package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/temporal/workflows"
)

// signalTimeout bounds one agent-step signal. The gateway sends it inside every decision, so a Temporal
// that does not answer must not hold the agent's call for long.
const signalTimeout = 5 * time.Second

// Orchestrator implements gateway.Orchestrator on Temporal. Spawn sends the spawn Update and waits for
// the child's result. SignalStep sends the agent-step signal.
type Orchestrator struct {
	client       temporalClient
	spawnTimeout time.Duration
}

// NewOrchestrator builds the orchestrator. spawnTimeout is TEMPORAL_SPAWN_TIMEOUT_MS, the longest a spawn
// waits for its child.
func NewOrchestrator(c temporalClient, spawnTimeout time.Duration) *Orchestrator {
	return &Orchestrator{client: c, spawnTimeout: spawnTimeout}
}

// Spawn sends Update spawn to the parent's workflow with the child grant and the spawn context. The
// Update ID is the child's agent ID, so a repeated Update is deduplicated by Temporal. Every Temporal
// error, a missing workflow and a refused Update included, wraps errs.ErrUpstreamUnavailable, so the
// gateway answers 503.
func (o *Orchestrator) Spawn(ctx context.Context, parent contracts.AgentIdentity, child contracts.Grant,
	spawnContext map[string]interface{}) (contracts.SpawnResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, o.spawnTimeout)
	defer cancel()
	var resp contracts.SpawnResponse
	err := o.client.UpdateWorkflow(ctx, client.UpdateWorkflowOptions{
		UpdateID:     child.AgentID,
		WorkflowID:   parent.WorkflowID,
		UpdateName:   workflows.UpdateSpawn,
		Args:         []interface{}{workflows.SpawnInput{Grant: child, Context: spawnContext}},
		WaitForStage: client.WorkflowUpdateStageCompleted,
	}, &resp)
	if err != nil {
		return contracts.SpawnResponse{}, fmt.Errorf("%w: spawn update %s on workflow %s: %s",
			errs.ErrUpstreamUnavailable, child.AgentID, parent.WorkflowID, err.Error())
	}
	return resp, nil
}

// SignalStep sends signal agent-step with the step to the workflow. The error text is fixed (no
// Temporal server text), so the gateway's warn line is stable: a missing workflow is "workflow not
// found", anything else "temporal unavailable".
func (o *Orchestrator) SignalStep(ctx context.Context, workflowID string, step contracts.StepSignal) error {
	ctx, cancel := context.WithTimeout(ctx, signalTimeout)
	defer cancel()
	err := o.client.SignalWorkflow(ctx, workflowID, workflows.SignalAgentStep, step)
	if err == nil {
		return nil
	}
	cause := "temporal unavailable"
	var notFound *serviceerror.NotFound
	if errors.As(err, &notFound) {
		cause = "workflow not found"
	}
	return fmt.Errorf("%w: signal %s to workflow %s: %s", errs.ErrUpstreamUnavailable, workflows.SignalAgentStep,
		workflowID, cause)
}
