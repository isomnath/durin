// Package server is execd's HTTP layer: the gorilla/mux router, the Negroni chain and the one
// listener on APP_API_PORT, as in durin's server/.
package server

import (
	"fmt"
	"net/http"

	"github.com/gorilla/mux"

	"github.com/isomnath/durin/cmd/execd/controllers"
	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
)

// RunPath is the run route of api/execd-api.yaml.
const RunPath = "/v1/run"

// InitializeRouter builds the execd router: /ping, POST /v1/run, and the not-found and
// method-not-allowed envelopes.
func InitializeRouter(run *controllers.RunController) *mux.Router {
	router := mux.NewRouter()
	router.HandleFunc(config.GetAppHealthCheckAPIPath(), Ping).Methods(http.MethodGet)
	router.HandleFunc(RunPath, run.Run).Methods(http.MethodPost)
	router.NotFoundHandler = http.HandlerFunc(RouteNotFoundHandler)
	router.MethodNotAllowedHandler = http.HandlerFunc(MethodNotAllowedHandler)
	return router
}

// Ping is the health check.
func Ping(rw http.ResponseWriter, _ *http.Request) {
	contracts.SuccessResponse(rw, contracts.PingResponse{Message: "pong"}, contracts.SuccessOK)
}

// RouteNotFoundHandler answers every unregistered path with the not-found envelope.
func RouteNotFoundHandler(rw http.ResponseWriter, r *http.Request) {
	contracts.ErrorResponse(rw, fmt.Errorf("route %s not found", r.URL.Path), contracts.ErrorNotFound)
}

// MethodNotAllowedHandler answers a registered path called with another method.
func MethodNotAllowedHandler(rw http.ResponseWriter, r *http.Request) {
	contracts.ErrorResponse(rw, fmt.Errorf("method %s not allowed on %s", r.Method, r.URL.Path),
		contracts.ErrorMethodNotAllowed)
}
