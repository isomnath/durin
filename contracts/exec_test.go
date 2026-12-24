package contracts

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type ExecContractTestSuite struct {
	suite.Suite
	pinned []string
}

func (suite *ExecContractTestSuite) SetupTest() {
	suite.pinned = []string{"command_not_allowed", "invalid_args", "timeout", "output_limit", "exit_nonzero"}
}

func (suite *ExecContractTestSuite) TestExecErrorCodesHoldThePinnedCodesInOrder() {
	suite.Equal(suite.pinned, ExecErrorCodes)
	suite.Equal("command_not_allowed", ExecErrorCommandNotAllowed)
	suite.Equal("invalid_args", ExecErrorInvalidArgs)
	suite.Equal("timeout", ExecErrorTimeout)
	suite.Equal("output_limit", ExecErrorOutputLimit)
	suite.Equal("exit_nonzero", ExecErrorExitNonzero)
}

// Exec_failed is the gateway's code for anything else, so it must never pass the code filter.
func (suite *ExecContractTestSuite) TestExecFailedIsNotAnExecutorCode() {
	suite.Equal("exec_failed", ExecErrorExecFailed)
	suite.NotContains(ExecErrorCodes, ExecErrorExecFailed)
	suite.False(IsExecErrorCode(ExecErrorExecFailed))
}

func (suite *ExecContractTestSuite) TestIsExecErrorCodeAcceptsOnlyThePinnedCodes() {
	for _, code := range suite.pinned {
		suite.True(IsExecErrorCode(code), code)
	}
	for _, other := range []string{"", "exec_failed", "Timeout", "timeout ", "payment_method_inactive", "killed"} {
		suite.False(IsExecErrorCode(other), other)
	}
}

func (suite *ExecContractTestSuite) TestExecAgentIDPatternEqualsThePinnedValue() {
	suite.Equal(`^[a-z0-9][a-z0-9-]{0,62}$`, ExecAgentIDPattern)
	pattern := regexp.MustCompile(ExecAgentIDPattern)
	longest := strings.Repeat("a", 63)
	for _, good := range []string{"tools-fixture-validator", "a", "refund-user-a-order-1-validator-1", "0abc", longest} {
		suite.True(pattern.MatchString(good), good)
	}
	for _, bad := range []string{"", "-lead", "Upper", "a/b", "../x", "a b", "a_b", longest + "a"} {
		suite.False(pattern.MatchString(bad), bad)
	}
}

func (suite *ExecContractTestSuite) TestExecExitNotRunIsMinusOne() {
	suite.Equal(-1, ExecExitNotRun)
}

// A credential travels as a header only, so the marshalled request never holds it.
func (suite *ExecContractTestSuite) TestExecRequestNeverMarshalsCredentials() {
	req := ExecRequest{AgentID: "tools-fixture-resolution", WorkflowID: "refund-user-a-order-2", Tool: "curl",
		Args: map[string]interface{}{"method": "GET"}, IdempotencyKey: "refund-user-a-order-2",
		Credentials: map[string]string{"X-API-Key": "canary-mockprovider-key-0001"}}

	out, err := json.Marshal(req)

	suite.Require().NoError(err)
	suite.NotContains(string(out), "canary-mockprovider-key-0001")
	suite.NotContains(string(out), "X-API-Key")
	suite.NotContains(string(out), "credentials")
}

func (suite *ExecContractTestSuite) TestOkExecResultOmitsError() {
	out, err := json.Marshal(ExecResult{OK: true, ExitCode: 0, Stdout: "{}\n"})

	suite.Require().NoError(err)
	suite.Equal(`{"ok":true,"exit_code":0,"stdout":"{}\n","stderr":""}`, string(out))
}

func TestExecContractTestSuite(t *testing.T) {
	suite.Run(t, new(ExecContractTestSuite))
}
