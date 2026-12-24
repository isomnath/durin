package errs

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type expectation struct {
	err        error
	status     string
	httpStatus int
	reason     string
}

type ErrsTestSuite struct {
	suite.Suite
	expected []expectation
}

func (suite *ErrsTestSuite) SetupTest() {
	suite.expected = []expectation{
		{ErrInvalidRequest, "ERROR_BAD_REQUEST", http.StatusBadRequest, ""},
		{ErrUnauthenticated, "ERROR_UNAUTHORIZED", http.StatusUnauthorized, "unauthenticated"},
		{ErrGrantDenied, "ERROR_GRANT_DENIED", http.StatusForbidden, "not_granted"},
		{ErrCrossUser, "ERROR_CROSS_USER", http.StatusForbidden, "cross_user"},
		{ErrGrantExpired, "ERROR_GRANT_EXPIRED", http.StatusForbidden, "grant_expired"},
		{ErrSpawnDenied, "ERROR_SPAWN_DENIED", http.StatusForbidden, "spawn_not_allowed"},
		{ErrBudgetExhausted, "ERROR_BUDGET_EXHAUSTED", http.StatusTooManyRequests, "budget_exhausted"},
		{ErrToolCallLimit, "ERROR_TOOL_CALL_LIMIT", http.StatusTooManyRequests, "tool_call_limit"},
		{ErrSpawnLimit, "ERROR_SPAWN_LIMIT", http.StatusTooManyRequests, "spawn_limit"},
		{ErrUpstreamUnavailable, "ERROR_UPSTREAM_UNAVAILABLE", http.StatusServiceUnavailable, ""},
		{ErrRefundNotFound, "ERROR_NOT_FOUND", http.StatusNotFound, ""},
		{ErrRefundCompleted, "ERROR_CONFLICT", http.StatusConflict, ""},
		{ErrUserNotInTenant, "ERROR_BAD_REQUEST", http.StatusBadRequest, ""},
		{ErrWorkflowUnavailable, "ERROR_UPSTREAM_UNAVAILABLE", http.StatusServiceUnavailable, ""},
		{ErrRateLimited, "ERROR_UPSTREAM_UNAVAILABLE", http.StatusServiceUnavailable, ""},
		{ErrProviderUnavailable, "ERROR_UPSTREAM_UNAVAILABLE", http.StatusServiceUnavailable, ""},
		{ErrAllProvidersFailed, "ERROR_UPSTREAM_UNAVAILABLE", http.StatusServiceUnavailable, ""},
		{ErrProviderRejected, "ERROR_BAD_REQUEST", http.StatusBadRequest, ""},
		{ErrPodFailed, "ERROR_INTERNAL_SERVER", http.StatusInternalServerError, ""},
		{ErrPodGone, "ERROR_INTERNAL_SERVER", http.StatusInternalServerError, ""},
		{ErrInvalidPodSpec, "ERROR_INTERNAL_SERVER", http.StatusInternalServerError, ""},
		{ErrInvalidAgentID, "ERROR_BAD_REQUEST", http.StatusBadRequest, ""},
	}
}

func (suite *ErrsTestSuite) TestErrorsIsMatchesEverySentinelThroughAWrap() {
	for _, want := range suite.expected {
		wrapped := fmt.Errorf("gateway call failed: %w", want.err)

		suite.True(errors.Is(wrapped, want.err), want.err.Error())
	}
}

func (suite *ErrsTestSuite) TestClassifyReturnsStatusAndReasonThroughAWrap() {
	for _, want := range suite.expected {
		wrapped := fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", want.err))

		status, reason, ok := Classify(wrapped)

		suite.True(ok, want.err.Error())
		suite.Equal(want.status, status, want.err.Error())
		suite.Equal(want.reason, reason, want.err.Error())
	}
}

func (suite *ErrsTestSuite) TestSentinelsAreDistinct() {
	for i, a := range suite.expected {
		for j, b := range suite.expected {
			if i != j {
				suite.False(errors.Is(a.err, b.err), "%v matched %v", a.err, b.err)
				suite.NotEqual(a.err.Error(), b.err.Error())
			}
		}
	}
}

func (suite *ErrsTestSuite) TestEverySentinelIsInTheTableOnce() {
	suite.Len(Table, len(suite.expected))
	for _, want := range suite.expected {
		count := 0
		for _, mapping := range Table {
			if mapping.Err == want.err {
				count++
			}
		}
		suite.Equal(1, count, want.err.Error())
	}
}

func (suite *ErrsTestSuite) TestEveryTableStatusIsInTheContractsTableWithItsHTTPStatus() {
	for _, want := range suite.expected {
		httpStatus, ok := contracts.ErrorStatus(want.status)

		suite.True(ok, want.status)
		suite.Equal(want.httpStatus, httpStatus, want.status)
	}
	for _, mapping := range Table {
		_, ok := contracts.ErrorStatus(mapping.Status)
		suite.True(ok, mapping.Status)
	}
}

func (suite *ErrsTestSuite) TestGatewayDenyReasonsEqualTheContractsDenyReasons() {
	var reasons []string
	for _, mapping := range Table {
		if mapping.Reason != "" {
			reasons = append(reasons, mapping.Reason)
		}
	}

	suite.ElementsMatch(contracts.DenyReasons, reasons)
	for _, reason := range reasons {
		suite.Contains(contracts.AuditReasons, reason)
		suite.NotEqual(contracts.ReasonGranted, reason)
	}
}

func (suite *ErrsTestSuite) TestEveryTableReasonMapsToTheSameStatusThroughReasonStatus() {
	for _, mapping := range Table {
		if mapping.Reason == "" {
			continue
		}
		status, ok := contracts.ReasonStatus(mapping.Reason)

		suite.True(ok, mapping.Reason)
		suite.Equal(mapping.Status, status, mapping.Reason)
	}
}

func (suite *ErrsTestSuite) TestGrantDeniedCrossUserAndBudgetExhaustedMapDistinctly() {
	grantStatus, grantReason, _ := Classify(ErrGrantDenied)
	crossStatus, crossReason, _ := Classify(ErrCrossUser)
	budgetStatus, budgetReason, _ := Classify(ErrBudgetExhausted)

	suite.NotEqual(grantStatus, crossStatus)
	suite.NotEqual(grantStatus, budgetStatus)
	suite.NotEqual(crossStatus, budgetStatus)
	suite.NotEqual(grantReason, crossReason)
	suite.NotEqual(grantReason, budgetReason)
	suite.NotEqual(crossReason, budgetReason)
}

func (suite *ErrsTestSuite) TestClassifyReturnsNotOkForUnknownAndNilErrors() {
	status, reason, ok := Classify(errors.New("something else"))
	suite.False(ok)
	suite.Empty(status)
	suite.Empty(reason)

	status, reason, ok = Classify(nil)
	suite.False(ok)
	suite.Empty(status)
	suite.Empty(reason)
}

// The layer types are all interfaces with the error method set, so a plain assignment compiles for any of
// them. Reflection on a pointer to each var reads its declared type, which is what this test pins.
func (suite *ErrsTestSuite) TestSentinelsKeepTheirLayerTypes() {
	gateway := reflect.TypeOf((*GatewayErrors)(nil)).Elem()
	workflow := reflect.TypeOf((*WorkflowErrors)(nil)).Elem()
	router := reflect.TypeOf((*RouterErrors)(nil)).Elem()
	k8s := reflect.TypeOf((*K8sErrors)(nil)).Elem()
	executor := reflect.TypeOf((*ExecutorErrors)(nil)).Elem()
	declared := []struct {
		sentinel interface{}
		layer    reflect.Type
	}{
		{&ErrInvalidRequest, gateway}, {&ErrUnauthenticated, gateway}, {&ErrGrantDenied, gateway},
		{&ErrCrossUser, gateway}, {&ErrGrantExpired, gateway}, {&ErrSpawnDenied, gateway},
		{&ErrBudgetExhausted, gateway}, {&ErrToolCallLimit, gateway}, {&ErrSpawnLimit, gateway}, {&ErrUpstreamUnavailable, gateway},
		{&ErrRefundNotFound, workflow}, {&ErrRefundCompleted, workflow},
		{&ErrUserNotInTenant, workflow}, {&ErrWorkflowUnavailable, workflow},
		{&ErrRateLimited, router}, {&ErrProviderUnavailable, router}, {&ErrAllProvidersFailed, router},
		{&ErrProviderRejected, router},
		{&ErrPodFailed, k8s}, {&ErrPodGone, k8s}, {&ErrInvalidPodSpec, k8s},
		{&ErrInvalidAgentID, executor},
	}

	suite.Len(declared, len(Table))
	for _, d := range declared {
		got := reflect.TypeOf(d.sentinel).Elem()
		suite.True(d.layer == got, "%v is declared as %v, want %v", reflect.ValueOf(d.sentinel).Elem().Interface(), got, d.layer)
	}
	suite.True(gateway != router && workflow != k8s && executor != gateway, "the layer types are distinct named types")
}

func (suite *ErrsTestSuite) TestPublicReturnsThePinnedMessageThroughAWrap() {
	pinned := map[error]string{
		ErrUnauthenticated:     "agent not authenticated",
		ErrGrantDenied:         "tool not granted",
		ErrCrossUser:           "request outside the agent user scope",
		ErrGrantExpired:        "grant expired",
		ErrSpawnDenied:         "spawn not allowed",
		ErrBudgetExhausted:     "token budget exhausted",
		ErrToolCallLimit:       "tool call limit reached",
		ErrSpawnLimit:          "spawn limit reached",
		ErrUpstreamUnavailable: "upstream unavailable",
		ErrRateLimited:         "upstream unavailable",
		ErrProviderUnavailable: "upstream unavailable",
		ErrAllProvidersFailed:  "upstream unavailable",
		ErrProviderRejected:    "model request rejected",
		ErrInvalidRequest:      "invalid request body",
		ErrRefundNotFound:      "refund not found",
		ErrRefundCompleted:     "refund already completed",
		ErrUserNotInTenant:     "user is in no tenant",
		ErrWorkflowUnavailable: "workflow service unavailable",
		ErrInvalidPodSpec:      "internal server error",
		ErrPodFailed:           "internal server error",
		ErrPodGone:             "internal server error",
		ErrInvalidAgentID:      "invalid agent_id",
	}
	suite.Len(pinned, len(Table))
	for sentinel, message := range pinned {
		wrapped := fmt.Errorf("policy check for agent gateway-fixture-refund: %w", sentinel)

		suite.Equal(message, Public(wrapped), sentinel.Error())
	}
}

func (suite *ErrsTestSuite) TestPublicHidesUnknownAndNilErrors() {
	suite.Equal("internal server error", Public(errors.New("dial tcp 10.0.0.1:443: secret-ish detail")))
	suite.Equal("internal server error", Public(nil))
}

func (suite *ErrsTestSuite) TestPublicNeverLeaksTheWrappedInternalText() {
	wrapped := fmt.Errorf("tool payout for user-b with key abc123: %w", ErrCrossUser)

	suite.NotContains(Public(wrapped), "user-b")
	suite.NotContains(Public(wrapped), "abc123")
}

func (suite *ErrsTestSuite) TestDenyEnvelopeCarriesOnlyThePublicMessage() {
	for _, mapping := range Table {
		if mapping.Reason == "" {
			continue
		}
		rw := httptest.NewRecorder()
		wrapped := fmt.Errorf("internal detail: %w", mapping.Err)

		contracts.DenyErrorResponse(rw, errors.New(Public(wrapped)), mapping.Status, mapping.Reason, "aud-1")

		suite.Equal(`{"success":false,"error":{"message":"`+mapping.Public+`"},"reason":"`+mapping.Reason+
			`","audit_id":"aud-1"}`, rw.Body.String(), mapping.Reason)
		suite.NotContains(rw.Body.String(), "internal detail")
	}
}

func TestErrsTestSuite(t *testing.T) {
	suite.Run(t, new(ErrsTestSuite))
}
