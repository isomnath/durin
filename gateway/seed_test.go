package gateway

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type SeedTestSuite struct {
	suite.Suite
	ctx context.Context
	f   *serviceFixture
}

func (suite *SeedTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
}

func (suite *SeedTestSuite) parse(doc string) Seed {
	seed, err := ParseSeed([]byte(doc))
	suite.Require().NoError(err)
	return seed
}

func (suite *SeedTestSuite) TestSeedBuildsGrantsFromPolicy() {
	seed := suite.parse(`agents:
  - service_account: agent-gateway-fixture-validator
    agent_id: gateway-fixture-validator
    role: validator
    user_id: user-a
    tenant: acme
    workflow_id: refund-user-a-order-1
  - service_account: agent-gateway-fixture-budget
    agent_id: gateway-fixture-budget
    role: validator
    user_id: user-a
    tenant: acme
    workflow_id: refund-user-a-order-1
    token_budget: 600
  - service_account: agent-gateway-fixture-cap
    agent_id: gateway-fixture-cap
    role: comms
    user_id: user-b
    tenant: globex
    workflow_id: refund-user-b-order-3
    max_tool_calls: 3
  - service_account: agent-gateway-fixture-expired
    agent_id: gateway-fixture-expired
    role: resolution
    user_id: user-a
    tenant: acme
    workflow_id: refund-user-a-order-2
    grant_ttl_seconds: 1
`)

	suite.Require().NoError(suite.f.service.ApplySeed(suite.ctx, seed))

	validator, err := suite.f.policies.Grant(suite.ctx, "gateway-fixture-validator")
	suite.Require().NoError(err)
	suite.Equal(contracts.Grant{AgentID: "gateway-fixture-validator", Role: "validator", UserID: "user-a", Tenant: "acme",
		WorkflowID: "refund-user-a-order-1", Tier: "small", Tools: []string{"python"}, MaySpawn: []string{},
		TokenBudget: 4000, MaxToolCalls: 25}, validator)
	budget, err := suite.f.policies.Grant(suite.ctx, "gateway-fixture-budget")
	suite.Require().NoError(err)
	suite.Equal(600, budget.TokenBudget)
	capped, err := suite.f.policies.Grant(suite.ctx, "gateway-fixture-cap")
	suite.Require().NoError(err)
	suite.Equal(3, capped.MaxToolCalls)
	suite.Equal([]string{"pandoc"}, capped.Tools)
	expired, err := suite.f.policies.Grant(suite.ctx, "gateway-fixture-expired")
	suite.Require().NoError(err)
	suite.Equal(suite.f.clock.Add(time.Second), expired.ExpiresAt)

	id, err := suite.f.registry.Lookup(suite.ctx, "system:serviceaccount:durin-agents:agent-gateway-fixture-budget")
	suite.Require().NoError(err)
	suite.Equal(contracts.AgentIdentity{AgentID: "gateway-fixture-budget", Role: "validator", UserID: "user-a", Tenant: "acme",
		WorkflowID: "refund-user-a-order-1"}, id)
	used, total, err := suite.f.budgets.Remaining(suite.ctx, "gateway-fixture-budget")
	suite.Require().NoError(err)
	suite.Equal([]int{0, 600}, []int{used, total})
}

func (suite *SeedTestSuite) TestSeedRejectsRaisingOverride() {
	for _, override := range []string{"token_budget: 4001", "max_tool_calls: 26", "grant_ttl_seconds: 0"} {
		seed := suite.parse(`agents:
  - service_account: agent-x
    agent_id: x
    role: validator
    user_id: user-a
    tenant: acme
    workflow_id: refund-user-a-order-1
    ` + override + "\n")

		suite.Error(suite.f.service.ApplySeed(suite.ctx, seed), override)
	}
}

func (suite *SeedTestSuite) TestSeedRejectsTTLLongerThanPolicy() {
	seed := suite.parse(`agents:
  - service_account: agent-x
    agent_id: x
    role: resolution
    user_id: user-a
    tenant: acme
    workflow_id: refund-user-a-order-2
    grant_ttl_seconds: 1801
`)

	suite.Error(suite.f.service.ApplySeed(suite.ctx, seed))
}

func (suite *SeedTestSuite) TestSeedRejectsUserOutsideTenant() {
	seed := suite.parse(`agents:
  - service_account: agent-x
    agent_id: x
    role: refund
    user_id: user-b
    tenant: acme
    workflow_id: refund-user-b-order-3
`)

	suite.Error(suite.f.service.ApplySeed(suite.ctx, seed))
	_, err := suite.f.registry.Lookup(suite.ctx, "system:serviceaccount:durin-agents:agent-x")
	suite.Error(err)
}

func (suite *SeedTestSuite) TestSeedRejectsUnknownRoleAndBadWorkflow() {
	for _, row := range []string{
		"role: admin\n    user_id: user-a\n    tenant: acme\n    workflow_id: refund-user-a-order-1",
		"role: refund\n    user_id: user-a\n    tenant: acme\n    workflow_id: refund-user-b-order-3",
	} {
		seed := suite.parse("agents:\n  - service_account: agent-x\n    agent_id: x\n    " + row + "\n")

		suite.Error(suite.f.service.ApplySeed(suite.ctx, seed), row)
	}
}

func (suite *SeedTestSuite) TestSeedNeverCarriesTools() {
	_, err := ParseSeed([]byte(`agents:
  - service_account: agent-x
    agent_id: x
    role: validator
    user_id: user-a
    tenant: acme
    workflow_id: refund-user-a-order-1
    tools: [bash]
`))

	suite.Error(err)
}

func (suite *SeedTestSuite) TestSeedRejectsDuplicateServiceAccount() {
	row := "  - service_account: agent-x\n    agent_id: x\n    role: validator\n    user_id: user-a\n" +
		"    tenant: acme\n    workflow_id: refund-user-a-order-1\n"
	seed := suite.parse("agents:\n" + row + row)

	suite.Error(suite.f.service.ApplySeed(suite.ctx, seed))
}

func TestSeedTestSuite(t *testing.T) {
	suite.Run(t, new(SeedTestSuite))
}
