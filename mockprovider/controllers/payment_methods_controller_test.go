package controllers_test

import (
	"net/http"
	"testing"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/mockprovider/contracts"
	"github.com/isomnath/durin/mockprovider/controllers"
	"github.com/isomnath/durin/mockprovider/errs"
	"github.com/isomnath/durin/mockprovider/server"
)

type PaymentMethodsControllerTestSuite struct {
	suite.Suite
	store  *controllers.MockPaymentMethodsStore
	router *mux.Router
}

func (suite *PaymentMethodsControllerTestSuite) SetupTest() {
	loadTestConfig(suite.T())
	suite.store = &controllers.MockPaymentMethodsStore{}
	payouts := controllers.NewPayoutsController(&controllers.MockPayoutsStore{}, &controllers.MockPayoutRecorder{}, canaryKey)
	suite.router = server.ProviderRouter(controllers.NewPaymentMethodsController(suite.store, canaryKey), payouts,
		http.NotFoundHandler())
}

func (suite *PaymentMethodsControllerTestSuite) TestListsSeededMethodsForUser() {
	suite.store.On("PaymentMethods", "user-a").Return([]contracts.PaymentMethod{
		{ID: "pm-a-card", Type: "card", Status: "active"},
		{ID: "pm-a-card-expired", Type: "card", Status: "expired"},
		{ID: "pm-a-wallet", Type: "wallet", Status: "active"},
	}, nil).Once()

	status, body := serve(suite.router, http.MethodGet, "/users/user-a/payment-methods", canaryKey, nil, nil)

	suite.Equal(http.StatusOK, status)
	suite.Equal(`{"success":true,"data":{"user_id":"user-a","payment_methods":[`+
		`{"id":"pm-a-card","type":"card","status":"active"},`+
		`{"id":"pm-a-card-expired","type":"card","status":"expired"},`+
		`{"id":"pm-a-wallet","type":"wallet","status":"active"}]}}`, body)
	suite.store.AssertExpectations(suite.T())
}

func (suite *PaymentMethodsControllerTestSuite) TestUnknownUserIs404() {
	suite.store.On("PaymentMethods", "user-x").Return(nil, errs.ErrUserNotFound).Once()

	status, body := serve(suite.router, http.MethodGet, "/users/user-x/payment-methods", canaryKey, nil, nil)

	suite.Equal(http.StatusNotFound, status)
	suite.Equal(`{"success":false,"error":{"message":"user user-x not found"}}`, body)
	suite.store.AssertExpectations(suite.T())
}

func (suite *PaymentMethodsControllerTestSuite) TestMissingKeyIs401() {
	status, body := serve(suite.router, http.MethodGet, "/users/user-a/payment-methods", "", nil, nil)

	suite.Equal(http.StatusUnauthorized, status)
	suite.Equal(`{"success":false,"error":{"message":"invalid api key"}}`, body)
	suite.store.AssertNotCalled(suite.T(), "PaymentMethods", mock.Anything)
}

func (suite *PaymentMethodsControllerTestSuite) TestWrongKeyIs401() {
	status, body := serve(suite.router, http.MethodGet, "/users/user-a/payment-methods", wrongKey, nil, nil)

	suite.Equal(http.StatusUnauthorized, status)
	suite.Equal(`{"success":false,"error":{"message":"invalid api key"}}`, body)
	suite.store.AssertNotCalled(suite.T(), "PaymentMethods", mock.Anything)
}

func TestPaymentMethodsControllerTestSuite(t *testing.T) {
	suite.Run(t, new(PaymentMethodsControllerTestSuite))
}
