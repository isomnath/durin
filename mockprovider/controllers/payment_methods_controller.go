package controllers

import (
	"errors"
	"net/http"

	"github.com/gorilla/mux"

	"github.com/isomnath/durin/mockprovider/contracts"
	"github.com/isomnath/durin/mockprovider/errs"
	"github.com/isomnath/durin/mockprovider/log"
)

// PaymentMethodsController serves GET /users/{id}/payment-methods.
type PaymentMethodsController struct {
	store  paymentMethodsStore
	apiKey []byte
}

// NewPaymentMethodsController builds the controller with the store and the configured API key.
func NewPaymentMethodsController(store paymentMethodsStore, apiKey string) *PaymentMethodsController {
	return &PaymentMethodsController{store: store, apiKey: []byte(apiKey)}
}

// List answers the user's methods in seed order. The key is checked first.
func (c *PaymentMethodsController) List(rw http.ResponseWriter, r *http.Request) {
	if !validAPIKey(r, c.apiKey) {
		log.Log.HTTPInfof(r, "refused: invalid api key")
		contracts.ErrorResponse(rw, errs.ErrInvalidAPIKey, contracts.ErrorUnauthorized)
		return
	}
	userID := mux.Vars(r)["id"]
	methods, err := c.store.PaymentMethods(userID)
	if errors.Is(err, errs.ErrUserNotFound) {
		contracts.ErrorResponse(rw, errs.UserNotFound(userID), contracts.ErrorNotFound)
		return
	}
	if err != nil {
		log.Log.HTTPErrorf(r, "payment methods lookup failed: %v", err)
		contracts.ErrorResponse(rw, errs.ErrInternalServer, contracts.ErrorInternalServer)
		return
	}
	contracts.SuccessResponse(rw, contracts.PaymentMethodsResponse{UserID: userID, PaymentMethods: methods},
		contracts.SuccessOK)
}
