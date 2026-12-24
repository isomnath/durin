// Package errs holds the mock provider's typed sentinel errors as package variables.
// Controllers map each one to its contracts status constant and its exact public message
// (api/mockprovider-api.yaml). A sentinel never carries the API key.
package errs

import "errors"

// StoreErrors are the outcomes of the payment store.
type StoreErrors error

// RequestErrors are the refusals of a request before it reaches the store.
type RequestErrors error

// Store sentinels.
var (
	ErrUserNotFound    StoreErrors = errors.New("user not found")
	ErrDuplicatePayout StoreErrors = errors.New("payout already made")
	// ErrPaymentMethodNotOwned's text is the exact public message.
	ErrPaymentMethodNotOwned StoreErrors = errors.New("payment_method_not_owned")
	ErrPaymentMethodInactive StoreErrors = errors.New("payment method not active")
)

// Request sentinels. Their texts are the exact public messages.
var (
	ErrInvalidAPIKey            RequestErrors = errors.New("invalid api key")
	ErrIdempotencyKeyRequired   RequestErrors = errors.New("idempotency key is required")
	ErrIdempotencyQueryRequired RequestErrors = errors.New("idempotency_key is required")
	ErrInvalidRequestBody       RequestErrors = errors.New("invalid request body")
	ErrUserIDRequired           RequestErrors = errors.New("user_id is required")
	ErrOrderIDRequired          RequestErrors = errors.New("order_id is required")
	ErrPaymentMethodIDRequired  RequestErrors = errors.New("payment_method_id is required")
)

// ServerErrors are the failures the caller cannot fix.
type ServerErrors error

// ErrInternalServer's text is the exact public message of every 500.
var ErrInternalServer ServerErrors = errors.New("internal server error")

// publicError carries the exact public message for a sentinel whose message names the subject.
// errors.Is still matches the sentinel.
type publicError struct {
	sentinel error
	message  string
}

func (e *publicError) Error() string { return e.message }

func (e *publicError) Unwrap() error { return e.sentinel }

// UserNotFound is ErrUserNotFound with the public message "user <id> not found".
func UserNotFound(userID string) error {
	return &publicError{sentinel: ErrUserNotFound, message: "user " + userID + " not found"}
}

// DuplicatePayout is ErrDuplicatePayout with the public message "payout already made for <key>".
func DuplicatePayout(idempotencyKey string) error {
	return &publicError{sentinel: ErrDuplicatePayout, message: "payout already made for " + idempotencyKey}
}

// PaymentMethodInactive is ErrPaymentMethodInactive with the public message
// "payment method <id> is not active".
func PaymentMethodInactive(paymentMethodID string) error {
	return &publicError{sentinel: ErrPaymentMethodInactive,
		message: "payment method " + paymentMethodID + " is not active"}
}
