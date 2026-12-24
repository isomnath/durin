package gateway

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

const (
	rerunWorkflow    = "refund-user-a-order-2"
	rerunCoordinator = "refund-user-a-order-2-coordinator"
	rerunResolution  = "refund-user-a-order-2-resolution-1"
)

// RerunTestSuite pins what a rerun of a workflow ID does to the gateway's memory: a new Temporal RunID
// starts the workflow's agents from clean state, the same RunID (a retried AdmitRoot activity) keeps
// everything, and agents that are not the workflow's own (seeded agents) are left alone.
type RerunTestSuite struct {
	suite.Suite
	ctx context.Context
	f   *serviceFixture
}

func (suite *RerunTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
}

func (suite *RerunTestSuite) admit(runID string) contracts.AgentIdentity {
	grant, err := suite.f.service.AdmitRoot(contracts.WithRunID(suite.ctx, runID), rerunWorkflow, "user-a")
	suite.Require().NoError(err)
	return identityOf(grant)
}

// dirty spends tokens, counts a tool call, records a step and spawns the one resolution agent.
func (suite *RerunTestSuite) dirty(coordinator contracts.AgentIdentity) {
	_, err := suite.f.service.CompleteModel(suite.ctx, coordinator, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}},
	})
	suite.Require().NoError(err)
	_, err = suite.f.service.CallTool(suite.ctx, coordinator, ToolPython, contracts.ToolCallRequest{Args: map[string]interface{}{}})
	var denial *Denial
	suite.Require().True(errors.As(err, &denial))
	suite.Require().NoError(suite.f.service.RecordStep(suite.ctx, coordinator, contracts.RecordStepRequest{
		Step: 1, Result: map[string]interface{}{contracts.StepKeyMessages: []interface{}{}},
	}))
	resp, err := suite.f.service.Spawn(suite.ctx, coordinator, contracts.SpawnRequest{Role: contracts.RoleResolution})
	suite.Require().NoError(err)
	suite.Require().Equal(rerunResolution, resp.AgentID)
}

func (suite *RerunTestSuite) used(agentID string) int {
	used, _, err := suite.f.budgets.Remaining(suite.ctx, agentID)
	suite.Require().NoError(err)
	return used
}

func (suite *RerunTestSuite) poolUsed() int {
	used, _, err := suite.f.budgets.PoolRemaining(suite.ctx, rerunWorkflow)
	suite.Require().NoError(err)
	return used
}

func (suite *RerunTestSuite) lookup(agentID string) error {
	_, err := suite.f.registry.Lookup(suite.ctx, ServiceAccountUsername("durin-agents", contracts.AgentServiceAccount(agentID)))
	return err
}

func (suite *RerunTestSuite) TestANewRunIDStartsTheWorkflowFromCleanState() {
	coordinator := suite.admit("run-1")
	suite.dirty(coordinator)
	suite.Require().Positive(suite.used(rerunCoordinator))

	rerun := suite.admit("run-2")

	suite.Equal(coordinator, rerun)
	suite.Equal(0, suite.used(rerunCoordinator), "the rerun coordinator gets a fresh budget")
	suite.Equal(0, suite.poolUsed(), "the rerun workflow gets a fresh pool")
	suite.Equal(0, suite.f.service.calls.Count(rerunCoordinator), "the rerun coordinator gets a fresh tool-call cap")
	state, err := suite.f.service.SelfState(suite.ctx, rerun)
	suite.Require().NoError(err)
	suite.Equal(0, state.LastCompletedStep, "the rerun coordinator does not resume the old run's steps")
	suite.Error(suite.lookup(rerunResolution), "the old run's child is no longer registered")
	_, err = suite.f.policies.Grant(suite.ctx, rerunResolution)
	suite.Error(err, "the old run's child grant is gone")

	_, err = suite.f.service.CompleteModel(suite.ctx, rerun, contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}},
	})
	suite.Require().NoError(err)
	resp, err := suite.f.service.Spawn(suite.ctx, rerun, contracts.SpawnRequest{Role: contracts.RoleResolution})
	suite.Require().NoError(err, "max_spawns counts per run, so the rerun may spawn its resolution agent")
	suite.Equal(rerunResolution, resp.AgentID)
	_, err = suite.f.policies.Grant(suite.ctx, rerunResolution)
	suite.NoError(err, "the rerun's spawn key of step 1 is new, so it makes a new child grant")
}

func (suite *RerunTestSuite) TestTheSameRunIDKeepsEverything() {
	coordinator := suite.admit("run-1")
	suite.dirty(coordinator)
	used := suite.used(rerunCoordinator)

	suite.admit("run-1")

	suite.Equal(used, suite.used(rerunCoordinator), "a retried AdmitRoot activity keeps the spent budget")
	suite.Equal(1, suite.f.service.calls.Count(rerunCoordinator))
	suite.NoError(suite.lookup(rerunResolution))
	_, err := suite.f.service.Spawn(suite.ctx, coordinator, contracts.SpawnRequest{Role: contracts.RoleResolution})
	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "the same run keeps its spawn count, got %v", err)
	suite.Equal(contracts.ReasonSpawnLimit, denial.Reason)
}

func (suite *RerunTestSuite) TestNoRunIDNeverResets() {
	coordinator := suite.admit("run-1")
	suite.dirty(coordinator)
	used := suite.used(rerunCoordinator)

	_, err := suite.f.service.AdmitRoot(suite.ctx, rerunWorkflow, "user-a")

	suite.Require().NoError(err)
	suite.Equal(used, suite.used(rerunCoordinator))
}

func (suite *RerunTestSuite) TestSeededAgentsOfTheWorkflowSurviveARerun() {
	suite.Require().NoError(suite.f.service.ApplySeed(suite.ctx, Seed{Agents: []SeedAgent{{
		ServiceAccount: "agent-gateway-fixture-coordinator", AgentID: "gateway-fixture-coordinator", Role: contracts.RoleCoordinator,
		UserID: "user-a", Tenant: "acme", WorkflowID: rerunWorkflow,
	}}}))
	coordinator := suite.admit("run-1")
	suite.dirty(coordinator)

	suite.admit("run-2")

	_, err := suite.f.policies.Grant(suite.ctx, "gateway-fixture-coordinator")
	suite.NoError(err, "a seeded agent is not one of the workflow's own agents")
	_, err = suite.f.registry.Lookup(suite.ctx, ServiceAccountUsername("durin-agents", "agent-gateway-fixture-coordinator"))
	suite.NoError(err)
}

func (suite *RerunTestSuite) TestARerunReleasesThePreviousRunsAgentsBeforeForgettingThem() {
	releaser := &MockAgentReleaser{}
	suite.f.service.releaser = releaser
	suite.Require().NoError(suite.f.service.ApplySeed(suite.ctx, Seed{Agents: []SeedAgent{{
		ServiceAccount: "agent-gateway-fixture-coordinator", AgentID: "gateway-fixture-coordinator", Role: contracts.RoleCoordinator,
		UserID: "user-a", Tenant: "acme", WorkflowID: rerunWorkflow,
	}}}))
	coordinator := suite.admit("run-1")
	suite.dirty(coordinator)
	used := suite.used(rerunCoordinator)
	releaser.On("Release", mock.Anything, rerunCoordinator).Return(nil).Once()
	releaser.On("Release", mock.Anything, rerunResolution).Return(errors.New("k8s: API server answered 500")).Once()

	_, err := suite.f.service.AdmitRoot(contracts.WithRunID(suite.ctx, "run-2"), rerunWorkflow, "user-a")

	suite.Require().Error(err, "a failed release fails the AdmitRoot activity, which Temporal retries")
	suite.Equal(used, suite.used(rerunCoordinator), "nothing is forgotten before every release worked")

	releaser.On("Release", mock.Anything, mock.Anything).Return(nil).Twice()
	suite.admit("run-2")

	suite.Equal(0, suite.used(rerunCoordinator))
	releaser.AssertNumberOfCalls(suite.T(), "Release", 4)
	for _, call := range releaser.Calls {
		suite.NotEqual("gateway-fixture-coordinator", call.Arguments.String(1), "a seeded agent is never released")
	}
}

func TestRerunTestSuite(t *testing.T) {
	suite.Run(t, new(RerunTestSuite))
}
