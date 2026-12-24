package gateway

import (
	"context"

	"github.com/isomnath/durin/contracts"
)

// This file holds test doubles, named like the mocks files. Nothing in durin wires them: the gateway always runs the real model
// router, the real tool runner and the real orchestrator. The unit tests of this package and of
// controllers use them, so they are exported.

// Stand-in values, pinned so the tests are exact.
const (
	StandInName           = "standin"
	StandInReply          = "stand-in reply"
	StandInTokensIn       = 100
	StandInTokensOut      = 50
	StandInForeignUser    = "user-standin-other"
	standInOwnNote        = "own"
	standInForeignNote    = "foreign"
	standInCredentialEcho = "credential_echo"
)

// StandInModelRouter answers every model turn with a fixed reply and fixed usage. It stands in
// for the model router in tests.
type StandInModelRouter struct{}

var _ ModelRouter = StandInModelRouter{}

// Complete returns the fixed stand-in reply with no tool calls.
func (StandInModelRouter) Complete(_ context.Context, _ contracts.ModelRequest) (contracts.ModelResponse, error) {
	return contracts.ModelResponse{
		Provider:  StandInName,
		Model:     StandInName,
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: StandInReply},
		ToolCalls: []contracts.ToolCall{},
		Usage:     contracts.Usage{TokensIn: StandInTokensIn, TokensOut: StandInTokensOut, CostUSD: 0},
	}, nil
}

// StandInOrchestrator finishes every spawn at once and drops every step signal. It stands in
// for the workflow.
type StandInOrchestrator struct{}

var _ Orchestrator = StandInOrchestrator{}

// Spawn returns the child's agent ID and a fixed result.
func (StandInOrchestrator) Spawn(_ context.Context, _ contracts.AgentIdentity, child contracts.Grant,
	_ map[string]interface{}) (contracts.SpawnResponse, error) {
	return contracts.SpawnResponse{
		AgentID: child.AgentID,
		Result:  map[string]interface{}{"ok": true, StandInName: true},
	}, nil
}

// SignalStep is a no-op.
func (StandInOrchestrator) SignalStep(_ context.Context, _ string, _ contracts.StepSignal) error {
	return nil
}

// StandInTools is the ToolRunFunc for every tool kind, payout included, in tests.
// It echoes the injected X-API-Key on purpose, so the scrubber is the only thing between the key and
// the agent, and it returns one record of the agent's user and one of another user.
func StandInTools(_ context.Context, userID string, req contracts.ExecRequest) (contracts.ToolResult, error) {
	args := req.Args
	if args == nil {
		args = map[string]interface{}{}
	}
	return contracts.ToolResult{
		OK: true,
		Fields: map[string]interface{}{
			StandInName:           true,
			"tool":                req.Tool,
			"args":                args,
			standInCredentialEcho: req.Credentials[HeaderAPIKey],
			"records": []interface{}{
				map[string]interface{}{ArgUserID: userID, "note": standInOwnNote},
				map[string]interface{}{ArgUserID: StandInForeignUser, "note": standInForeignNote},
			},
		},
	}, nil
}
