package controllers

import (
	"crypto/subtle"
	"net/http"

	"github.com/isomnath/durin/mockprovider/contracts"
)

// validAPIKey compares X-API-Key with the configured key in constant time. Neither value is
// ever logged or put in an error.
func validAPIKey(r *http.Request, apiKey []byte) bool {
	presented := []byte(r.Header.Get(contracts.HeaderAPIKey))
	return len(apiKey) > 0 && subtle.ConstantTimeCompare(presented, apiKey) == 1
}
