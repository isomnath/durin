package orchestrator

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/temporal/workflows"
)

type OrchestratorTestSuite struct {
	suite.Suite
	ctx          context.Context
	temporal     *MockTemporalClient
	orchestrator *Orchestrator
	parent       contracts.AgentIdentity
	child        contracts.Grant
	spawnContext map[string]interface{}
}

// SetupTest builds the orchestrator over a mock Temporal client with a 900 s spawn timeout, the
// coordinator of refund-user-a-order-1 as parent and its first validator as child.
func (suite *OrchestratorTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.temporal = &MockTemporalClient{}
	suite.orchestrator = NewOrchestrator(suite.temporal, 900*time.Second)
	suite.parent = contracts.AgentIdentity{AgentID: "refund-user-a-order-1-coordinator", Role: contracts.RoleCoordinator,
		UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1"}
	suite.child = contracts.Grant{AgentID: "refund-user-a-order-1-validator-1", Role: contracts.RoleValidator,
		UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1", TokenBudget: 4000}
	suite.spawnContext = map[string]interface{}{"order_id": "order-1"}
}

func (suite *OrchestratorTestSuite) TearDownTest() {
	suite.temporal.AssertExpectations(suite.T())
}

func (suite *OrchestratorTestSuite) TestSpawnSendsAnUpdateWithTheChildAgentIDAsUpdateID() {
	want := client.UpdateWorkflowOptions{
		UpdateID:     "refund-user-a-order-1-validator-1",
		WorkflowID:   "refund-user-a-order-1",
		UpdateName:   "spawn",
		Args:         []interface{}{workflows.SpawnInput{Grant: suite.child, Context: suite.spawnContext}},
		WaitForStage: client.WorkflowUpdateStageCompleted,
	}
	var deadline time.Time
	suite.temporal.On("UpdateWorkflow", mock.Anything, want, mock.Anything).Run(func(args mock.Arguments) {
		deadline, _ = args.Get(0).(context.Context).Deadline()
		*args.Get(2).(*contracts.SpawnResponse) = contracts.SpawnResponse{AgentID: "refund-user-a-order-1-validator-1",
			Result: map[string]interface{}{"done": true}}
	}).Return(nil).Once()

	resp, err := suite.orchestrator.Spawn(suite.ctx, suite.parent, suite.child, suite.spawnContext)

	suite.Require().NoError(err)
	suite.Equal(contracts.SpawnResponse{AgentID: "refund-user-a-order-1-validator-1",
		Result: map[string]interface{}{"done": true}}, resp)
	suite.WithinDuration(time.Now().Add(900*time.Second), deadline, 5*time.Second, "bounded by the spawn timeout")
}

func (suite *OrchestratorTestSuite) TestSpawnMapsEveryTemporalErrorToUpstreamUnavailable() {
	for _, temporalErr := range []error{
		serviceerror.NewNotFound("workflow not found for ID: refund-user-a-order-1"),
		serviceerror.NewUnavailable("connection refused"),
		context.DeadlineExceeded,
		errors.New("update rejected: refund workflow is finishing, no new agent"),
	} {
		suite.temporal.On("UpdateWorkflow", mock.Anything, mock.Anything, mock.Anything).Return(temporalErr).Once()

		resp, err := suite.orchestrator.Spawn(suite.ctx, suite.parent, suite.child, suite.spawnContext)

		suite.ErrorIs(err, errs.ErrUpstreamUnavailable, temporalErr.Error())
		status, _, ok := errs.Classify(err)
		suite.True(ok)
		suite.Equal(contracts.ErrorUpstreamUnavailable, status)
		suite.Equal(contracts.SpawnResponse{}, resp)
	}
}

func (suite *OrchestratorTestSuite) TestSignalStepSignalsTheWorkflow() {
	step := contracts.StepSignal{Line: contracts.AuditLine{AuditID: "a-1", WorkflowID: "refund-user-a-order-1",
		AgentID: "refund-user-a-order-1-validator-1", Kind: contracts.KindTool, Target: "python",
		Decision: contracts.DecisionAllow, Reason: contracts.ReasonGranted}, CostUSD: 0}
	suite.temporal.On("SignalWorkflow", mock.Anything, "refund-user-a-order-1", "agent-step", step).Return(nil).Once()

	suite.NoError(suite.orchestrator.SignalStep(suite.ctx, "refund-user-a-order-1", step))

	// A missing workflow and an unreachable Temporal are fixed texts, with no server text.
	suite.temporal.On("SignalWorkflow", mock.Anything, "refund-user-a-order-9", "agent-step", step).
		Return(serviceerror.NewNotFound("workflow not found for ID: refund-user-a-order-9 secret-ish")).Once()
	err := suite.orchestrator.SignalStep(suite.ctx, "refund-user-a-order-9", step)
	suite.ErrorIs(err, errs.ErrUpstreamUnavailable)
	suite.EqualError(err, "upstream unavailable: signal agent-step to workflow refund-user-a-order-9: workflow not found")

	suite.temporal.On("SignalWorkflow", mock.Anything, "refund-user-a-order-9", "agent-step", step).
		Return(context.DeadlineExceeded).Once()
	err = suite.orchestrator.SignalStep(suite.ctx, "refund-user-a-order-9", step)
	suite.EqualError(err, "upstream unavailable: signal agent-step to workflow refund-user-a-order-9: temporal unavailable")
}

func TestOrchestratorTestSuite(t *testing.T) {
	suite.Run(t, new(OrchestratorTestSuite))
}
