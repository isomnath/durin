package controllers

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/contracts"
)

// MockRefundService is the hand-written testify mock of refundService.
type MockRefundService struct {
	mock.Mock
}

var _ refundService = (*MockRefundService)(nil)

// Submit records the call and returns the stubbed response and error.
func (m *MockRefundService) Submit(ctx context.Context, req contracts.CreateRefundRequest) (contracts.CreateRefundResponse, error) {
	args := m.Called(ctx, req)
	return args.Get(0).(contracts.CreateRefundResponse), args.Error(1)
}

// Status records the call and returns the stubbed status and error.
func (m *MockRefundService) Status(ctx context.Context, refundID string) (contracts.RefundStatusResponse, error) {
	args := m.Called(ctx, refundID)
	return args.Get(0).(contracts.RefundStatusResponse), args.Error(1)
}
