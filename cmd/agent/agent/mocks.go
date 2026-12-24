package agent

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/contracts"
)

// MockGatewayAPI is a hand-written testify mock of gatewayAPI.
type MockGatewayAPI struct {
	mock.Mock
}

var _ gatewayAPI = (*MockGatewayAPI)(nil)

// SelfState mocks gatewayAPI.SelfState.
func (m *MockGatewayAPI) SelfState(ctx context.Context) (contracts.SelfStateResponse, error) {
	args := m.Called(ctx)
	return args.Get(0).(contracts.SelfStateResponse), args.Error(1)
}

// CompleteModel mocks gatewayAPI.CompleteModel.
func (m *MockGatewayAPI) CompleteModel(ctx context.Context, req contracts.ModelCompleteRequest) (contracts.ModelCompleteResponse, error) {
	args := m.Called(ctx, req)
	return args.Get(0).(contracts.ModelCompleteResponse), args.Error(1)
}

// CallTool mocks gatewayAPI.CallTool.
func (m *MockGatewayAPI) CallTool(ctx context.Context, tool string, req contracts.ToolCallRequest) (contracts.ToolResult, error) {
	args := m.Called(ctx, tool, req)
	return args.Get(0).(contracts.ToolResult), args.Error(1)
}

// Spawn mocks gatewayAPI.Spawn.
func (m *MockGatewayAPI) Spawn(ctx context.Context, req contracts.SpawnRequest) (contracts.SpawnResponse, error) {
	args := m.Called(ctx, req)
	return args.Get(0).(contracts.SpawnResponse), args.Error(1)
}

// RecordStep mocks gatewayAPI.RecordStep.
func (m *MockGatewayAPI) RecordStep(ctx context.Context, req contracts.RecordStepRequest) error {
	args := m.Called(ctx, req)
	return args.Error(0)
}
