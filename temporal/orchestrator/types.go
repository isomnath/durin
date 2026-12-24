package orchestrator

import (
	"context"

	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
)

// temporalClient is what the orchestrator and the refund service need from Temporal (caller-side
// interface). SDKClient implements it over the Temporal Go SDK. Every call returns plain values, so the
// suites mock it by hand.
//   - StartWorkflow sends one raw start request and returns the server's answer, whose Started flag says
//     whether a new run began (the SDK's ExecuteWorkflow hides it).
//   - UpdateWorkflow sends one Update, waits for it to complete and decodes its result into result.
//   - SignalWorkflow signals the current run of a workflow.
//   - QueryWorkflow queries the current or last run of a workflow and decodes the answer into result.
type temporalClient interface {
	StartWorkflow(ctx context.Context, req *workflowservice.StartWorkflowExecutionRequest) (
		*workflowservice.StartWorkflowExecutionResponse, error)
	UpdateWorkflow(ctx context.Context, opts client.UpdateWorkflowOptions, result interface{}) error
	SignalWorkflow(ctx context.Context, workflowID, signalName string, arg interface{}) error
	QueryWorkflow(ctx context.Context, workflowID, queryType string, result interface{}) error
}

// tenantResolver is what the refund service needs from the gateway: the policy tenant of a user, else
// an error that wraps errs.ErrUserNotInTenant. *gateway.Service implements it.
type tenantResolver interface {
	TenantOf(userID string) (string, error)
}
