package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const (
	agwWorkflow    = "refund-user-a-order-9"
	agwCoordinator = "refund-user-a-order-9-coordinator"
	agwServiceAcct = "system:serviceaccount:durin-agents:agent-refund-user-a-order-9-coordinator"
)

// AgentGatewayTestSuite drives the workflow's seam to the gateway (TenantOf, AdmitRoot, FinalResult,
// EndGrant) over the real policy, registry, budgets and step store.
type AgentGatewayTestSuite struct {
	suite.Suite
	ctx context.Context
	f   *serviceFixture
}

func (suite *AgentGatewayTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
}

func (suite *AgentGatewayTestSuite) coordinator() contracts.AgentIdentity {
	return contracts.AgentIdentity{AgentID: agwCoordinator, Role: contracts.RoleCoordinator, UserID: "user-a",
		Tenant: "acme", WorkflowID: agwWorkflow}
}

func (suite *AgentGatewayTestSuite) record(step int, result map[string]interface{}) {
	suite.Require().NoError(suite.f.service.RecordStep(suite.ctx, suite.coordinator(),
		contracts.RecordStepRequest{Step: step, Result: result}))
}

func (suite *AgentGatewayTestSuite) TestTenantOfReturnsThePolicyTenant() {
	for user, want := range map[string]string{"user-a": "acme", "user-b": "globex"} {
		tenant, err := suite.f.service.TenantOf(user)
		suite.Require().NoError(err, user)
		suite.Equal(want, tenant, user)
	}
}

func (suite *AgentGatewayTestSuite) TestTenantOfRefusesAUserInNoTenant() {
	for _, user := range []string{"user-z", "", "USER-A"} {
		tenant, err := suite.f.service.TenantOf(user)
		suite.True(errors.Is(err, errs.ErrUserNotInTenant), "user %q: %v", user, err)
		suite.Empty(tenant)
	}
	_, err := suite.f.service.AdmitRoot(suite.ctx, "refund-user-z-order-1", "user-z")
	suite.True(errors.Is(err, errs.ErrUserNotInTenant), "AdmitRoot passes the sentinel on: %v", err)
}

func (suite *AgentGatewayTestSuite) TestAdmitRootRegistersTheCoordinatorServiceAccount() {
	grant, err := suite.f.service.AdmitRoot(suite.ctx, agwWorkflow, "user-a")

	suite.Require().NoError(err)
	suite.Equal(suite.coordinator(), identityOf(grant))
	suite.Equal(contracts.TierLarge, grant.Tier)
	suite.Empty(grant.Tools, "the coordinator holds no tool grant")
	suite.Equal([]string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms, contracts.RoleResolution},
		grant.MaySpawn)
	registered, err := suite.f.registry.Lookup(suite.ctx, agwServiceAcct)
	suite.Require().NoError(err)
	suite.Equal(suite.coordinator(), registered)
	used, budget, err := suite.f.budgets.Remaining(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.Equal(0, used)
	suite.Equal(grant.TokenBudget, budget)

	suite.f.reviewer.On("Review", suite.ctx, "coordinator-token").Return(agwServiceAcct, nil).Once()
	id, err := suite.f.service.Identify(suite.ctx, "Bearer coordinator-token", nil)
	suite.Require().NoError(err)
	suite.Equal(suite.coordinator(), id)
}

func (suite *AgentGatewayTestSuite) TestAdmitRootIsIdempotent() {
	first, err := suite.f.service.AdmitRoot(suite.ctx, agwWorkflow, "user-a")
	suite.Require().NoError(err)
	_, err = suite.f.service.CompleteModel(suite.ctx, suite.coordinator(), contracts.ModelCompleteRequest{
		Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}},
	})
	suite.Require().NoError(err)
	usedBefore, _, err := suite.f.budgets.Remaining(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.Positive(usedBefore)

	second, err := suite.f.service.AdmitRoot(suite.ctx, agwWorkflow, "user-a")

	suite.Require().NoError(err)
	suite.Equal(first, second)
	usedAfter, _, err := suite.f.budgets.Remaining(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.Equal(usedBefore, usedAfter, "a second AdmitRoot keeps the spent budget")
}

func (suite *AgentGatewayTestSuite) TestAdmitRootRefusesAWorkflowOfAnotherUser() {
	for name, workflowID := range map[string]string{
		"another user":      "refund-user-b-order-3",
		"prefix only":       "refund-user-a-",
		"outside pattern":   "refund-user-a-order-1-x",
		"uppercase":         "refund-user-a-ORDER-1",
		"not a refund":      "user-a-order-1",
		"user is substring": "refund-user-ab-order-1",
	} {
		_, err := suite.f.service.AdmitRoot(suite.ctx, workflowID, "user-a")
		suite.Error(err, name)
		suite.False(errors.Is(err, errs.ErrUserNotInTenant), name)
		_, err = suite.f.registry.Lookup(suite.ctx,
			ServiceAccountUsername("durin-agents", contracts.AgentServiceAccount(contracts.CoordinatorAgentID(workflowID))))
		suite.Error(err, "%s: nothing is registered", name)
		_, err = suite.f.policies.Grant(suite.ctx, contracts.CoordinatorAgentID(workflowID))
		suite.Error(err, "%s: no grant is stored", name)
	}
}

func (suite *AgentGatewayTestSuite) TestFinalResultReturnsTheDoneStepScrubbed() {
	_, err := suite.f.service.AdmitRoot(suite.ctx, agwWorkflow, "user-a")
	suite.Require().NoError(err)
	suite.record(1, map[string]interface{}{contracts.StepKeyMessages: []interface{}{"turn 1"}})
	suite.record(2, map[string]interface{}{
		contracts.StepKeyDone:    true,
		contracts.StepKeyContent: "refund paid, key " + testCanary,
		contracts.StepKeyLastToolResult: map[string]interface{}{
			"records": []interface{}{
				map[string]interface{}{ArgUserID: "user-a", "note": "own"},
				map[string]interface{}{ArgUserID: "user-b", "note": "foreign"},
			},
		},
	})

	result, done, err := suite.f.service.FinalResult(suite.ctx, agwCoordinator)

	suite.Require().NoError(err)
	suite.True(done)
	raw, err := json.Marshal(result)
	suite.Require().NoError(err)
	suite.JSONEq(`{"done":true,"content":"refund paid, key [REDACTED]",
		"last_tool_result":{"records":[{"user_id":"user-a","note":"own"}]}}`, string(raw))
	suite.NotContains(string(raw), testCanary)
	suite.NotContains(string(raw), "user-b")
}

func (suite *AgentGatewayTestSuite) TestFinalResultIsNotDoneWithoutADoneStep() {
	_, err := suite.f.service.AdmitRoot(suite.ctx, agwWorkflow, "user-a")
	suite.Require().NoError(err)

	result, done, err := suite.f.service.FinalResult(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.False(done, "no steps")
	suite.Nil(result)

	suite.record(1, map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "early"})
	suite.record(2, map[string]interface{}{contracts.StepKeyMessages: []interface{}{"turn 2"}})
	result, done, err = suite.f.service.FinalResult(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.False(done, "only an earlier step is done")
	suite.Nil(result)

	suite.record(3, map[string]interface{}{contracts.StepKeyDone: "true"})
	_, done, err = suite.f.service.FinalResult(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.False(done, "done must be the boolean true")

	suite.record(4, map[string]interface{}{contracts.StepKeyDone: false})
	_, done, err = suite.f.service.FinalResult(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.False(done, "done false")
}

func (suite *AgentGatewayTestSuite) TestEndGrantExpiresTheGrant() {
	_, err := suite.f.service.AdmitRoot(suite.ctx, agwWorkflow, "user-a")
	suite.Require().NoError(err)

	suite.Require().NoError(suite.f.service.EndGrant(suite.ctx, agwCoordinator))

	grant, err := suite.f.policies.Grant(suite.ctx, agwCoordinator)
	suite.Require().NoError(err)
	suite.True(GrantExpired(grant, suite.f.clock))
	_, err = suite.f.service.Spawn(suite.ctx, suite.coordinator(), contracts.SpawnRequest{Role: contracts.RoleValidator})
	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "want a Denial, got %v", err)
	suite.Equal(contracts.ReasonGrantExpired, denial.Reason)
	_, err = suite.f.service.CompleteModel(suite.ctx, suite.coordinator(), contracts.ModelCompleteRequest{})
	suite.Require().True(errors.As(err, &denial), "want a Denial, got %v", err)
	suite.Equal(contracts.ReasonGrantExpired, denial.Reason)
	suite.Error(suite.f.service.EndGrant(suite.ctx, "refund-user-a-order-404-coordinator"), "no grant to end")
}

func TestAgentGatewayTestSuite(t *testing.T) {
	suite.Run(t, new(AgentGatewayTestSuite))
}
