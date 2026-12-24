package agent

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// gatewayAPI is the runtime's only seam to the outside: the five gateway calls on 8081.
// GatewayClient implements it. A refusal is a *DenyError that wraps the errs sentinel of its reason.
type gatewayAPI interface {
	SelfState(ctx context.Context) (contracts.SelfStateResponse, error)
	CompleteModel(ctx context.Context, req contracts.ModelCompleteRequest) (contracts.ModelCompleteResponse, error)
	CallTool(ctx context.Context, tool string, req contracts.ToolCallRequest) (contracts.ToolResult, error)
	Spawn(ctx context.Context, req contracts.SpawnRequest) (contracts.SpawnResponse, error)
	RecordStep(ctx context.Context, req contracts.RecordStepRequest) error
}
