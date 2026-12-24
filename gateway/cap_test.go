package gateway

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/obs"
)

const capSeed = `agents:
  - {service_account: agent-cap3, agent_id: cap3, role: validator, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-1, max_tool_calls: 3}
  - {service_account: agent-gateway-fixture-cap, agent_id: gateway-fixture-cap, role: comms, user_id: user-b, tenant: globex, workflow_id: refund-user-b-order-3, max_tool_calls: 3}
  - {service_account: agent-capdefault, agent_id: capdefault, role: validator, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-1}
  - {service_account: agent-resolution, agent_id: resolution, role: resolution, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-2}
`

type CapTestSuite struct {
	suite.Suite
	ctx    context.Context
	f      *serviceFixture
	agents map[string]contracts.AgentIdentity
}

func (suite *CapTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
	suite.seed()
	suite.agents = map[string]contracts.AgentIdentity{}
	for _, sa := range []string{"agent-cap3", "agent-gateway-fixture-cap", "agent-capdefault", "agent-resolution"} {
		id, err := suite.f.registry.Lookup(suite.ctx, ServiceAccountUsername("durin-agents", sa))
		suite.Require().NoError(err)
		suite.agents[id.AgentID] = id
	}
}

func (suite *CapTestSuite) seed() {
	seed, err := ParseSeed([]byte(capSeed))
	suite.Require().NoError(err)
	suite.Require().NoError(suite.f.service.ApplySeed(suite.ctx, seed))
}

func (suite *CapTestSuite) call(agentID, tool string) error {
	_, err := suite.f.service.CallTool(suite.ctx, suite.agents[agentID], tool,
		contracts.ToolCallRequest{Args: map[string]interface{}{}, IdempotencyKey: "k"})
	return err
}

// assertLimit checks that err is the tool_call_limit deny and that the newest audit line records it.
func (suite *CapTestSuite) assertLimit(err error, agentID, tool string) {
	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "want a Denial, got %v", err)
	suite.Equal(contracts.ReasonToolCallLimit, denial.Reason)
	suite.True(errors.Is(err, errs.ErrToolCallLimit))
	status, reason, ok := errs.Classify(err)
	suite.True(ok)
	suite.Equal(contracts.ErrorToolCallLimit, status)
	suite.Equal(contracts.ReasonToolCallLimit, reason)
	suite.Equal(errs.PublicToolCallLimit, errs.Public(err))
	lines := suite.f.audit.Lines(agentID)
	last := lines[len(lines)-1]
	suite.Equal(denial.AuditID, last.AuditID)
	suite.Equal([]string{"tool", tool, "deny", "tool_call_limit"}, []string{last.Kind, last.Target, last.Decision, last.Reason})
}

func (suite *CapTestSuite) TestToolCallsUpToCapAllowedAndNextDenied() {
	for i := 1; i <= 3; i++ {
		suite.Require().NoError(suite.call("cap3", "python"), "call %d", i)
	}

	suite.assertLimit(suite.call("cap3", "python"), "cap3", "python")
	suite.assertLimit(suite.call("cap3", "python"), "cap3", "python")
	suite.Len(suite.f.audit.Lines("cap3"), 5)
}

func (suite *CapTestSuite) TestRoleOverrideCapApplies() {
	for i := 1; i <= 10; i++ {
		suite.Require().NoError(suite.call("resolution", "jq"), "call %d", i)
	}

	suite.assertLimit(suite.call("resolution", "jq"), "resolution", "jq")
}

func (suite *CapTestSuite) TestDefaultCapAppliesWhenRoleSetsNone() {
	for i := 1; i <= 25; i++ {
		suite.Require().NoError(suite.call("capdefault", "python"), "call %d", i)
	}

	suite.assertLimit(suite.call("capdefault", "python"), "capdefault", "python")
}

func (suite *CapTestSuite) TestDeniedAttemptsCountTowardCap() {
	for i := 1; i <= 3; i++ {
		var denial *Denial
		suite.Require().True(errors.As(suite.call("gateway-fixture-cap", "bash"), &denial), "call %d", i)
		suite.Equal(contracts.ReasonNotGranted, denial.Reason)
	}

	suite.assertLimit(suite.call("gateway-fixture-cap", "pandoc"), "gateway-fixture-cap", "pandoc")
}

func (suite *CapTestSuite) TestRespawnKeepsCount() {
	suite.Require().NoError(suite.call("cap3", "python"))
	suite.Require().NoError(suite.call("cap3", "python"))

	suite.seed()

	suite.Require().NoError(suite.call("cap3", "python"))
	suite.assertLimit(suite.call("cap3", "python"), "cap3", "python")
}

func (suite *CapTestSuite) TestToolCallCounterMetricMatchesAttempts() {
	for i := 0; i < 6; i++ {
		_ = suite.call("gateway-fixture-cap", "bash")
	}
	_, err := suite.f.service.CallTool(suite.ctx, suite.agents["gateway-fixture-cap"], "payout",
		contracts.ToolCallRequest{Args: map[string]interface{}{}})
	suite.assertLimit(err, "gateway-fixture-cap", "payout")

	suite.Equal(7.0, suite.toolCalls("gateway-fixture-cap"))
	suite.Equal(7, suite.f.service.calls.Count("gateway-fixture-cap"))
	suite.Len(suite.f.audit.Lines("gateway-fixture-cap"), 7)
}

func (suite *CapTestSuite) TestConcurrentCallsNeverPassCap() {
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if suite.call("capdefault", "python") == nil {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	suite.Equal(25, allowed)
	suite.Equal(40, suite.f.service.calls.Count("capdefault"))
}

// toolCalls returns durin_tool_calls_total{agent} from the fixture's registry, 0 when absent.
func (suite *CapTestSuite) toolCalls(agentID string) float64 {
	families, err := suite.f.metrics.Registry().Gather()
	suite.Require().NoError(err)
	for _, family := range families {
		if family.GetName() != obs.ToolCallsTotal {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == obs.LabelAgent && label.GetValue() == agentID {
					return metric.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

func TestCapTestSuite(t *testing.T) {
	suite.Run(t, new(CapTestSuite))
}
