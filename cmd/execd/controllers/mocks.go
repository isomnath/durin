package controllers

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/contracts"
)

// MockRunService is the hand-written testify mock of runService.
type MockRunService struct {
	mock.Mock
}

var _ runService = (*MockRunService)(nil)

func (m *MockRunService) Run(ctx context.Context, request contracts.ExecRequest, apiKey string) (contracts.ExecResult, error) {
	args := m.Called(ctx, request, apiKey)
	return args.Get(0).(contracts.ExecResult), args.Error(1)
}
