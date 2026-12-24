package activities

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/contracts"
)

// MockPodLauncher is a hand-written testify mock of PodLauncher.
type MockPodLauncher struct {
	mock.Mock
}

// Launch records the call and returns the stubbed pod name and error.
func (m *MockPodLauncher) Launch(ctx context.Context, spec contracts.AgentPodSpec) (string, error) {
	args := m.Called(ctx, spec)
	return args.String(0), args.Error(1)
}

// Status records the call and returns the stubbed pod state and error.
func (m *MockPodLauncher) Status(ctx context.Context, podName string) (contracts.PodState, error) {
	args := m.Called(ctx, podName)
	return args.Get(0).(contracts.PodState), args.Error(1)
}

// Delete records the call and returns the stubbed error.
func (m *MockPodLauncher) Delete(ctx context.Context, podName string) error {
	args := m.Called(ctx, podName)
	return args.Error(0)
}

// Release records the call and returns the stubbed error.
func (m *MockPodLauncher) Release(ctx context.Context, agentID string) error {
	args := m.Called(ctx, agentID)
	return args.Error(0)
}

// MockAgentGateway is a hand-written testify mock of AgentGateway.
type MockAgentGateway struct {
	mock.Mock
}

// TenantOf records the call and returns the stubbed tenant and error.
func (m *MockAgentGateway) TenantOf(userID string) (string, error) {
	args := m.Called(userID)
	return args.String(0), args.Error(1)
}

// AdmitRoot records the call and returns the stubbed grant and error.
func (m *MockAgentGateway) AdmitRoot(ctx context.Context, workflowID, userID string) (contracts.Grant, error) {
	args := m.Called(ctx, workflowID, userID)
	return args.Get(0).(contracts.Grant), args.Error(1)
}

// FinalResult records the call and returns the stubbed result, done flag and error. A nil result stub is
// returned as a nil map.
func (m *MockAgentGateway) FinalResult(ctx context.Context, agentID string) (map[string]interface{}, bool, error) {
	args := m.Called(ctx, agentID)
	result, _ := args.Get(0).(map[string]interface{})
	return result, args.Bool(1), args.Error(2)
}

// EndGrant records the call and returns the stubbed error.
func (m *MockAgentGateway) EndGrant(ctx context.Context, agentID string) error {
	args := m.Called(ctx, agentID)
	return args.Error(0)
}

var _ PodLauncher = (*MockPodLauncher)(nil)
var _ AgentGateway = (*MockAgentGateway)(nil)
