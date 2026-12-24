package controllers

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/contracts"
)

// MockGatewayService is the hand-written testify mock of gatewayService.
type MockGatewayService struct {
	mock.Mock
}

var _ gatewayService = (*MockGatewayService)(nil)

func (m *MockGatewayService) Identify(ctx context.Context, authorization string, xfcc []string) (contracts.AgentIdentity, error) {
	args := m.Called(ctx, authorization, xfcc)
	return args.Get(0).(contracts.AgentIdentity), args.Error(1)
}

func (m *MockGatewayService) RefuseUnauthenticated(ctx context.Context, kind, tool string) error {
	args := m.Called(ctx, kind, tool)
	return args.Error(0)
}

func (m *MockGatewayService) CallTool(ctx context.Context, id contracts.AgentIdentity, tool string,
	req contracts.ToolCallRequest) (contracts.ToolCallResponse, error) {
	args := m.Called(ctx, id, tool, req)
	return args.Get(0).(contracts.ToolCallResponse), args.Error(1)
}

func (m *MockGatewayService) CompleteModel(ctx context.Context, id contracts.AgentIdentity,
	req contracts.ModelCompleteRequest) (contracts.ModelCompleteResponse, error) {
	args := m.Called(ctx, id, req)
	return args.Get(0).(contracts.ModelCompleteResponse), args.Error(1)
}

func (m *MockGatewayService) Spawn(ctx context.Context, id contracts.AgentIdentity,
	req contracts.SpawnRequest) (contracts.SpawnResponse, error) {
	args := m.Called(ctx, id, req)
	return args.Get(0).(contracts.SpawnResponse), args.Error(1)
}

func (m *MockGatewayService) SelfState(ctx context.Context, id contracts.AgentIdentity) (contracts.SelfStateResponse, error) {
	args := m.Called(ctx, id)
	return args.Get(0).(contracts.SelfStateResponse), args.Error(1)
}

func (m *MockGatewayService) RecordStep(ctx context.Context, id contracts.AgentIdentity, req contracts.RecordStepRequest) error {
	args := m.Called(ctx, id, req)
	return args.Error(0)
}

// MockAuditRing is the hand-written testify mock of auditRing.
type MockAuditRing struct {
	mock.Mock
}

var _ auditRing = (*MockAuditRing)(nil)

func (m *MockAuditRing) Lines(agentID string) []contracts.AuditLine {
	args := m.Called(agentID)
	return args.Get(0).([]contracts.AuditLine)
}
