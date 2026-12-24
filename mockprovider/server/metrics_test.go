package server

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/stretchr/testify/suite"
)

// MetricsTestSuite drives the full handler with the real store and metric.
type MetricsTestSuite struct {
	suite.Suite
	handler http.Handler
}

func (suite *MetricsTestSuite) SetupTest() {
	suite.handler, _ = loadTestConfig(suite.T())
}

func (suite *MetricsTestSuite) payout(apiKey, idempotencyKey, body string) int {
	headers := map[string]string{}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	status, _ := send(suite.handler, http.MethodPost, "/payouts", apiKey, headers, body)
	return status
}

func (suite *MetricsTestSuite) TestEachPayoutOutcomeIsCountedOnce() {
	wallet := `{"user_id":"user-a","order_id":"order-2","payment_method_id":"pm-a-wallet"}`
	suite.Equal(http.StatusOK, suite.payout(canaryKey, "refund-user-a-order-2", wallet))
	suite.Equal(http.StatusConflict, suite.payout(canaryKey, "refund-user-a-order-2", wallet))
	suite.Equal(http.StatusUnprocessableEntity, suite.payout(canaryKey, "refund-user-b-order-3",
		`{"user_id":"user-b","order_id":"order-3","payment_method_id":"pm-a-wallet"}`))
	suite.Equal(http.StatusUnprocessableEntity, suite.payout(canaryKey, "refund-user-a-order-1",
		`{"user_id":"user-a","order_id":"order-1","payment_method_id":"pm-a-card-expired"}`))
	suite.Equal(http.StatusBadRequest, suite.payout(canaryKey, "", wallet))
	suite.Equal(http.StatusUnauthorized, suite.payout("", "refund-user-a-order-1", wallet))
	// Calls that are not POST /payouts are never counted, even a 401.
	status, _ := send(suite.handler, http.MethodGet, "/payouts?idempotency_key=refund-user-a-order-2", "", nil, "")
	suite.Equal(http.StatusUnauthorized, status)
	status, _ = send(suite.handler, http.MethodGet, "/users/user-a/payment-methods", "", nil, "")
	suite.Equal(http.StatusUnauthorized, status)

	_, body := send(suite.handler, http.MethodGet, "/metrics", "", nil, "")
	series := regexp.MustCompile(`(?m)^durin_mockprovider_payouts_total\{.*$`).FindAllString(body, -1)
	suite.Equal([]string{
		`durin_mockprovider_payouts_total{result="bad_request"} 1`,
		`durin_mockprovider_payouts_total{result="duplicate"} 1`,
		`durin_mockprovider_payouts_total{result="ok"} 1`,
		`durin_mockprovider_payouts_total{result="payment_method_inactive"} 1`,
		`durin_mockprovider_payouts_total{result="payment_method_not_owned"} 1`,
		`durin_mockprovider_payouts_total{result="unauthorized"} 1`,
	}, series)
}

func TestMetricsTestSuite(t *testing.T) {
	suite.Run(t, new(MetricsTestSuite))
}
