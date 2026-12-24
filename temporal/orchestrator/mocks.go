package orchestrator

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
)

// MockTemporalClient is a hand-written testify mock of temporalClient. A test fills an Update or query
// result through Run on the call.
type MockTemporalClient struct {
	mock.Mock
}

// StartWorkflow records the call and returns the stubbed response and error. A nil response stub is
// returned as nil.
func (m *MockTemporalClient) StartWorkflow(ctx context.Context, req *workflowservice.StartWorkflowExecutionRequest) (
	*workflowservice.StartWorkflowExecutionResponse, error) {
	args := m.Called(ctx, req)
	resp, _ := args.Get(0).(*workflowservice.StartWorkflowExecutionResponse)
	return resp, args.Error(1)
}

// UpdateWorkflow records the call and returns the stubbed error.
func (m *MockTemporalClient) UpdateWorkflow(ctx context.Context, opts client.UpdateWorkflowOptions, result interface{}) error {
	args := m.Called(ctx, opts, result)
	return args.Error(0)
}

// SignalWorkflow records the call and returns the stubbed error.
func (m *MockTemporalClient) SignalWorkflow(ctx context.Context, workflowID, signalName string, arg interface{}) error {
	args := m.Called(ctx, workflowID, signalName, arg)
	return args.Error(0)
}

// QueryWorkflow records the call and returns the stubbed error.
func (m *MockTemporalClient) QueryWorkflow(ctx context.Context, workflowID, queryType string, result interface{}) error {
	args := m.Called(ctx, workflowID, queryType, result)
	return args.Error(0)
}

// MockTenantResolver is a hand-written testify mock of tenantResolver.
type MockTenantResolver struct {
	mock.Mock
}

// TenantOf records the call and returns the stubbed tenant and error.
func (m *MockTenantResolver) TenantOf(userID string) (string, error) {
	args := m.Called(userID)
	return args.String(0), args.Error(1)
}

var _ temporalClient = (*MockTemporalClient)(nil)
var _ tenantResolver = (*MockTenantResolver)(nil)
