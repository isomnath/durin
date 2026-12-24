package controllers

import (
	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/mockprovider/contracts"
)

// MockPaymentMethodsStore is the hand-written testify mock of paymentMethodsStore.
type MockPaymentMethodsStore struct {
	mock.Mock
}

var _ paymentMethodsStore = (*MockPaymentMethodsStore)(nil)

func (m *MockPaymentMethodsStore) PaymentMethods(userID string) ([]contracts.PaymentMethod, error) {
	args := m.Called(userID)
	methods, _ := args.Get(0).([]contracts.PaymentMethod)
	return methods, args.Error(1)
}

// MockPayoutsStore is the hand-written testify mock of payoutsStore.
type MockPayoutsStore struct {
	mock.Mock
}

var _ payoutsStore = (*MockPayoutsStore)(nil)

func (m *MockPayoutsStore) Payout(idempotencyKey, userID, paymentMethodID string) (contracts.PayoutResponse, error) {
	args := m.Called(idempotencyKey, userID, paymentMethodID)
	return args.Get(0).(contracts.PayoutResponse), args.Error(1)
}

func (m *MockPayoutsStore) Count(idempotencyKey string) int {
	args := m.Called(idempotencyKey)
	return args.Int(0)
}

// MockPayoutRecorder is the hand-written testify mock of payoutRecorder.
type MockPayoutRecorder struct {
	mock.Mock
}

var _ payoutRecorder = (*MockPayoutRecorder)(nil)

func (m *MockPayoutRecorder) RecordPayout(result string) {
	m.Called(result)
}
