package errs_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/mockprovider/errs"
)

type ErrsTestSuite struct {
	suite.Suite
}

func (suite *ErrsTestSuite) SetupTest() {}

func (suite *ErrsTestSuite) TestFixedSentinelsCarryTheExactPublicMessages() {
	suite.EqualError(errs.ErrUserIDRequired, "user_id is required")
	suite.EqualError(errs.ErrOrderIDRequired, "order_id is required")
	suite.EqualError(errs.ErrPaymentMethodIDRequired, "payment_method_id is required")
	suite.EqualError(errs.ErrInternalServer, "internal server error")
}

func (suite *ErrsTestSuite) TestUserNotFoundNamesTheUserAndMatchesItsSentinel() {
	err := errs.UserNotFound("user-x")

	suite.EqualError(err, "user user-x not found")
	suite.True(errors.Is(err, errs.ErrUserNotFound))
}

func (suite *ErrsTestSuite) TestDuplicatePayoutNamesTheKeyAndMatchesItsSentinel() {
	err := errs.DuplicatePayout("refund-user-a-order-2")

	suite.EqualError(err, "payout already made for refund-user-a-order-2")
	suite.True(errors.Is(err, errs.ErrDuplicatePayout))
}

func (suite *ErrsTestSuite) TestPaymentMethodInactiveNamesTheMethodAndMatchesItsSentinel() {
	err := errs.PaymentMethodInactive("pm-a-card-expired")

	suite.EqualError(err, "payment method pm-a-card-expired is not active")
	suite.True(errors.Is(err, errs.ErrPaymentMethodInactive))
	suite.False(errors.Is(err, errs.ErrDuplicatePayout))
}

func TestErrsTestSuite(t *testing.T) {
	suite.Run(t, new(ErrsTestSuite))
}
