package gateway

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/contracts"
)

// MockSecretStore is a hand-written testify mock of SecretStore.
type MockSecretStore struct {
	mock.Mock
}

// Get records the call and returns the stubbed value and error.
func (m *MockSecretStore) Get(key string) (string, error) {
	args := m.Called(key)
	return args.String(0), args.Error(1)
}

// MockExecutor is a hand-written testify mock of Executor.
type MockExecutor struct {
	mock.Mock
}

// Run records the call and returns the stubbed result and error.
func (m *MockExecutor) Run(ctx context.Context, req contracts.ExecRequest) (contracts.ExecResult, error) {
	args := m.Called(ctx, req)
	return args.Get(0).(contracts.ExecResult), args.Error(1)
}

// MockTokenReviewer is a hand-written testify mock of TokenReviewer.
type MockTokenReviewer struct {
	mock.Mock
}

// Review records the call and returns the stubbed username and error.
func (m *MockTokenReviewer) Review(ctx context.Context, token string) (string, error) {
	args := m.Called(ctx, token)
	return args.String(0), args.Error(1)
}

// MockModelRouter is a hand-written testify mock of ModelRouter.
type MockModelRouter struct {
	mock.Mock
}

// Complete records the call and returns the stubbed response and error.
func (m *MockModelRouter) Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error) {
	args := m.Called(ctx, req)
	return args.Get(0).(contracts.ModelResponse), args.Error(1)
}

// MockOrchestrator is a hand-written testify mock of Orchestrator.
type MockOrchestrator struct {
	mock.Mock
}

// Spawn records the call and returns the stubbed spawn response and error.
func (m *MockOrchestrator) Spawn(ctx context.Context, parent contracts.AgentIdentity, child contracts.Grant,
	spawnContext map[string]interface{}) (contracts.SpawnResponse, error) {
	args := m.Called(ctx, parent, child, spawnContext)
	return args.Get(0).(contracts.SpawnResponse), args.Error(1)
}

// SignalStep records the call and returns the stubbed error.
func (m *MockOrchestrator) SignalStep(ctx context.Context, workflowID string, step contracts.StepSignal) error {
	args := m.Called(ctx, workflowID, step)
	return args.Error(0)
}

// MockAgentReleaser is a hand-written testify mock of AgentReleaser.
type MockAgentReleaser struct {
	mock.Mock
}

// Release records the call and returns the stubbed error.
func (m *MockAgentReleaser) Release(ctx context.Context, agentID string) error {
	args := m.Called(ctx, agentID)
	return args.Error(0)
}
