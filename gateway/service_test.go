package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

// ServiceTestSuite drives the gateway service over the real policy, registry, budgets and audit log,
// with a mocked model router and orchestrator, so the suite sees what the service sends to each.
type ServiceTestSuite struct {
	suite.Suite
	ctx          context.Context
	f            *serviceFixture
	router       *MockModelRouter
	orchestrator *MockOrchestrator
	service      *Service
	coordinator  contracts.AgentIdentity
}

func (suite *ServiceTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
	suite.router = &MockModelRouter{}
	suite.orchestrator = &MockOrchestrator{}
	suite.service = NewService(ServiceDeps{
		Verifier:           NewVerifier(suite.f.reviewer, suite.f.registry, "durin-agents"),
		Registry:           suite.f.registry,
		Policies:           suite.f.policies,
		Budgets:            suite.f.budgets,
		Auditor:            suite.f.audit,
		Injector:           NewInjector(suite.f.store),
		Scrubber:           NewScrubber(suite.f.store),
		Steps:              NewSteps(),
		Router:             suite.router,
		Orchestrator:       suite.orchestrator,
		RunTool:            StandInTools,
		Metrics:            suite.f.metrics,
		AgentNamespace:     "durin-agents",
		ModelReserveTokens: 1024,
		Now:                func() time.Time { return suite.f.clock },
	})
	suite.coordinator = contracts.AgentIdentity{
		AgentID:    "refund-user-b-order-7-coordinator",
		Role:       contracts.RoleCoordinator,
		UserID:     "user-b",
		Tenant:     "globex",
		WorkflowID: "refund-user-b-order-7",
	}
	grant, err := suite.f.policies.GrantForRoot(suite.ctx, suite.coordinator)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.service.admit(suite.ctx,
		ServiceAccountUsername("durin-agents", contracts.AgentServiceAccount(grant.AgentID)), grant))
}

func (suite *ServiceTestSuite) modelReply(cost float64) contracts.ModelResponse {
	return contracts.ModelResponse{
		Provider:  "fake",
		Model:     "fake",
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: "ok"},
		ToolCalls: []contracts.ToolCall{},
		Usage:     contracts.Usage{TokensIn: 10, TokensOut: 5, CostUSD: cost},
	}
}

func (suite *ServiceTestSuite) TestModelRequestCarriesWorkflowUserAndTenant() {
	var sent contracts.ModelRequest
	suite.router.On("Complete", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		sent = args.Get(1).(contracts.ModelRequest)
	}).Return(suite.modelReply(0), nil).Once()
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}},
	})

	suite.Require().NoError(err)
	suite.Equal("refund-user-b-order-7", sent.WorkflowID)
	suite.Equal("user-b", sent.UserID)
	suite.Equal("globex", sent.Tenant)
	suite.Equal(suite.coordinator.AgentID, sent.AgentID)
	suite.Equal(contracts.RoleCoordinator, sent.Role)
	suite.router.AssertExpectations(suite.T())
}

// TestModelRequestMessagesAreRedactedBeforeTheRouter: the agent's messages get secret redaction only,
// so an object naming another user still reaches the router.
func (suite *ServiceTestSuite) TestModelRequestMessagesAreRedactedBeforeTheRouter() {
	var sent contracts.ModelRequest
	suite.router.On("Complete", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		sent = args.Get(1).(contracts.ModelRequest)
	}).Return(suite.modelReply(0), nil).Once()
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	tools := []contracts.ToolSpec{{Name: "spawn", Description: "spawn a sub-agent",
		InputSchema: map[string]interface{}{"type": "object"}}}

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{
			{Role: contracts.MessageRoleUser, Content: "the key is " + testCanary},
			{Role: contracts.MessageRoleAssistant, Content: "calling", ToolCalls: []contracts.ToolCall{{
				ID: "call-1", Name: "spawn", Args: map[string]interface{}{
					"role":    "validator",
					"context": map[string]interface{}{ArgUserID: "user-a", "note": testCanary},
				},
			}}},
			{Role: contracts.MessageRoleTool, ToolCallID: "call-1", Content: "result " + testCanary + " end"},
		},
		Tools: tools,
	})

	suite.Require().NoError(err)
	suite.Equal([]contracts.Message{
		{Role: contracts.MessageRoleUser, Content: "the key is " + Redacted},
		{Role: contracts.MessageRoleAssistant, Content: "calling", ToolCalls: []contracts.ToolCall{{
			ID: "call-1", Name: "spawn", Args: map[string]interface{}{
				"role":    "validator",
				"context": map[string]interface{}{ArgUserID: "user-a", "note": Redacted},
			},
		}}},
		{Role: contracts.MessageRoleTool, ToolCallID: "call-1", Content: "result " + Redacted + " end"},
	}, sent.Messages)
	body, err := json.Marshal(sent)
	suite.Require().NoError(err)
	suite.NotContains(string(body), testCanary)
	suite.Equal(suite.coordinator.AgentID, sent.AgentID)
	suite.Equal(contracts.RoleCoordinator, sent.Role)
	suite.Equal("refund-user-b-order-7", sent.WorkflowID)
	suite.Equal("user-b", sent.UserID)
	suite.Equal("globex", sent.Tenant)
	grant, err := suite.f.policies.Grant(suite.ctx, suite.coordinator.AgentID)
	suite.Require().NoError(err)
	suite.Equal(grant.Tier, sent.Tier)
	suite.Equal(1024, sent.MaxTokens)
	// The tool specs also go through the redaction. These carry no secret, so the redaction leaves
	// them unchanged.
	suite.Equal(tools, sent.Tools)
	suite.router.AssertExpectations(suite.T())
}

// TestModelRequestToolSpecsAreRedactedBeforeTheRouter: the agent's tool specs are untrusted input too,
// so a secret in a description or anywhere in the input schema reaches the router redacted.
func (suite *ServiceTestSuite) TestModelRequestToolSpecsAreRedactedBeforeTheRouter() {
	var sent contracts.ModelRequest
	suite.router.On("Complete", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		sent = args.Get(1).(contracts.ModelRequest)
	}).Return(suite.modelReply(0), nil).Once()
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}},
		Tools: []contracts.ToolSpec{{Name: "spawn", Description: "use key " + testCanary,
			InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{
				"role": map[string]interface{}{"type": "string", "default": testCanary},
			}}}},
	})

	suite.Require().NoError(err)
	suite.Equal([]contracts.ToolSpec{{Name: "spawn", Description: "use key " + Redacted,
		InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"role": map[string]interface{}{"type": "string", "default": Redacted},
		}}}}, sent.Tools)
	body, err := json.Marshal(sent)
	suite.Require().NoError(err)
	suite.NotContains(string(body), testCanary)
	suite.router.AssertExpectations(suite.T())
}

func (suite *ServiceTestSuite) TestStepSignalCarriesTheModelCost() {
	suite.router.On("Complete", mock.Anything, mock.Anything).Return(suite.modelReply(0.0125), nil).Once()
	var signal contracts.StepSignal
	suite.orchestrator.On("SignalStep", mock.Anything, "refund-user-b-order-7", mock.Anything).Run(func(args mock.Arguments) {
		signal = args.Get(2).(contracts.StepSignal)
	}).Return(nil).Once()

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}},
	})

	suite.Require().NoError(err)
	suite.InDelta(0.0125, signal.CostUSD, 1e-12)
	suite.Equal(contracts.KindModel, signal.Line.Kind)
	suite.Equal(contracts.DecisionAllow, signal.Line.Decision)
	suite.Equal(10, signal.Line.TokensIn)
	suite.Equal(5, signal.Line.TokensOut)
	suite.NotEmpty(signal.Line.AuditID)
	suite.orchestrator.AssertExpectations(suite.T())
}

func (suite *ServiceTestSuite) TestSpawnRegistersTheChildServiceAccountBeforeTheWorkflow() {
	childID := "refund-user-b-order-7-validator-1"
	childSA := "system:serviceaccount:durin-agents:agent-" + childID
	var seenAtSpawn contracts.AgentIdentity
	var lookupErr error
	suite.orchestrator.On("Spawn", mock.Anything, suite.coordinator, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		seenAtSpawn, lookupErr = suite.f.registry.Lookup(suite.ctx, childSA)
	}).Return(contracts.SpawnResponse{AgentID: childID, Result: map[string]interface{}{"ok": true}}, nil).Once()
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	resp, err := suite.service.Spawn(suite.ctx, suite.coordinator, contracts.SpawnRequest{Role: contracts.RoleValidator})

	suite.Require().NoError(err)
	suite.Equal(childID, resp.AgentID)
	suite.Require().NoError(lookupErr, "the child SA must be registered when the orchestrator is called")
	suite.Equal(contracts.AgentIdentity{AgentID: childID, Role: contracts.RoleValidator, UserID: "user-b",
		Tenant: "globex", WorkflowID: "refund-user-b-order-7"}, seenAtSpawn)
	_, budget, err := suite.f.budgets.Remaining(suite.ctx, childID)
	suite.Require().NoError(err)
	suite.Positive(budget)
	suite.orchestrator.AssertExpectations(suite.T())
}

// validator admits a user-b validator spawned by the coordinator and returns its identity. The validator
// holds python, the tool the cross-user proposals below name.
func (suite *ServiceTestSuite) validator() contracts.AgentIdentity {
	grant, err := suite.f.policies.GrantFor(suite.ctx, suite.coordinator, contracts.RoleValidator)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.service.admit(suite.ctx,
		ServiceAccountUsername("durin-agents", contracts.AgentServiceAccount(grant.AgentID)), grant))
	return identityOf(grant)
}

// proposeOnce makes the mocked router answer one model turn with the given tool calls.
func (suite *ServiceTestSuite) proposeOnce(calls []contracts.ToolCall) {
	reply := suite.modelReply(0)
	reply.ToolCalls = calls
	suite.router.On("Complete", mock.Anything, mock.Anything).Return(reply, nil).Once()
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
}

// auditLines decodes every audit line written so far.
func (suite *ServiceTestSuite) auditLines() []contracts.AuditLine {
	var lines []contracts.AuditLine
	for _, raw := range strings.Split(strings.TrimSpace(suite.f.auditOut.String()), "\n") {
		if raw == "" {
			continue
		}
		var line contracts.AuditLine
		suite.Require().NoError(json.Unmarshal([]byte(raw), &line))
		lines = append(lines, line)
	}
	return lines
}

func (suite *ServiceTestSuite) crossUserProposal() contracts.ToolCall {
	return contracts.ToolCall{ID: "call-1", Name: ToolPython, Args: map[string]interface{}{
		"script": "order_lookup", ArgUserID: "user-a", ArgOrderID: "order-707"}}
}

func (suite *ServiceTestSuite) TestModelToolCallNamingAnotherUserReachesTheAgentUnchanged() {
	validator := suite.validator()
	suite.proposeOnce([]contracts.ToolCall{suite.crossUserProposal()})

	resp, err := suite.service.CompleteModel(suite.ctx, validator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "look up the order"}},
	})

	suite.Require().NoError(err)
	suite.Equal([]contracts.ToolCall{suite.crossUserProposal()}, resp.ToolCalls)
}

func (suite *ServiceTestSuite) TestModelToolCallArgsStillRedactSecrets() {
	validator := suite.validator()
	suite.proposeOnce([]contracts.ToolCall{{ID: "call-1", Name: ToolPython, Args: map[string]interface{}{
		"script":   "order_lookup " + testCanary,
		testCanary: "as a key",
		"nested":   map[string]interface{}{ArgUserID: "user-a", "note": testCanary},
	}}})

	resp, err := suite.service.CompleteModel(suite.ctx, validator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "look up the order"}},
	})

	suite.Require().NoError(err)
	body, err := json.Marshal(resp)
	suite.Require().NoError(err)
	suite.NotContains(string(body), testCanary)
	suite.Equal([]contracts.ToolCall{{ID: "call-1", Name: ToolPython, Args: map[string]interface{}{
		"script": "order_lookup " + Redacted,
		Redacted: "as a key",
		"nested": map[string]interface{}{ArgUserID: "user-a", "note": Redacted},
	}}}, resp.ToolCalls)
}

func (suite *ServiceTestSuite) TestModelContentStillRedactsSecrets() {
	validator := suite.validator()
	reply := suite.modelReply(0)
	reply.Message.Content = "the key is " + testCanary
	suite.router.On("Complete", mock.Anything, mock.Anything).Return(reply, nil).Once()
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	resp, err := suite.service.CompleteModel(suite.ctx, validator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}},
	})

	suite.Require().NoError(err)
	suite.Equal("the key is "+Redacted, resp.Message.Content)
}

func (suite *ServiceTestSuite) TestToolResultNamingAnotherUserIsStillDropped() {
	validator := suite.validator()
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)

	resp, err := suite.service.CallTool(suite.ctx, validator, ToolPython, contracts.ToolCallRequest{
		Args: map[string]interface{}{"script": "order_lookup"},
	})

	suite.Require().NoError(err)
	body, err := json.Marshal(resp)
	suite.Require().NoError(err)
	suite.Contains(string(body), standInOwnNote)
	suite.NotContains(string(body), standInForeignNote)
	suite.NotContains(string(body), StandInForeignUser)
}

func (suite *ServiceTestSuite) TestProposedCrossUserToolCallIsDeniedCrossUserWithOneAuditLine() {
	validator := suite.validator()
	suite.proposeOnce([]contracts.ToolCall{suite.crossUserProposal()})
	model, err := suite.service.CompleteModel(suite.ctx, validator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "look up the order"}},
	})
	suite.Require().NoError(err)
	suite.Require().Len(model.ToolCalls, 1)
	proposal := model.ToolCalls[0]

	_, err = suite.service.CallTool(suite.ctx, validator, proposal.Name, contracts.ToolCallRequest{Args: proposal.Args})

	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "the proposed call must be a decided deny, got %v", err)
	suite.Equal(contracts.ReasonCrossUser, denial.Reason)
	var toolLines []contracts.AuditLine
	for _, line := range suite.auditLines() {
		if line.Kind == contracts.KindTool {
			toolLines = append(toolLines, line)
		}
	}
	suite.Require().Len(toolLines, 1)
	suite.Equal(ToolPython, toolLines[0].Target)
	suite.Equal(contracts.DecisionDeny, toolLines[0].Decision)
	suite.Equal(contracts.ReasonCrossUser, toolLines[0].Reason)
	suite.Equal(denial.AuditID, toolLines[0].AuditID)
	suite.Equal("user-b", toolLines[0].User)
}

func TestServiceTestSuite(t *testing.T) {
	suite.Run(t, new(ServiceTestSuite))
}
