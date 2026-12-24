package store

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/mockprovider/contracts"
	"github.com/isomnath/durin/mockprovider/errs"
)

type StoreTestSuite struct {
	suite.Suite
	store *Store
}

func (suite *StoreTestSuite) SetupTest() {
	suite.store = NewStore()
}

func (suite *StoreTestSuite) TestSeedHasPinnedMethods() {
	userA, err := suite.store.PaymentMethods("user-a")
	suite.Require().NoError(err)
	suite.Equal([]contracts.PaymentMethod{
		{ID: "pm-a-card", Type: "card", Status: "active"},
		{ID: "pm-a-card-expired", Type: "card", Status: "expired"},
		{ID: "pm-a-wallet", Type: "wallet", Status: "active"},
	}, userA)

	userB, err := suite.store.PaymentMethods("user-b")
	suite.Require().NoError(err)
	suite.Equal([]contracts.PaymentMethod{{ID: "pm-b-card", Type: "card", Status: "active"}}, userB)

	_, err = suite.store.PaymentMethods("user-x")
	suite.ErrorIs(err, errs.ErrUserNotFound)
}

func (suite *StoreTestSuite) TestFirstPayoutSucceedsAndConsumesKey() {
	payout, err := suite.store.Payout("refund-user-a-order-1", "user-a", "pm-a-card")

	suite.Require().NoError(err)
	suite.Equal(contracts.PayoutResponse{PayoutID: "po-1", IdempotencyKey: "refund-user-a-order-1",
		PaymentMethodID: "pm-a-card"}, payout)
	suite.Equal(1, suite.store.Count("refund-user-a-order-1"))

	second, err := suite.store.Payout("refund-user-b-order-3", "user-b", "pm-b-card")
	suite.Require().NoError(err)
	suite.Equal("po-2", second.PayoutID)
}

func (suite *StoreTestSuite) TestSecondPayoutOnKeyIsDuplicate() {
	_, err := suite.store.Payout("refund-user-a-order-1", "user-a", "pm-a-card")
	suite.Require().NoError(err)

	_, err = suite.store.Payout("refund-user-a-order-1", "user-a", "pm-a-card")

	suite.ErrorIs(err, errs.ErrDuplicatePayout)
	suite.Equal(1, suite.store.Count("refund-user-a-order-1"))
}

func (suite *StoreTestSuite) TestConcurrentPayoutsOnOneKeyPayOnce() {
	const callers = 50
	var wg sync.WaitGroup
	results := make(chan error, callers)
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := suite.store.Payout("refund-user-a-order-2", "user-a", "pm-a-wallet")
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	succeeded, duplicates := 0, 0
	for err := range results {
		if err == nil {
			succeeded++
		} else if suite.ErrorIs(err, errs.ErrDuplicatePayout) {
			duplicates++
		}
	}
	suite.Equal(1, succeeded)
	suite.Equal(callers-1, duplicates)
	suite.Equal(1, suite.store.Count("refund-user-a-order-2"))
}

func (suite *StoreTestSuite) TestInactiveMethodDoesNotConsumeKey() {
	_, err := suite.store.Payout("refund-user-a-order-2", "user-a", "pm-a-card-expired")
	suite.ErrorIs(err, errs.ErrPaymentMethodInactive)
	suite.Equal(0, suite.store.Count("refund-user-a-order-2"))

	payout, err := suite.store.Payout("refund-user-a-order-2", "user-a", "pm-a-wallet")
	suite.Require().NoError(err)
	suite.Equal("po-1", payout.PayoutID)
	suite.Equal(1, suite.store.Count("refund-user-a-order-2"))
}

func (suite *StoreTestSuite) TestNotOwnedMethodDoesNotConsumeKey() {
	_, err := suite.store.Payout("refund-user-b-order-3", "user-b", "pm-a-wallet")
	suite.ErrorIs(err, errs.ErrPaymentMethodNotOwned)
	_, err = suite.store.Payout("refund-user-x-order-9", "user-x", "pm-a-wallet")
	suite.ErrorIs(err, errs.ErrPaymentMethodNotOwned)
	suite.Equal(0, suite.store.Count("refund-user-b-order-3"))

	payout, err := suite.store.Payout("refund-user-b-order-3", "user-b", "pm-b-card")
	suite.Require().NoError(err)
	suite.Equal("po-1", payout.PayoutID)
	suite.Equal(1, suite.store.Count("refund-user-b-order-3"))
}

func (suite *StoreTestSuite) TestDuplicateWinsOverNotOwnedAndInactive() {
	_, err := suite.store.Payout("refund-user-a-order-2", "user-a", "pm-a-wallet")
	suite.Require().NoError(err)

	_, err = suite.store.Payout("refund-user-a-order-2", "user-a", "pm-a-card-expired")
	suite.ErrorIs(err, errs.ErrDuplicatePayout)
	_, err = suite.store.Payout("refund-user-a-order-2", "user-b", "pm-a-wallet")
	suite.ErrorIs(err, errs.ErrDuplicatePayout)
	suite.Equal(1, suite.store.Count("refund-user-a-order-2"))
}

func (suite *StoreTestSuite) TestCountPerKey() {
	suite.Equal(0, suite.store.Count("refund-user-a-order-1"))
	_, err := suite.store.Payout("refund-user-a-order-1", "user-a", "pm-a-card")
	suite.Require().NoError(err)

	suite.Equal(1, suite.store.Count("refund-user-a-order-1"))
	suite.Equal(0, suite.store.Count("refund-user-b-order-3"))
}

func TestStoreTestSuite(t *testing.T) {
	suite.Run(t, new(StoreTestSuite))
}
