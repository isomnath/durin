package contracts

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
)

type StatusContractTestSuite struct {
	suite.Suite
	successTable map[string]int
	errorTable   map[string]int
}

func (suite *StatusContractTestSuite) SetupTest() {
	suite.successTable = map[string]int{
		"SUCCESS_OK":       http.StatusOK,
		"SUCCESS_ACCEPTED": http.StatusAccepted,
	}
	suite.errorTable = map[string]int{
		"ERROR_BAD_REQUEST":          http.StatusBadRequest,
		"ERROR_UNAUTHORIZED":         http.StatusUnauthorized,
		"ERROR_GRANT_DENIED":         http.StatusForbidden,
		"ERROR_CROSS_USER":           http.StatusForbidden,
		"ERROR_GRANT_EXPIRED":        http.StatusForbidden,
		"ERROR_SPAWN_DENIED":         http.StatusForbidden,
		"ERROR_NOT_FOUND":            http.StatusNotFound,
		"ERROR_METHOD_NOT_ALLOWED":   http.StatusMethodNotAllowed,
		"ERROR_CONFLICT":             http.StatusConflict,
		"ERROR_BUDGET_EXHAUSTED":     http.StatusTooManyRequests,
		"ERROR_TOOL_CALL_LIMIT":      http.StatusTooManyRequests,
		"ERROR_SPAWN_LIMIT":          http.StatusTooManyRequests,
		"ERROR_INTERNAL_SERVER":      http.StatusInternalServerError,
		"ERROR_UPSTREAM_UNAVAILABLE": http.StatusServiceUnavailable,
	}
}

func (suite *StatusContractTestSuite) TestConstantValuesEqualThePinnedNames() {
	suite.Equal("SUCCESS_OK", SuccessOK)
	suite.Equal("SUCCESS_ACCEPTED", SuccessAccepted)
	suite.Equal("ERROR_BAD_REQUEST", ErrorBadRequest)
	suite.Equal("ERROR_UNAUTHORIZED", ErrorUnauthorized)
	suite.Equal("ERROR_GRANT_DENIED", ErrorGrantDenied)
	suite.Equal("ERROR_CROSS_USER", ErrorCrossUser)
	suite.Equal("ERROR_GRANT_EXPIRED", ErrorGrantExpired)
	suite.Equal("ERROR_SPAWN_DENIED", ErrorSpawnDenied)
	suite.Equal("ERROR_NOT_FOUND", ErrorNotFound)
	suite.Equal("ERROR_METHOD_NOT_ALLOWED", ErrorMethodNotAllowed)
	suite.Equal("ERROR_CONFLICT", ErrorConflict)
	suite.Equal("ERROR_BUDGET_EXHAUSTED", ErrorBudgetExhausted)
	suite.Equal("ERROR_TOOL_CALL_LIMIT", ErrorToolCallLimit)
	suite.Equal("ERROR_SPAWN_LIMIT", ErrorSpawnLimit)
	suite.Equal("ERROR_INTERNAL_SERVER", ErrorInternalServer)
	suite.Equal("ERROR_UPSTREAM_UNAVAILABLE", ErrorUpstreamUnavailable)
}

func (suite *StatusContractTestSuite) TestLookupTablesHoldExactlyThePinnedStatuses() {
	suite.Equal(suite.successTable, successStatuses)
	suite.Equal(suite.errorTable, errorStatuses)
}

func (suite *StatusContractTestSuite) TestSuccessResponseWritesMappedStatusForEverySuccessConstant() {
	for kind, status := range suite.successTable {
		rw := httptest.NewRecorder()

		SuccessResponse(rw, nil, kind)

		suite.Equal(status, rw.Code, kind)
		suite.Equal(`{"success":true}`, rw.Body.String(), kind)
	}
}

func (suite *StatusContractTestSuite) TestErrorResponseWritesMappedStatusForEveryErrorConstant() {
	for kind, status := range suite.errorTable {
		rw := httptest.NewRecorder()

		ErrorResponse(rw, errors.New("failure"), kind)

		suite.Equal(status, rw.Code, kind)
		suite.Equal(`{"success":false,"error":{"message":"failure"}}`, rw.Body.String(), kind)
	}
}

func (suite *StatusContractTestSuite) TestStatusLookupsReportKnownAndUnknownConstants() {
	for kind, status := range suite.successTable {
		got, ok := SuccessStatus(kind)
		suite.True(ok, kind)
		suite.Equal(status, got, kind)
	}
	for kind, status := range suite.errorTable {
		got, ok := ErrorStatus(kind)
		suite.True(ok, kind)
		suite.Equal(status, got, kind)
	}

	_, ok := SuccessStatus("SUCCESS_TYPO")
	suite.False(ok)
	_, ok = ErrorStatus("ERROR_TYPO")
	suite.False(ok)
	_, ok = ErrorStatus(SuccessOK)
	suite.False(ok)
}

func (suite *StatusContractTestSuite) TestMethodNotAllowedEnvelopeMatchesThePinnedMessage() {
	rw := httptest.NewRecorder()

	ErrorResponse(rw, errors.New("method POST not allowed on /ping"), ErrorMethodNotAllowed)

	suite.Equal(http.StatusMethodNotAllowed, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"method POST not allowed on /ping"}}`, rw.Body.String())
}

func (suite *StatusContractTestSuite) TestAuditEnumsEqualTheSchemaEnums() {
	suite.Equal([]string{"granted", "unauthenticated", "not_granted", "cross_user", "grant_expired",
		"spawn_not_allowed", "budget_exhausted", "tool_call_limit", "spawn_limit"}, AuditReasons)
	suite.Equal([]string{"unauthenticated", "not_granted", "cross_user", "grant_expired",
		"spawn_not_allowed", "budget_exhausted", "tool_call_limit", "spawn_limit"}, DenyReasons)
	suite.Equal([]string{"model", "tool", "spawn"}, []string{KindModel, KindTool, KindSpawn})
	suite.Equal([]string{"allow", "deny"}, []string{DecisionAllow, DecisionDeny})
	suite.Equal([]string{"coordinator", "validator", "refund", "comms", "resolution"},
		[]string{RoleCoordinator, RoleValidator, RoleRefund, RoleComms, RoleResolution})
	suite.Equal("unknown", Unknown)
}

func (suite *StatusContractTestSuite) TestReasonStatusMapsEveryDenyReasonToItsPinnedConstant() {
	pinned := map[string]string{
		"unauthenticated":   "ERROR_UNAUTHORIZED",
		"not_granted":       "ERROR_GRANT_DENIED",
		"cross_user":        "ERROR_CROSS_USER",
		"grant_expired":     "ERROR_GRANT_EXPIRED",
		"spawn_not_allowed": "ERROR_SPAWN_DENIED",
		"budget_exhausted":  "ERROR_BUDGET_EXHAUSTED",
		"tool_call_limit":   "ERROR_TOOL_CALL_LIMIT",
		"spawn_limit":       "ERROR_SPAWN_LIMIT",
	}
	suite.Len(pinned, len(DenyReasons))
	for _, reason := range DenyReasons {
		status, ok := ReasonStatus(reason)

		suite.True(ok, reason)
		suite.Equal(pinned[reason], status, reason)
		_, known := ErrorStatus(status)
		suite.True(known, status)
	}
}

func (suite *StatusContractTestSuite) TestReasonStatusRejectsGrantedAndUnknownReasons() {
	for _, reason := range []string{ReasonGranted, "felt_like_it", ""} {
		status, ok := ReasonStatus(reason)

		suite.False(ok, reason)
		suite.Empty(status, reason)
	}
}

func (suite *StatusContractTestSuite) TestRefundAndAgentStatesEqualThePinnedValues() {
	suite.Equal([]string{"running", "completed", "failed"},
		[]string{RefundStatusRunning, RefundStatusCompleted, RefundStatusFailed})
	suite.Equal([]string{"starting", "running", "completed", "failed", "cut_off"},
		[]string{AgentStateStarting, AgentStateRunning, AgentStateCompleted, AgentStateFailed, AgentStateCutOff})
}

func TestStatusContractTestSuite(t *testing.T) {
	suite.Run(t, new(StatusContractTestSuite))
}
