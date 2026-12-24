package contracts

// PingResponse is the /ping payload.
type PingResponse struct {
	Message string `json:"message"`
}

// PaymentMethod is one saved payment method.
type PaymentMethod struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// PaymentMethodsResponse is a user's payment methods, in seed order.
type PaymentMethodsResponse struct {
	UserID         string          `json:"user_id"`
	PaymentMethods []PaymentMethod `json:"payment_methods"`
}

// PayoutRequest is the POST /payouts body. Every field is required.
type PayoutRequest struct {
	UserID          string `json:"user_id"`
	OrderID         string `json:"order_id"`
	PaymentMethodID string `json:"payment_method_id"`
}

// PayoutResponse is the payout that was made.
type PayoutResponse struct {
	PayoutID        string `json:"payout_id"`
	IdempotencyKey  string `json:"idempotency_key"`
	PaymentMethodID string `json:"payment_method_id"`
}

// PayoutCountResponse is the payout count for one key.
type PayoutCountResponse struct {
	IdempotencyKey string `json:"idempotency_key"`
	Count          int    `json:"count"`
}
