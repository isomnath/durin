package contracts

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/suite"
)

type DenyContractTestSuite struct {
	suite.Suite
	rw *httptest.ResponseRecorder
}

func (suite *DenyContractTestSuite) SetupTest() {
	suite.rw = httptest.NewRecorder()
}

func (suite *DenyContractTestSuite) TestDenyErrorResponseWritesExactForbiddenEnvelope() {
	DenyErrorResponse(suite.rw, errors.New("tool not granted"),
		ErrorGrantDenied, ReasonNotGranted, "aud-123")

	suite.Equal(http.StatusForbidden, suite.rw.Code)
	suite.Equal("application/json", suite.rw.Header().Get("Content-Type"))
	suite.Equal(`{"success":false,"error":{"message":"tool not granted"},"reason":"not_granted","audit_id":"aud-123"}`,
		suite.rw.Body.String())
}

func (suite *DenyContractTestSuite) TestDenyErrorResponseWritesExactBudgetExhaustedEnvelope() {
	DenyErrorResponse(suite.rw, errors.New("token budget exhausted"),
		ErrorBudgetExhausted, ReasonBudgetExhausted, "aud-456")

	suite.Equal(http.StatusTooManyRequests, suite.rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"token budget exhausted"},"reason":"budget_exhausted","audit_id":"aud-456"}`,
		suite.rw.Body.String())
}

func (suite *DenyContractTestSuite) TestDenyErrorResponseWritesExactToolCallLimitEnvelope() {
	DenyErrorResponse(suite.rw, errors.New("tool call limit reached"),
		ErrorToolCallLimit, ReasonToolCallLimit, "aud-789")

	suite.Equal(http.StatusTooManyRequests, suite.rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"tool call limit reached"},"reason":"tool_call_limit","audit_id":"aud-789"}`,
		suite.rw.Body.String())
}

func (suite *DenyContractTestSuite) TestDenyErrorResponseWritesExactUnauthenticatedEnvelope() {
	DenyErrorResponse(suite.rw, errors.New("agent not authenticated"),
		ErrorUnauthorized, ReasonUnauthenticated, "aud-000")

	suite.Equal(http.StatusUnauthorized, suite.rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"agent not authenticated"},"reason":"unauthenticated","audit_id":"aud-000"}`,
		suite.rw.Body.String())
}

func (suite *DenyContractTestSuite) TestDenyErrorResponseFallsBackToInternalServerOnUnknownConstant() {
	DenyErrorResponse(suite.rw, errors.New("failure"), "ERROR_TYPO", ReasonNotGranted, "aud-1")

	suite.Equal(http.StatusInternalServerError, suite.rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"failure"},"reason":"not_granted","audit_id":"aud-1"}`,
		suite.rw.Body.String())
}

func TestDenyContractTestSuite(t *testing.T) {
	suite.Run(t, new(DenyContractTestSuite))
}
