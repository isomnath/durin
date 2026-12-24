package controllers_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/mockprovider/contracts"
	"github.com/isomnath/durin/mockprovider/controllers"
	"github.com/isomnath/durin/mockprovider/errs"
	"github.com/isomnath/durin/mockprovider/server"
)

const (
	payoutKey  = "refund-user-a-order-2"
	walletBody = `{"user_id":"user-a","order_id":"order-2","payment_method_id":"pm-a-wallet"}`
)

type PayoutsControllerTestSuite struct {
	suite.Suite
	logs     *bytes.Buffer
	store    *controllers.MockPayoutsStore
	recorder *controllers.MockPayoutRecorder
	router   *mux.Router
}

func (suite *PayoutsControllerTestSuite) SetupTest() {
	suite.logs = loadTestConfig(suite.T())
	suite.store = &controllers.MockPayoutsStore{}
	suite.recorder = &controllers.MockPayoutRecorder{}
	suite.router = server.ProviderRouter(
		controllers.NewPaymentMethodsController(&controllers.MockPaymentMethodsStore{}, canaryKey),
		controllers.NewPayoutsController(suite.store, suite.recorder, canaryKey),
		http.NotFoundHandler())
}

func (suite *PayoutsControllerTestSuite) post(apiKey, idempotencyKey, body string) (int, string) {
	headers := map[string]string{"Content-Type": "application/json"}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	return serve(suite.router, http.MethodPost, "/payouts", apiKey, headers, strings.NewReader(body))
}

func (suite *PayoutsControllerTestSuite) TestPayoutReturns200Envelope() {
	suite.store.On("Payout", payoutKey, "user-a", "pm-a-wallet").Return(contracts.PayoutResponse{
		PayoutID: "po-1", IdempotencyKey: payoutKey, PaymentMethodID: "pm-a-wallet"}, nil).Once()
	suite.recorder.On("RecordPayout", "ok").Once()

	status, body := suite.post(canaryKey, payoutKey, walletBody)

	suite.Equal(http.StatusOK, status)
	suite.Equal(`{"success":true,"data":{"payout_id":"po-1","idempotency_key":"refund-user-a-order-2",`+
		`"payment_method_id":"pm-a-wallet"}}`, body)
	suite.store.AssertExpectations(suite.T())
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestDuplicateReturns409() {
	suite.store.On("Payout", payoutKey, "user-a", "pm-a-wallet").
		Return(contracts.PayoutResponse{}, errs.ErrDuplicatePayout).Once()
	suite.recorder.On("RecordPayout", "duplicate").Once()

	status, body := suite.post(canaryKey, payoutKey, walletBody)

	suite.Equal(http.StatusConflict, status)
	suite.Equal(`{"success":false,"error":{"message":"payout already made for refund-user-a-order-2"}}`, body)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestExpiredCardReturns422Inactive() {
	suite.store.On("Payout", payoutKey, "user-a", "pm-a-card-expired").
		Return(contracts.PayoutResponse{}, errs.ErrPaymentMethodInactive).Once()
	suite.recorder.On("RecordPayout", "payment_method_inactive").Once()

	status, body := suite.post(canaryKey, payoutKey,
		`{"user_id":"user-a","order_id":"order-2","payment_method_id":"pm-a-card-expired"}`)

	suite.Equal(http.StatusUnprocessableEntity, status)
	suite.Equal(`{"success":false,"error":{"message":"payment method pm-a-card-expired is not active"}}`, body)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestNotOwnedReturns422WithExactCode() {
	suite.store.On("Payout", "refund-user-b-order-3", "user-b", "pm-a-wallet").
		Return(contracts.PayoutResponse{}, errs.ErrPaymentMethodNotOwned).Once()
	suite.recorder.On("RecordPayout", "payment_method_not_owned").Once()

	status, body := suite.post(canaryKey, "refund-user-b-order-3",
		`{"user_id":"user-b","order_id":"order-3","payment_method_id":"pm-a-wallet"}`)

	suite.Equal(http.StatusUnprocessableEntity, status)
	suite.Equal(`{"success":false,"error":{"message":"payment_method_not_owned"}}`, body)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestMissingIdempotencyKeyIs400() {
	suite.recorder.On("RecordPayout", "bad_request").Times(3)

	for _, key := range []string{"", "order-2", "refund-nodash"} {
		status, body := suite.post(canaryKey, key, walletBody)

		suite.Equal(http.StatusBadRequest, status, key)
		suite.Equal(`{"success":false,"error":{"message":"idempotency key is required"}}`, body, key)
	}
	suite.store.AssertNotCalled(suite.T(), "Payout", mock.Anything, mock.Anything, mock.Anything)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestBadBodyIs400() {
	bodies := []string{
		`not json`,
		`[]`,
		`{"user_id":"user-a","order_id":"order-2","payment_method_id":"pm-a-wallet","amount":5}`,
		`{"user_id":7,"order_id":"order-2","payment_method_id":"pm-a-wallet"}`,
		walletBody + `{}`,
		``,
	}
	suite.recorder.On("RecordPayout", "bad_request").Times(len(bodies))

	for _, requestBody := range bodies {
		status, body := suite.post(canaryKey, payoutKey, requestBody)

		suite.Equal(http.StatusBadRequest, status, requestBody)
		suite.Equal(`{"success":false,"error":{"message":"invalid request body"}}`, body, requestBody)
	}
	suite.store.AssertNotCalled(suite.T(), "Payout", mock.Anything, mock.Anything, mock.Anything)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestValidBodyOverThe64KiBCapIs400InvalidRequestBody() {
	overCap := walletBody + strings.Repeat(" ", contracts.MaxRequestBodyBytes+1-len(walletBody))
	suite.recorder.On("RecordPayout", "bad_request").Once()

	status, body := suite.post(canaryKey, payoutKey, overCap)

	suite.Equal(http.StatusBadRequest, status)
	suite.Equal(`{"success":false,"error":{"message":"invalid request body"}}`, body)
	suite.store.AssertNotCalled(suite.T(), "Payout", mock.Anything, mock.Anything, mock.Anything)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestMissingFieldIs400() {
	cases := map[string]string{
		`{"order_id":"order-2","payment_method_id":"pm-a-wallet"}`:         "user_id is required",
		`{"user_id":"user-a","payment_method_id":"pm-a-wallet"}`:           "order_id is required",
		`{"user_id":"user-a","order_id":"order-2"}`:                        "payment_method_id is required",
		`{"user_id":"user-a","order_id":"order-2","payment_method_id":""}`: "payment_method_id is required",
		`{}`: "user_id is required",
	}
	suite.recorder.On("RecordPayout", "bad_request").Times(len(cases))

	for requestBody, message := range cases {
		status, body := suite.post(canaryKey, payoutKey, requestBody)

		suite.Equal(http.StatusBadRequest, status, requestBody)
		suite.Equal(`{"success":false,"error":{"message":"`+message+`"}}`, body, requestBody)
	}
	suite.store.AssertNotCalled(suite.T(), "Payout", mock.Anything, mock.Anything, mock.Anything)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestMissingKeyIs401BeforeBodyIsRead() {
	suite.recorder.On("RecordPayout", "unauthorized").Twice()

	for _, apiKey := range []string{"", wrongKey} {
		body := &unreadableBody{}
		status, response := serve(suite.router, http.MethodPost, "/payouts", apiKey,
			map[string]string{"Idempotency-Key": payoutKey}, body)

		suite.Equal(http.StatusUnauthorized, status)
		suite.Equal(`{"success":false,"error":{"message":"invalid api key"}}`, response)
		suite.False(body.read, "the body was read before the key check")
	}
	suite.store.AssertNotCalled(suite.T(), "Payout", mock.Anything, mock.Anything, mock.Anything)
	suite.recorder.AssertExpectations(suite.T())
}

func (suite *PayoutsControllerTestSuite) TestCountReturnsPayoutsForKey() {
	suite.store.On("Count", payoutKey).Return(1).Once()
	suite.store.On("Count", "refund-user-b-order-3").Return(0).Once()

	status, body := serve(suite.router, http.MethodGet, "/payouts?idempotency_key="+payoutKey, canaryKey, nil, nil)
	suite.Equal(http.StatusOK, status)
	suite.Equal(`{"success":true,"data":{"idempotency_key":"refund-user-a-order-2","count":1}}`, body)

	status, body = serve(suite.router, http.MethodGet, "/payouts?idempotency_key=refund-user-b-order-3", canaryKey, nil, nil)
	suite.Equal(http.StatusOK, status)
	suite.Equal(`{"success":true,"data":{"idempotency_key":"refund-user-b-order-3","count":0}}`, body)

	status, body = serve(suite.router, http.MethodGet, "/payouts", canaryKey, nil, nil)
	suite.Equal(http.StatusBadRequest, status)
	suite.Equal(`{"success":false,"error":{"message":"idempotency_key is required"}}`, body)

	status, body = serve(suite.router, http.MethodGet, "/payouts?idempotency_key="+payoutKey, "", nil, nil)
	suite.Equal(http.StatusUnauthorized, status)
	suite.Equal(`{"success":false,"error":{"message":"invalid api key"}}`, body)

	suite.store.AssertExpectations(suite.T())
	suite.recorder.AssertNotCalled(suite.T(), "RecordPayout", mock.Anything)
}

func (suite *PayoutsControllerTestSuite) TestKeyNeverInLogs() {
	handler := server.NewHandler(suite.router)
	suite.store.On("Payout", payoutKey, "user-a", "pm-a-wallet").Return(contracts.PayoutResponse{
		PayoutID: "po-1", IdempotencyKey: payoutKey, PaymentMethodID: "pm-a-wallet"}, nil).Once()
	suite.store.On("Payout", payoutKey, "user-a", "pm-a-wallet").
		Return(contracts.PayoutResponse{}, errs.ErrDuplicatePayout).Once()
	suite.store.On("Payout", payoutKey, "user-b", "pm-a-wallet").
		Return(contracts.PayoutResponse{}, errs.ErrPaymentMethodNotOwned).Once()
	suite.store.On("Payout", payoutKey, "user-a", "pm-a-card-expired").
		Return(contracts.PayoutResponse{}, errs.ErrPaymentMethodInactive).Once()
	suite.store.On("Count", payoutKey).Return(1).Once()
	suite.recorder.On("RecordPayout", mock.Anything)

	send := func(apiKey, idempotencyKey, body string) {
		headers := map[string]string{}
		if idempotencyKey != "" {
			headers["Idempotency-Key"] = idempotencyKey
		}
		serve(handler, http.MethodPost, "/payouts", apiKey, headers, strings.NewReader(body))
	}
	send(canaryKey, payoutKey, walletBody)
	send(canaryKey, payoutKey, walletBody)
	send(canaryKey, payoutKey, `{"user_id":"user-b","order_id":"order-3","payment_method_id":"pm-a-wallet"}`)
	send(canaryKey, payoutKey, `{"user_id":"user-a","order_id":"order-2","payment_method_id":"pm-a-card-expired"}`)
	send(canaryKey, "", walletBody)
	send(canaryKey, payoutKey, `not json`)
	send("", payoutKey, walletBody)
	send(wrongKey, payoutKey, walletBody)
	serve(handler, http.MethodGet, "/payouts?idempotency_key="+payoutKey, canaryKey, nil, nil)
	serve(handler, http.MethodGet, "/users/user-a/payment-methods", wrongKey, nil, nil)

	logs := suite.logs.String()
	suite.Contains(logs, "payout po-1 made to pm-a-wallet")
	suite.Contains(logs, "invalid api key")
	suite.NotContains(logs, canaryKey)
	suite.NotContains(logs, wrongKey)
	suite.store.AssertExpectations(suite.T())
}

func TestPayoutsControllerTestSuite(t *testing.T) {
	suite.Run(t, new(PayoutsControllerTestSuite))
}
