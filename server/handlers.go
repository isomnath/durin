package server

import (
	"fmt"
	"net/http"

	"github.com/isomnath/durin/contracts"
)

// Ping is the health check on every listener. It lives in server/, not in controllers/, because
// every listener needs it.
func Ping(rw http.ResponseWriter, _ *http.Request) {
	contracts.SuccessResponse(rw, contracts.PingResponse{Message: "pong"}, contracts.SuccessOK)
}

// RouteNotFoundHandler answers every unregistered path with the not-found envelope.
func RouteNotFoundHandler(rw http.ResponseWriter, r *http.Request) {
	contracts.ErrorResponse(rw, fmt.Errorf("route %s not found", r.URL.Path), contracts.ErrorNotFound)
}

// MethodNotAllowedHandler answers a registered path called with an unregistered method
// with the method-not-allowed envelope.
func MethodNotAllowedHandler(rw http.ResponseWriter, r *http.Request) {
	contracts.ErrorResponse(rw, fmt.Errorf("method %s not allowed on %s", r.Method, r.URL.Path), contracts.ErrorMethodNotAllowed)
}
