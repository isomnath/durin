package controllers_test

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/controllers"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/gateway"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/server"
)

type RefundControllerTestSuite struct {
	suite.Suite
	service *controllers.MockRefundService
	logs    *bytes.Buffer
	router  *mux.Router
}

// SetupTest loads the base config, points log.Log at a buffer and builds the real API router over the
// refund controller with a mock refund service and the gateway scrubber over a canary key.
func (suite *RefundControllerTestSuite) SetupTest() {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT": "9090",
	} {
		suite.T().Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	suite.logs = &bytes.Buffer{}
	log.Log.SetOutput(suite.logs)
	store := &gateway.MockSecretStore{}
	store.On("Get", contracts.SecretMockProviderAPIKey).Return(canary, nil)
	store.On("Get", contracts.SecretAnthropicAPIKey).Return(anthropicCanary, nil)
	suite.service = &controllers.MockRefundService{}
	suite.router = server.APIRouter(controllers.NewRefundController(suite.service, gateway.NewScrubber(store)))
}

func (suite *RefundControllerTestSuite) TearDownTest() {
	suite.service.AssertExpectations(suite.T())
	viper.Reset()
}

func (suite *RefundControllerTestSuite) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rw := httptest.NewRecorder()
	suite.router.ServeHTTP(rw, req)
	return rw
}

func (suite *RefundControllerTestSuite) assertEnvelope(rw *httptest.ResponseRecorder, status int, body string) {
	suite.Equal(status, rw.Code)
	suite.Equal("application/json", rw.Header().Get("Content-Type"))
	suite.JSONEq(body, rw.Body.String())
	suite.Equal(body, rw.Body.String(), "exact bytes")
}

func call1() contracts.CreateRefundRequest {
	return contracts.CreateRefundRequest{UserID: "user-a", OrderID: "order-1", TicketText: "Please refund."}
}

const call1Body = `{"user_id":"user-a","order_id":"order-1","ticket_text":"Please refund."}`

// assertRefusedWithoutStart sends one body and asserts the exact 400 envelope and no service call.
func (suite *RefundControllerTestSuite) assertRefusedWithoutStart(body, message string) {
	rw := suite.do(http.MethodPost, "/refunds", body)

	suite.assertEnvelope(rw, http.StatusBadRequest, `{"success":false,"error":{"message":"`+message+`"}}`)
	suite.service.AssertNotCalled(suite.T(), "Submit", mock.Anything, mock.Anything)
}

func (suite *RefundControllerTestSuite) TestSubmitReturnsAcceptedForANewRun() {
	suite.service.On("Submit", mock.Anything, call1()).Return(contracts.CreateRefundResponse{
		RefundID: "refund-user-a-order-1", Status: "running", Joined: false}, nil).Once()

	rw := suite.do(http.MethodPost, "/refunds", call1Body)

	suite.assertEnvelope(rw, http.StatusAccepted,
		`{"success":true,"data":{"refund_id":"refund-user-a-order-1","status":"running","joined":false}}`)
}

func (suite *RefundControllerTestSuite) TestSubmitReturnsAcceptedJoinedForARunningRun() {
	suite.service.On("Submit", mock.Anything, call1()).Return(contracts.CreateRefundResponse{
		RefundID: "refund-user-a-order-1", Status: "running", Joined: true}, nil).Once()

	rw := suite.do(http.MethodPost, "/refunds", call1Body)

	suite.assertEnvelope(rw, http.StatusAccepted,
		`{"success":true,"data":{"refund_id":"refund-user-a-order-1","status":"running","joined":true}}`)
}

func (suite *RefundControllerTestSuite) TestSubmitReturnsConflictWhenWorkflowCompleted() {
	suite.service.On("Submit", mock.Anything, call1()).Return(contracts.CreateRefundResponse{},
		fmt.Errorf("%w: refund-user-a-order-1", errs.ErrRefundCompleted)).Once()

	rw := suite.do(http.MethodPost, "/refunds", call1Body)

	suite.assertEnvelope(rw, http.StatusConflict,
		`{"success":false,"error":{"message":"refund refund-user-a-order-1 already completed"}}`)
}

func (suite *RefundControllerTestSuite) TestSubmitRejectsAnInvalidBody() {
	for _, body := range []string{``, `{`, `[]`, `"user-a"`, `{"user_id":5,"order_id":"order-1"}`} {
		suite.assertRefusedWithoutStart(body, "invalid request body")
	}
}

// The body is the valid call 1 body padded with trailing whitespace, which JSON accepts, so only the
// 1 MiB cap can refuse it.
func (suite *RefundControllerTestSuite) TestSubmitReturnsInvalidBodyWhenBodyIsOverTheCap() {
	body := call1Body + strings.Repeat(" ", contracts.MaxRequestBodyBytes+1-len(call1Body))
	suite.Require().Len(body, contracts.MaxRequestBodyBytes+1)

	suite.assertRefusedWithoutStart(body, "invalid request body")
}

func (suite *RefundControllerTestSuite) TestSubmitRejectsAMissingUserID() {
	suite.assertRefusedWithoutStart(`{"order_id":"order-1"}`, "user_id is required")
	suite.assertRefusedWithoutStart(`{"user_id":"","order_id":"order-1"}`, "user_id is required")
	suite.assertRefusedWithoutStart(`{}`, "user_id is required")
	suite.assertRefusedWithoutStart(`{"user_id":"user-a"}`, "order_id is required")
}

func (suite *RefundControllerTestSuite) TestSubmitRejectsAnInvalidUserID() {
	for _, userID := range []string{"user-", "user-A", "user-12345678901", "admin", "user-a ", "user-a-b"} {
		suite.assertRefusedWithoutStart(`{"user_id":"`+userID+`","order_id":"order-12345678901"}`, "user_id is invalid")
	}
}

func (suite *RefundControllerTestSuite) TestSubmitRejectsAnInvalidOrderID() {
	for _, orderID := range []string{"order-", "order-12345678901", "ORDER-1", "order-1/2", "1"} {
		suite.assertRefusedWithoutStart(`{"user_id":"user-a","order_id":"`+orderID+`"}`, "order_id is invalid")
	}
}

func (suite *RefundControllerTestSuite) TestSubmitRejectsALongTicketText() {
	suite.assertRefusedWithoutStart(`{"user_id":"user-a","order_id":"order-1","ticket_text":"`+strings.Repeat("é", 2001)+`"}`,
		"ticket_text is longer than 2000 characters")

	// 2000 characters, 4000 bytes, pass.
	long := strings.Repeat("é", 2000)
	suite.service.On("Submit", mock.Anything, contracts.CreateRefundRequest{UserID: "user-a", OrderID: "order-1",
		TicketText: long}).Return(contracts.CreateRefundResponse{RefundID: "refund-user-a-order-1", Status: "running"},
		nil).Once()
	rw := suite.do(http.MethodPost, "/refunds", `{"user_id":"user-a","order_id":"order-1","ticket_text":"`+long+`"}`)
	suite.Equal(http.StatusAccepted, rw.Code)
}

func (suite *RefundControllerTestSuite) TestSubmitRejectsAUserInNoTenant() {
	req := contracts.CreateRefundRequest{UserID: "user-zz", OrderID: "order-1"}
	suite.service.On("Submit", mock.Anything, req).Return(contracts.CreateRefundResponse{},
		fmt.Errorf("%w: user user-zz", errs.ErrUserNotInTenant)).Once()

	rw := suite.do(http.MethodPost, "/refunds", `{"user_id":"user-zz","order_id":"order-1"}`)

	suite.assertEnvelope(rw, http.StatusBadRequest, `{"success":false,"error":{"message":"user_id user-zz is in no tenant"}}`)
}

func (suite *RefundControllerTestSuite) TestSubmitReturnsUnavailableWhenTemporalIsDown() {
	suite.service.On("Submit", mock.Anything, call1()).Return(contracts.CreateRefundResponse{},
		fmt.Errorf("%w: start refund-user-a-order-1: dial tcp 127.0.0.1:7233: connect: connection refused",
			errs.ErrWorkflowUnavailable)).Once()

	rw := suite.do(http.MethodPost, "/refunds", call1Body)

	suite.assertEnvelope(rw, http.StatusServiceUnavailable,
		`{"success":false,"error":{"message":"workflow service unavailable"}}`)
}

func (suite *RefundControllerTestSuite) TestSubmitAnswersAFaultWithTheInternalErrorAndARedactedLog() {
	suite.service.On("Submit", mock.Anything, call1()).Return(contracts.CreateRefundResponse{},
		errors.New("encode failed near "+canary)).Once()

	rw := suite.do(http.MethodPost, "/refunds", call1Body)

	suite.assertEnvelope(rw, http.StatusInternalServerError, `{"success":false,"error":{"message":"internal server error"}}`)
	suite.Contains(suite.logs.String(), "refund API fault: encode failed near ")
	suite.NotContains(suite.logs.String(), canary)
}

func (suite *RefundControllerTestSuite) TestStatusReturnsTheRefund() {
	ts := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	suite.service.On("Status", mock.Anything, "refund-user-a-order-1").Return(contracts.RefundStatusResponse{
		Status: "running",
		Steps: []contracts.StepRow{{TS: ts, AuditID: "a-1", AgentID: "refund-user-a-order-1-coordinator",
			Role: "coordinator", Kind: "model", Target: "fake-large", Decision: "allow", Reason: "granted",
			TokensIn: 120, TokensOut: 130}},
		Agents: []contracts.AgentRow{{AgentID: "refund-user-a-order-1-coordinator", Role: "coordinator",
			State: "running", TokensUsed: 250, TokenBudget: 20000, CostUSD: 0}},
	}, nil).Once()

	rw := suite.do(http.MethodGet, "/refunds/refund-user-a-order-1", "")

	suite.assertEnvelope(rw, http.StatusOK, `{"success":true,"data":{"status":"running","steps":[{"ts":"2026-12-20T10:00:00Z",`+
		`"audit_id":"a-1","agent_id":"refund-user-a-order-1-coordinator","role":"coordinator","kind":"model",`+
		`"target":"fake-large","decision":"allow","reason":"granted","tokens_in":120,"tokens_out":130}],`+
		`"agents":[{"agent_id":"refund-user-a-order-1-coordinator","role":"coordinator","state":"running",`+
		`"tokens_used":250,"token_budget":20000,"cost_usd":0}]}}`)
}

func (suite *RefundControllerTestSuite) TestStatusReturnsTheOutcomeOfASettledRefund() {
	suite.service.On("Status", mock.Anything, "refund-user-a-order-1").Return(contracts.RefundStatusResponse{
		Status: "completed", Steps: []contracts.StepRow{}, Agents: []contracts.AgentRow{},
		Outcome: &contracts.RefundOutcome{Paid: true, PaymentMethodID: "pm-a-card", PayoutID: "po-000001"},
	}, nil).Once()

	rw := suite.do(http.MethodGet, "/refunds/refund-user-a-order-1", "")

	suite.assertEnvelope(rw, http.StatusOK, `{"success":true,"data":{"status":"completed","steps":[],"agents":[],`+
		`"outcome":{"paid":true,"payment_method_id":"pm-a-card","payout_id":"po-000001"}}}`)
}

func (suite *RefundControllerTestSuite) TestStatusReturnsNotFoundForAnUnknownRefund() {
	suite.service.On("Status", mock.Anything, "refund-user-a-order-9").Return(contracts.RefundStatusResponse{},
		fmt.Errorf("%w: refund-user-a-order-9", errs.ErrRefundNotFound)).Once()

	rw := suite.do(http.MethodGet, "/refunds/refund-user-a-order-9", "")

	suite.assertEnvelope(rw, http.StatusNotFound, `{"success":false,"error":{"message":"refund refund-user-a-order-9 not found"}}`)
}

func (suite *RefundControllerTestSuite) TestStatusReturnsNotFoundForAMalformedID() {
	for _, id := range []string{"refund-user-a-order-12345678901", "refund-user--order-1", "order-1", "REFUND-user-a-order-1"} {
		rw := suite.do(http.MethodGet, "/refunds/"+id, "")

		suite.assertEnvelope(rw, http.StatusNotFound, `{"success":false,"error":{"message":"refund `+id+` not found"}}`)
	}
	suite.service.AssertNotCalled(suite.T(), "Status", mock.Anything, mock.Anything)
}

func (suite *RefundControllerTestSuite) TestStatusReturnsUnavailableWhenTemporalIsDown() {
	suite.service.On("Status", mock.Anything, "refund-user-a-order-1").Return(contracts.RefundStatusResponse{},
		fmt.Errorf("%w: query refund-user-a-order-1: unavailable", errs.ErrWorkflowUnavailable)).Once()

	rw := suite.do(http.MethodGet, "/refunds/refund-user-a-order-1", "")

	suite.assertEnvelope(rw, http.StatusServiceUnavailable,
		`{"success":false,"error":{"message":"workflow service unavailable"}}`)
}

func (suite *RefundControllerTestSuite) TestWrongMethodOnRefundsIsMethodNotAllowed() {
	for method, path := range map[string]string{
		http.MethodGet: "/refunds", http.MethodPut: "/refunds", http.MethodDelete: "/refunds/refund-user-a-order-1",
		http.MethodPost: "/refunds/refund-user-a-order-1",
	} {
		rw := suite.do(method, path, "")

		suite.assertEnvelope(rw, http.StatusMethodNotAllowed,
			`{"success":false,"error":{"message":"method `+method+` not allowed on `+path+`"}}`)
	}
	rw := suite.do(http.MethodGet, "/ping", "")
	suite.assertEnvelope(rw, http.StatusOK, `{"success":true,"data":{"message":"pong"}}`)
	rw = suite.do(http.MethodGet, "/no-such-route", "")
	suite.assertEnvelope(rw, http.StatusNotFound, `{"success":false,"error":{"message":"route /no-such-route not found"}}`)
}

func TestRefundControllerTestSuite(t *testing.T) {
	suite.Run(t, new(RefundControllerTestSuite))
}
