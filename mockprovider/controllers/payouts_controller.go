package controllers

import (
	"errors"
	"net/http"
	"regexp"

	"github.com/isomnath/durin/mockprovider/contracts"
	"github.com/isomnath/durin/mockprovider/errs"
	"github.com/isomnath/durin/mockprovider/log"
)

// idempotencyKeyPattern is the Idempotency-Key pattern of api/mockprovider-api.yaml.
var idempotencyKeyPattern = regexp.MustCompile(`^refund-.+-.+$`)

// PayoutsController serves POST /payouts and GET /payouts.
type PayoutsController struct {
	store    payoutsStore
	recorder payoutRecorder
	apiKey   []byte
}

// NewPayoutsController builds the controller with the store, the payout metric and the configured API key.
func NewPayoutsController(store payoutsStore, recorder payoutRecorder, apiKey string) *PayoutsController {
	return &PayoutsController{store: store, recorder: recorder, apiKey: []byte(apiKey)}
}

// Create pays out a refund. Checked in this order: key 401 (before the body is read),
// Idempotency-Key 400, body 400, then the store: consumed key 409, not owned 422, not active 422,
// otherwise 200. Each call is counted once by result.
func (c *PayoutsController) Create(rw http.ResponseWriter, r *http.Request) {
	if !validAPIKey(r, c.apiKey) {
		c.recorder.RecordPayout(contracts.PayoutResultUnauthorized)
		log.Log.HTTPInfof(r, "payout refused: invalid api key")
		contracts.ErrorResponse(rw, errs.ErrInvalidAPIKey, contracts.ErrorUnauthorized)
		return
	}
	key := r.Header.Get(contracts.HeaderIdempotencyKey)
	if !idempotencyKeyPattern.MatchString(key) {
		c.badRequest(rw, errs.ErrIdempotencyKeyRequired)
		return
	}
	var request contracts.PayoutRequest
	if err := contracts.UnmarshalRequest(r, &request); err != nil {
		c.badRequest(rw, errs.ErrInvalidRequestBody)
		return
	}
	if err := missingField(request); err != nil {
		c.badRequest(rw, err)
		return
	}

	payout, err := c.store.Payout(key, request.UserID, request.PaymentMethodID)
	switch {
	case err == nil:
		c.recorder.RecordPayout(contracts.PayoutResultOK)
		log.Log.PayoutInfof(r, key, request.UserID, "payout %s made to %s", payout.PayoutID, payout.PaymentMethodID)
		contracts.SuccessResponse(rw, payout, contracts.SuccessOK)
	case errors.Is(err, errs.ErrDuplicatePayout):
		c.recorder.RecordPayout(contracts.PayoutResultDuplicate)
		log.Log.PayoutInfof(r, key, request.UserID, "payout refused: duplicate")
		contracts.ErrorResponse(rw, errs.DuplicatePayout(key), contracts.ErrorDuplicatePayout)
	case errors.Is(err, errs.ErrPaymentMethodNotOwned):
		c.recorder.RecordPayout(contracts.PayoutResultPaymentMethodNotOwned)
		log.Log.PayoutInfof(r, key, request.UserID, "payout refused: %s not owned", request.PaymentMethodID)
		contracts.ErrorResponse(rw, errs.ErrPaymentMethodNotOwned, contracts.ErrorPaymentMethodNotOwned)
	case errors.Is(err, errs.ErrPaymentMethodInactive):
		c.recorder.RecordPayout(contracts.PayoutResultPaymentMethodInactive)
		log.Log.PayoutInfof(r, key, request.UserID, "payout refused: %s not active", request.PaymentMethodID)
		contracts.ErrorResponse(rw, errs.PaymentMethodInactive(request.PaymentMethodID),
			contracts.ErrorPaymentMethodInactive)
	default:
		// Unreachable with the real store, which returns only nil or the three sentinels above. No
		// payout metric is recorded here because the six result labels are pinned.
		log.Log.HTTPErrorf(r, "payout failed: %v", err)
		contracts.ErrorResponse(rw, errs.ErrInternalServer, contracts.ErrorInternalServer)
	}
}

// Count answers the payout count for the idempotency_key query parameter. The key is checked first.
func (c *PayoutsController) Count(rw http.ResponseWriter, r *http.Request) {
	if !validAPIKey(r, c.apiKey) {
		log.Log.HTTPInfof(r, "count refused: invalid api key")
		contracts.ErrorResponse(rw, errs.ErrInvalidAPIKey, contracts.ErrorUnauthorized)
		return
	}
	key := r.URL.Query().Get("idempotency_key")
	if key == "" {
		contracts.ErrorResponse(rw, errs.ErrIdempotencyQueryRequired, contracts.ErrorBadRequest)
		return
	}
	contracts.SuccessResponse(rw, contracts.PayoutCountResponse{IdempotencyKey: key, Count: c.store.Count(key)},
		contracts.SuccessOK)
}

func (c *PayoutsController) badRequest(rw http.ResponseWriter, err error) {
	c.recorder.RecordPayout(contracts.PayoutResultBadRequest)
	contracts.ErrorResponse(rw, err, contracts.ErrorBadRequest)
}

// missingField returns the sentinel of the first empty required field, in schema order, or nil.
func missingField(request contracts.PayoutRequest) error {
	switch {
	case request.UserID == "":
		return errs.ErrUserIDRequired
	case request.OrderID == "":
		return errs.ErrOrderIDRequired
	case request.PaymentMethodID == "":
		return errs.ErrPaymentMethodIDRequired
	}
	return nil
}
