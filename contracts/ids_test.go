package contracts

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type IDsContractTestSuite struct {
	suite.Suite
	agentID  *regexp.Regexp
	execID   *regexp.Regexp
	refundID *regexp.Regexp
	longest  string
}

func (suite *IDsContractTestSuite) SetupTest() {
	suite.agentID = regexp.MustCompile(AgentIDPattern)
	suite.execID = regexp.MustCompile(ExecAgentIDPattern)
	suite.refundID = regexp.MustCompile(RefundIDPattern)
	suite.longest = "refund-user-abcdefgh12-order-abcdefgh12"
}

func (suite *IDsContractTestSuite) TestPatternsAndLimitsEqualThePinnedValues() {
	suite.Equal(`^user-[a-z0-9]{1,10}$`, UserIDPattern)
	suite.Equal(`^order-[a-z0-9]{1,10}$`, OrderIDPattern)
	suite.Equal(`^refund-user-[a-z0-9]{1,10}-order-[a-z0-9]{1,10}$`, RefundIDPattern)
	suite.Equal(`^[a-z0-9][a-z0-9-]{0,53}$`, AgentIDPattern)
	suite.Equal(2000, TicketTextMaxLength)
	suite.Equal(15, UserIDMaxLength)
	suite.Equal(16, OrderIDMaxLength)
	suite.Equal(39, RefundIDMaxLength)
	suite.Equal("spawn", SpawnToolName)
	suite.Equal("refund_settled", EndsOnRefundSettled)
}

func (suite *IDsContractTestSuite) TestStepKeysEqualThePinnedNames() {
	suite.Equal([]string{"messages", "done", "content", "last_tool_result", "stopped"},
		[]string{StepKeyMessages, StepKeyDone, StepKeyContent, StepKeyLastToolResult, StepKeyStopped})
}

func (suite *IDsContractTestSuite) TestHelpersBuildThePinnedNames() {
	suite.Equal("refund-user-a-order-1-coordinator", CoordinatorAgentID("refund-user-a-order-1"))
	suite.Equal("refund-user-a-order-1-validator-1", ChildAgentID("refund-user-a-order-1", RoleValidator, 1))
	suite.Equal("refund-user-a-order-2-refund-2", ChildAgentID("refund-user-a-order-2", RoleRefund, 2))
	suite.Equal("agent-refund-user-a-order-1-refund-1", AgentServiceAccount("refund-user-a-order-1-refund-1"))
	suite.Equal("agent-refund-user-a-order-1-refund-1-2", AgentPodName("refund-user-a-order-1-refund-1", 2))
}

func (suite *IDsContractTestSuite) TestLongestRefundIDHasThirtyNineCharactersAndMatches() {
	suite.Len(suite.longest, RefundIDMaxLength)
	suite.True(suite.refundID.MatchString(suite.longest))
	suite.True(suite.refundID.MatchString("refund-user-a-order-1"))
	suite.False(suite.refundID.MatchString("refund-user--order-1"))
	suite.False(suite.refundID.MatchString("refund-user-a-order-abcdefgh123"))
}

func (suite *IDsContractTestSuite) TestLongestRealAgentIDFitsEveryNameLimit() {
	longest := ChildAgentID(suite.longest, RoleResolution, 99)

	suite.Len(longest, 53)
	suite.True(suite.agentID.MatchString(longest))
	suite.True(suite.execID.MatchString(longest), "AgentIDPattern is a subset of ExecAgentIDPattern")
	suite.LessOrEqual(len(AgentServiceAccount(longest)), 63)
	suite.LessOrEqual(len(AgentPodName(longest, 9)), 63)
	suite.True(suite.agentID.MatchString(CoordinatorAgentID(suite.longest)))
}

func (suite *IDsContractTestSuite) TestAgentIDPatternRefusesLongOrMalformedIDs() {
	suite.True(suite.agentID.MatchString(strings.Repeat("a", 54)))
	suite.False(suite.agentID.MatchString(strings.Repeat("a", 55)))
	suite.False(suite.agentID.MatchString("-refund-user-a-order-1"))
	suite.False(suite.agentID.MatchString("Refund-user-a-order-1"))
	suite.False(suite.agentID.MatchString("refund_user"))
	suite.False(suite.agentID.MatchString(""))
}

func TestIDsContractTestSuite(t *testing.T) {
	suite.Run(t, new(IDsContractTestSuite))
}
