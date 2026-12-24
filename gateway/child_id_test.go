package gateway

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const childWorkflow = "refund-user-a-order-902"

// ChildIDTestSuite pins that a child is keyed by its parent, the parent's step, the spawn's place in
// that step and the role. A respawned coordinator that replays the step it was killed in gets the same
// child back, and only a spawn the parent had not made before is a new child.
type ChildIDTestSuite struct {
	suite.Suite
	ctx         context.Context
	f           *serviceFixture
	coordinator contracts.AgentIdentity
}

func (suite *ChildIDTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
	grant, err := suite.f.service.AdmitRoot(contracts.WithRunID(suite.ctx, "run-1"), childWorkflow, "user-a")
	suite.Require().NoError(err)
	suite.coordinator = identityOf(grant)
}

// turn is the start of one step of the coordinator's loop: one model call.
func (suite *ChildIDTestSuite) turn() {
	_, err := suite.f.service.CompleteModel(suite.ctx, suite.coordinator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "next"}},
	})
	suite.Require().NoError(err)
}

func (suite *ChildIDTestSuite) record(step int) {
	suite.Require().NoError(suite.f.service.RecordStep(suite.ctx, suite.coordinator, contracts.RecordStepRequest{
		Step: step, Result: map[string]interface{}{contracts.StepKeyMessages: []interface{}{}},
	}))
}

func (suite *ChildIDTestSuite) spawn(role string) string {
	resp, err := suite.f.service.Spawn(suite.ctx, suite.coordinator, contracts.SpawnRequest{Role: role})
	suite.Require().NoError(err, "spawn %s", role)
	return resp.AgentID
}

func (suite *ChildIDTestSuite) TestAReplayedStepGetsTheSameChildBack() {
	suite.turn()
	first := suite.spawn(contracts.RoleValidator)
	// The coordinator pod is killed before it records step 1. Its next pod replays step 1.
	suite.turn()

	again := suite.spawn(contracts.RoleValidator)

	suite.Equal("refund-user-a-order-902-validator-1", first)
	suite.Equal(first, again, "the replayed spawn is the same child, not validator-2")
	_, err := suite.f.policies.Grant(suite.ctx, "refund-user-a-order-902-validator-2")
	suite.Error(err, "no second validator grant exists")
}

func (suite *ChildIDTestSuite) TestAReplayedSpawnDoesNotCountAgainstMaxSpawns() {
	suite.turn()
	first := suite.spawn(contracts.RoleResolution)
	suite.turn()

	again := suite.spawn(contracts.RoleResolution)

	suite.Equal(first, again, "max_spawns of resolution is 1 and the replay must still be answered")
}

func (suite *ChildIDTestSuite) TestANewStepOrASecondSpawnInTheStepIsANewChild() {
	suite.turn()
	first := suite.spawn(contracts.RoleRefund)
	second := suite.spawn(contracts.RoleRefund)
	suite.record(1)
	suite.turn()

	third := suite.spawn(contracts.RoleComms)

	suite.Equal("refund-user-a-order-902-refund-1", first)
	suite.Equal("refund-user-a-order-902-refund-2", second, "a second spawn in the same step is a new child")
	suite.Equal("refund-user-a-order-902-comms-1", third)
}

func (suite *ChildIDTestSuite) TestAReplayThatAsksForAnotherRoleGetsANewChild() {
	suite.turn()
	first := suite.spawn(contracts.RoleValidator)
	suite.turn()

	other := suite.spawn(contracts.RoleRefund)

	suite.Equal("refund-user-a-order-902-validator-1", first)
	suite.Equal("refund-user-a-order-902-refund-1", other)
}

// withOrchestrator rebuilds the service over the fixture with a mocked orchestrator.
func (suite *ChildIDTestSuite) withOrchestrator() *MockOrchestrator {
	orchestrator := &MockOrchestrator{}
	orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	suite.f.service.orchestrator = orchestrator
	return orchestrator
}

func (suite *ChildIDTestSuite) TestAReplayAfterAFailedChildGetsANewChild() {
	orchestrator := suite.withOrchestrator()
	orchestrator.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(contracts.SpawnResponse{}, fmt.Errorf("%w: child failed", errs.ErrUpstreamUnavailable)).Once()
	orchestrator.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(contracts.SpawnResponse{AgentID: "x"}, nil).Once()
	suite.turn()
	_, err := suite.f.service.Spawn(suite.ctx, suite.coordinator, contracts.SpawnRequest{Role: contracts.RoleValidator})
	suite.Require().Error(err)
	suite.turn()

	_, err = suite.f.service.Spawn(suite.ctx, suite.coordinator, contracts.SpawnRequest{Role: contracts.RoleValidator})

	suite.Require().NoError(err)
	second := ""
	for _, call := range orchestrator.Calls {
		if call.Method == "Spawn" {
			second = call.Arguments.Get(2).(contracts.Grant).AgentID
		}
	}
	suite.Equal("refund-user-a-order-902-validator-2", second,
		"a child whose run failed is not handed back, so the replay can try a new one")
}

func (suite *ChildIDTestSuite) TestAReplayAfterTheParentWentAwayGetsTheSameChild() {
	orchestrator := suite.withOrchestrator()
	var children []string
	orchestrator.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		children = append(children, args.Get(2).(contracts.Grant).AgentID)
	}).Return(contracts.SpawnResponse{}, context.Canceled).Once()
	orchestrator.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		children = append(children, args.Get(2).(contracts.Grant).AgentID)
	}).Return(contracts.SpawnResponse{AgentID: "x"}, nil).Once()
	suite.turn()
	gone, cancel := context.WithCancel(suite.ctx)
	cancel()
	_, err := suite.f.service.Spawn(gone, suite.coordinator, contracts.SpawnRequest{Role: contracts.RoleValidator})
	suite.Require().Error(err, "the killed coordinator's request ends with its pod")
	suite.turn()

	_, err = suite.f.service.Spawn(suite.ctx, suite.coordinator, contracts.SpawnRequest{Role: contracts.RoleValidator})

	suite.Require().NoError(err)
	suite.Equal([]string{"refund-user-a-order-902-validator-1", "refund-user-a-order-902-validator-1"}, children,
		"the child of a request whose caller went away is still running, so the replay reattaches to it")
}

func TestChildIDTestSuite(t *testing.T) {
	suite.Run(t, new(ChildIDTestSuite))
}
