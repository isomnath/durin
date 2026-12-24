package contracts

import "net/http"

// Success kinds, the x-durin-status names of api/mockprovider-api.yaml.
const (
	SuccessOK = "SUCCESS_OK"
)

// Error kinds, the x-durin-status names of api/mockprovider-api.yaml.
const (
	ErrorBadRequest            = "ERROR_BAD_REQUEST"
	ErrorUnauthorized          = "ERROR_UNAUTHORIZED"
	ErrorNotFound              = "ERROR_NOT_FOUND"
	ErrorMethodNotAllowed      = "ERROR_METHOD_NOT_ALLOWED"
	ErrorDuplicatePayout       = "ERROR_DUPLICATE_PAYOUT"
	ErrorPaymentMethodInactive = "ERROR_PAYMENT_METHOD_INACTIVE"
	ErrorPaymentMethodNotOwned = "ERROR_PAYMENT_METHOD_NOT_OWNED"
	ErrorInternalServer        = "ERROR_INTERNAL_SERVER"
)

var successStatuses = map[string]int{
	SuccessOK: http.StatusOK,
}

var errorStatuses = map[string]int{
	ErrorBadRequest:            http.StatusBadRequest,
	ErrorUnauthorized:          http.StatusUnauthorized,
	ErrorNotFound:              http.StatusNotFound,
	ErrorMethodNotAllowed:      http.StatusMethodNotAllowed,
	ErrorDuplicatePayout:       http.StatusConflict,
	ErrorPaymentMethodInactive: http.StatusUnprocessableEntity,
	ErrorPaymentMethodNotOwned: http.StatusUnprocessableEntity,
	ErrorInternalServer:        http.StatusInternalServerError,
}

// Header names.
const (
	HeaderAPIKey         = "X-API-Key"
	HeaderIdempotencyKey = "Idempotency-Key"
)

// Payment method types and statuses of the seed.
const (
	MethodTypeCard      = "card"
	MethodTypeWallet    = "wallet"
	MethodStatusActive  = "active"
	MethodStatusExpired = "expired"
)

// Values of the result label on durin_mockprovider_payouts_total, one per POST /payouts outcome.
const (
	PayoutResultOK                    = "ok"
	PayoutResultDuplicate             = "duplicate"
	PayoutResultPaymentMethodNotOwned = "payment_method_not_owned"
	PayoutResultPaymentMethodInactive = "payment_method_inactive"
	PayoutResultBadRequest            = "bad_request"
	PayoutResultUnauthorized          = "unauthorized"
)

// PayoutResults lists every result label value, in the order above.
var PayoutResults = []string{
	PayoutResultOK,
	PayoutResultDuplicate,
	PayoutResultPaymentMethodNotOwned,
	PayoutResultPaymentMethodInactive,
	PayoutResultBadRequest,
	PayoutResultUnauthorized,
}
