package controllers

import "github.com/isomnath/durin/mockprovider/contracts"

// paymentMethodsStore is what PaymentMethodsController needs from the store.
type paymentMethodsStore interface {
	PaymentMethods(userID string) ([]contracts.PaymentMethod, error)
}

// payoutsStore is what PayoutsController needs from the store.
type payoutsStore interface {
	Payout(idempotencyKey, userID, paymentMethodID string) (contracts.PayoutResponse, error)
	Count(idempotencyKey string) int
}

// payoutRecorder counts each POST /payouts call by result.
type payoutRecorder interface {
	RecordPayout(result string)
}
