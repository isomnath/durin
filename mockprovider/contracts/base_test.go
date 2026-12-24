package contracts_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/mockprovider/contracts"
)

type UnmarshalRequestTestSuite struct {
	suite.Suite
	object string
}

func (suite *UnmarshalRequestTestSuite) SetupTest() {
	suite.object = `{"user_id":"user-a","order_id":"order-2","payment_method_id":"pm-a-wallet"}`
}

// paddedRequest pads the valid object with trailing whitespace to exactly size bytes, so only
// the size can make the decode fail.
func (suite *UnmarshalRequestTestSuite) paddedRequest(size int) *http.Request {
	body := suite.object + strings.Repeat(" ", size-len(suite.object))
	suite.Require().Len(body, size)
	return httptest.NewRequest(http.MethodPost, "/payouts", strings.NewReader(body))
}

func (suite *UnmarshalRequestTestSuite) TestBodyOfExactlyTheCapDecodes() {
	var request contracts.PayoutRequest

	err := contracts.UnmarshalRequest(suite.paddedRequest(contracts.MaxRequestBodyBytes), &request)

	suite.NoError(err)
	suite.Equal(contracts.PayoutRequest{UserID: "user-a", OrderID: "order-2", PaymentMethodID: "pm-a-wallet"}, request)
}

func (suite *UnmarshalRequestTestSuite) TestBodyOneByteOverTheCapFailsAsInvalidRequestBody() {
	var request contracts.PayoutRequest

	err := contracts.UnmarshalRequest(suite.paddedRequest(contracts.MaxRequestBodyBytes+1), &request)

	suite.EqualError(err, "invalid request body")
}

func (suite *UnmarshalRequestTestSuite) TestCapIs64KiB() {
	suite.Equal(65536, contracts.MaxRequestBodyBytes)
}

func TestUnmarshalRequestTestSuite(t *testing.T) {
	suite.Run(t, new(UnmarshalRequestTestSuite))
}
