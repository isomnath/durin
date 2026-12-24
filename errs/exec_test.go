package errs

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type ExecErrsTestSuite struct {
	suite.Suite
	codes map[error]string
}

func (suite *ExecErrsTestSuite) SetupTest() {
	suite.codes = map[error]string{
		ErrCommandNotAllowed: "command_not_allowed",
		ErrInvalidArgs:       "invalid_args",
		ErrRunTimeout:        "timeout",
		ErrOutputLimit:       "output_limit",
		ErrExitNonzero:       "exit_nonzero",
		ErrExecFailed:        "exec_failed",
	}
}

func (suite *ExecErrsTestSuite) TestExecCodeReturnsThePinnedCodeThroughAWrap() {
	for sentinel, code := range suite.codes {
		wrapped := fmt.Errorf("run jq for agent tools-fixture-resolution: %w", fmt.Errorf("inner: %w", sentinel))

		got, ok := ExecCode(wrapped)

		suite.True(ok, sentinel.Error())
		suite.Equal(code, got, sentinel.Error())
	}
}

func (suite *ExecErrsTestSuite) TestExecTableIsTheContractsCodesInOrderThenExecFailed() {
	suite.Require().Len(ExecTable, len(contracts.ExecErrorCodes)+1)
	for i, code := range contracts.ExecErrorCodes {
		suite.Equal(code, ExecTable[i].Code)
	}
	last := ExecTable[len(ExecTable)-1]
	suite.Equal(contracts.ExecErrorExecFailed, last.Code)
	suite.True(errors.Is(last.Err, ErrExecFailed))
	suite.Len(suite.codes, len(ExecTable))
	for _, mapping := range ExecTable {
		suite.Equal(suite.codes[mapping.Err], mapping.Code, mapping.Err.Error())
	}
}

func (suite *ExecErrsTestSuite) TestExecCodeReturnsNotOkForUnknownAndNilErrors() {
	for _, err := range []error{nil, errors.New("timeout"), ErrUpstreamUnavailable, ErrInvalidAgentID} {
		code, ok := ExecCode(err)

		suite.False(ok, "%v", err)
		suite.Empty(code, "%v", err)
	}
}

// A refused or failed run is a 200 result, so no run sentinel maps to an HTTP status.
func (suite *ExecErrsTestSuite) TestRunSentinelsAreNotHTTPErrors() {
	for _, mapping := range ExecTable {
		status, reason, ok := Classify(fmt.Errorf("wrapped: %w", mapping.Err))

		suite.False(ok, mapping.Err.Error())
		suite.Empty(status, mapping.Err.Error())
		suite.Empty(reason, mapping.Err.Error())
		for _, row := range Table {
			suite.False(errors.Is(mapping.Err, row.Err), "%v is in Table", mapping.Err)
		}
	}
}

func (suite *ExecErrsTestSuite) TestRunSentinelsAreDistinctFromEveryOtherSentinel() {
	all := make([]error, 0, len(ExecTable)+len(Table))
	for _, mapping := range ExecTable {
		all = append(all, mapping.Err)
	}
	for _, mapping := range Table {
		all = append(all, mapping.Err)
	}
	for i, a := range all {
		for j, b := range all {
			if i != j {
				suite.False(errors.Is(a, b), "%v matched %v", a, b)
				suite.NotEqual(a.Error(), b.Error())
			}
		}
	}
}

func (suite *ExecErrsTestSuite) TestRunSentinelsKeepTheExecutorLayerType() {
	executor := reflect.TypeOf((*ExecutorErrors)(nil)).Elem()
	declared := []interface{}{&ErrCommandNotAllowed, &ErrInvalidArgs, &ErrRunTimeout, &ErrOutputLimit,
		&ErrExitNonzero, &ErrExecFailed, &ErrInvalidAgentID}

	suite.Len(declared, len(ExecTable)+1)
	for _, sentinel := range declared {
		suite.True(executor == reflect.TypeOf(sentinel).Elem(), "%v", reflect.ValueOf(sentinel).Elem().Interface())
	}
}

func (suite *ExecErrsTestSuite) TestInvalidAgentIDIsA400WithThePinnedMessage() {
	wrapped := fmt.Errorf("agent id %q: %w", "../x", ErrInvalidAgentID)

	status, reason, ok := Classify(wrapped)

	suite.True(ok)
	suite.Equal(contracts.ErrorBadRequest, status)
	suite.Empty(reason)
	suite.Equal("invalid agent_id", Public(wrapped))
	suite.NotContains(Public(wrapped), "../x")
}

func TestExecErrsTestSuite(t *testing.T) {
	suite.Run(t, new(ExecErrsTestSuite))
}
