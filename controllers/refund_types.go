package controllers

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// refundService is what the refund controller needs from orchestrator.RefundService (caller-side
// interface).
type refundService interface {
	Submit(ctx context.Context, req contracts.CreateRefundRequest) (contracts.CreateRefundResponse, error)
	Status(ctx context.Context, refundID string) (contracts.RefundStatusResponse, error)
}
