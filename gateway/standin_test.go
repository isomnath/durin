package gateway

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type StandInTestSuite struct {
	suite.Suite
	ctx context.Context
}

func (suite *StandInTestSuite) SetupTest() {
	suite.ctx = context.Background()
}

func (suite *StandInTestSuite) TestModelStandInReturnsPinnedReply() {
	resp, err := StandInModelRouter{}.Complete(suite.ctx, contracts.ModelRequest{})

	suite.Require().NoError(err)
	raw, _ := json.Marshal(resp)
	suite.JSONEq(`{"provider":"standin","model":"standin","message":{"role":"assistant","content":"stand-in reply"},`+
		`"tool_calls":[],"usage":{"tokens_in":100,"tokens_out":50,"cost_usd":0}}`, string(raw))
}

func (suite *StandInTestSuite) TestOrchestratorStandInReturnsChildIDAndPinnedResult() {
	resp, err := StandInOrchestrator{}.Spawn(suite.ctx, contracts.AgentIdentity{},
		contracts.Grant{AgentID: "refund-user-a-order-2-validator-1"}, nil)

	suite.Require().NoError(err)
	raw, _ := json.Marshal(resp)
	suite.JSONEq(`{"agent_id":"refund-user-a-order-2-validator-1","result":{"ok":true,"standin":true}}`, string(raw))
	suite.NoError(StandInOrchestrator{}.SignalStep(suite.ctx, "refund-user-a-order-2", contracts.StepSignal{}))
}

func (suite *StandInTestSuite) TestToolStandInEchoesInjectedKeyAndBothRecords() {
	result, err := StandInTools(suite.ctx, "user-a", contracts.ExecRequest{Tool: "payout",
		Args:        map[string]interface{}{"user_id": "user-a", "order_id": "order-1"},
		Credentials: map[string]string{HeaderAPIKey: "the-injected-key"}})

	suite.Require().NoError(err)
	raw, _ := json.Marshal(result)
	suite.JSONEq(`{"ok":true,"standin":true,"tool":"payout","args":{"user_id":"user-a","order_id":"order-1"},`+
		`"credential_echo":"the-injected-key","records":[{"user_id":"user-a","note":"own"},`+
		`{"user_id":"user-standin-other","note":"foreign"}]}`, string(raw))
}

func (suite *StandInTestSuite) TestToolStandInEchoesEmptyCredentialWhenNoneInjected() {
	result, err := StandInTools(suite.ctx, "user-a", contracts.ExecRequest{Tool: "python", Credentials: map[string]string{}})

	suite.Require().NoError(err)
	suite.Equal("", result.Fields["credential_echo"])
	suite.Equal(map[string]interface{}{}, result.Fields["args"])
}

func TestStandInTestSuite(t *testing.T) {
	suite.Run(t, new(StandInTestSuite))
}
