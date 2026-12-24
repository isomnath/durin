package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// ModelBudgetTestSuite drives CompleteModel over the real budgets with a mocked router, to pin how a
// model call is metered: the reserve covers the input estimate plus the output allowance, an estimate
// that does not fit is a budget_exhausted deny, and a reply without usage is charged its full hold.
type ModelBudgetTestSuite struct {
	suite.Suite
	ctx          context.Context
	f            *serviceFixture
	router       *MockModelRouter
	orchestrator *MockOrchestrator
	service      *Service
	coordinator  contracts.AgentIdentity
}

func (suite *ModelBudgetTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
	suite.router = &MockModelRouter{}
	suite.orchestrator = &MockOrchestrator{}
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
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

// request is a model call whose redacted messages and tools encode to about bytes JSON bytes.
func (suite *ModelBudgetTestSuite) request(bytes int) contracts.ModelCompleteRequest {
	return contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: strings.Repeat("x", bytes)}},
		Tools:    []contracts.ToolSpec{{Name: "spawn", Description: "spawn a sub-agent"}},
	}
}

// estimate is the gateway's input estimate of req: ceil(JSON bytes of messages plus tools / 4).
func (suite *ModelBudgetTestSuite) estimate(req contracts.ModelCompleteRequest) int {
	messages, err := json.Marshal(req.Messages)
	suite.Require().NoError(err)
	tools, err := json.Marshal(req.Tools)
	suite.Require().NoError(err)
	return (len(messages) + len(tools) + 3) / 4
}

// coordinatorBudget is the coordinator's token_budget in policy/policy.yaml, which this suite loads.
const coordinatorBudget = 90000

// spend settles tokens on the coordinator's account outside any model call.
func (suite *ModelBudgetTestSuite) spend(tokens int) {
	reservationID, err := suite.f.budgets.Reserve(suite.ctx, suite.coordinator.AgentID, 1)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.f.budgets.Settle(suite.ctx, reservationID, contracts.Usage{TokensIn: tokens}))
}

func (suite *ModelBudgetTestSuite) used() int {
	used, _, err := suite.f.budgets.Remaining(suite.ctx, suite.coordinator.AgentID)
	suite.Require().NoError(err)
	return used
}

func (suite *ModelBudgetTestSuite) reply(usage contracts.Usage) contracts.ModelResponse {
	return contracts.ModelResponse{
		Provider:  "fake",
		Model:     "fake",
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: "ok"},
		ToolCalls: []contracts.ToolCall{},
		Usage:     usage,
	}
}

func (suite *ModelBudgetTestSuite) modelLines() []contracts.AuditLine {
	var lines []contracts.AuditLine
	for _, raw := range strings.Split(strings.TrimSpace(suite.f.auditOut.String()), "\n") {
		if raw == "" {
			continue
		}
		var line contracts.AuditLine
		suite.Require().NoError(json.Unmarshal([]byte(raw), &line))
		if line.Kind == contracts.KindModel {
			lines = append(lines, line)
		}
	}
	return lines
}

func (suite *ModelBudgetTestSuite) TestReserveHoldsTheInputEstimatePlusTheOutputAllowance() {
	req := suite.request(4000)
	estimate := suite.estimate(req)
	var heldDuringCall int
	var sent contracts.ModelRequest
	suite.router.On("Complete", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		sent = args.Get(1).(contracts.ModelRequest)
		heldDuringCall = suite.used()
	}).Return(suite.reply(contracts.Usage{TokensIn: 900, TokensOut: 40}), nil).Once()

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, req)

	suite.Require().NoError(err)
	suite.Equal(estimate+1024, heldDuringCall, "the hold is the input estimate plus GATEWAY_MODEL_RESERVE_TOKENS")
	suite.Equal(1024, sent.MaxTokens, "the router gets the output allowance, not the whole hold")
	suite.Equal(940, suite.used(), "settle charges the real usage")
	suite.router.AssertExpectations(suite.T())
}

func (suite *ModelBudgetTestSuite) TestInputEstimateOverWhatRemainsIsDeniedBudgetExhaustedBeforeTheRouter() {
	suite.spend(coordinatorBudget - 1000)
	req := suite.request(8000)
	suite.Require().Greater(suite.estimate(req), 1000)

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, req)

	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "an input estimate over the remaining budget must be a decided deny, got %v", err)
	suite.Equal(contracts.ReasonBudgetExhausted, denial.Reason)
	suite.True(errors.Is(err, errs.ErrBudgetExhausted))
	suite.router.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
	lines := suite.modelLines()
	suite.Require().Len(lines, 1)
	suite.Equal(contracts.DecisionDeny, lines[0].Decision)
	suite.Equal(contracts.ReasonBudgetExhausted, lines[0].Reason)
	suite.Equal(denial.AuditID, lines[0].AuditID)
	suite.Equal(coordinatorBudget-1000, suite.used(), "a denied call holds nothing")
}

func (suite *ModelBudgetTestSuite) TestInputEstimateEqualToWhatRemainsIsDeniedBecauseNoOutputFits() {
	req := suite.request(400)
	estimate := suite.estimate(req)
	suite.spend(coordinatorBudget - estimate)

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, req)

	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "got %v", err)
	suite.Equal(contracts.ReasonBudgetExhausted, denial.Reason)
	suite.router.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
}

func (suite *ModelBudgetTestSuite) TestClippedHoldSendsWhatIsLeftAfterTheEstimateAsMaxTokens() {
	req := suite.request(400)
	estimate := suite.estimate(req)
	suite.spend(coordinatorBudget - estimate - 300)
	var sent contracts.ModelRequest
	suite.router.On("Complete", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		sent = args.Get(1).(contracts.ModelRequest)
	}).Return(suite.reply(contracts.Usage{TokensIn: 10, TokensOut: 5}), nil).Once()

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, req)

	suite.Require().NoError(err)
	suite.Equal(300, sent.MaxTokens)
}

func (suite *ModelBudgetTestSuite) TestReplyWithoutUsageIsChargedTheFullHold() {
	req := suite.request(400)
	estimate := suite.estimate(req)
	suite.router.On("Complete", mock.Anything, mock.Anything).Return(suite.reply(contracts.Usage{}), nil).Once()

	resp, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, req)

	suite.Require().NoError(err)
	suite.Equal(estimate+1024, suite.used(), "a provider that reports no usage is charged what the call held")
	suite.Equal(contracts.Usage{}, resp.Usage, "the agent and the audit line see the usage the provider reported")
	lines := suite.modelLines()
	suite.Require().Len(lines, 1)
	suite.Equal(0, lines[0].TokensIn+lines[0].TokensOut)
}

func (suite *ModelBudgetTestSuite) TestFailedRouterCallReleasesTheHold() {
	suite.router.On("Complete", mock.Anything, mock.Anything).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: down", errs.ErrAllProvidersFailed)).Once()

	_, err := suite.service.CompleteModel(suite.ctx, suite.coordinator, suite.request(400))

	suite.Require().Error(err)
	suite.Equal(0, suite.used())
}

func TestModelBudgetTestSuite(t *testing.T) {
	suite.Run(t, new(ModelBudgetTestSuite))
}
