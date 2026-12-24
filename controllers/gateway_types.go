package controllers

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// gatewayService is what the gateway controller needs from gateway.Service (caller-side interface).
type gatewayService interface {
	Identify(ctx context.Context, authorization string, xfcc []string) (contracts.AgentIdentity, error)
	RefuseUnauthenticated(ctx context.Context, kind, tool string) error
	CallTool(ctx context.Context, id contracts.AgentIdentity, tool string, req contracts.ToolCallRequest) (contracts.ToolCallResponse, error)
	CompleteModel(ctx context.Context, id contracts.AgentIdentity, req contracts.ModelCompleteRequest) (contracts.ModelCompleteResponse, error)
	Spawn(ctx context.Context, id contracts.AgentIdentity, req contracts.SpawnRequest) (contracts.SpawnResponse, error)
	SelfState(ctx context.Context, id contracts.AgentIdentity) (contracts.SelfStateResponse, error)
	RecordStep(ctx context.Context, id contracts.AgentIdentity, req contracts.RecordStepRequest) error
}

// secretRedactor is what the gateway controller needs from gateway.Scrubber (caller-side interface):
// the secret redaction of a text before it is logged.
type secretRedactor interface {
	Redact(text string) string
}

// auditRing is what the audit controller needs from gateway.AuditLog (caller-side interface).
type auditRing interface {
	Lines(agentID string) []contracts.AuditLine
}
