package server

import (
	"net/http"

	"github.com/gorilla/mux"

	"github.com/isomnath/durin/mockprovider/config"
	"github.com/isomnath/durin/mockprovider/controllers"
	"github.com/isomnath/durin/mockprovider/dependencies"
)

// InitializeRouter builds the one router of the provider.
func InitializeRouter(dep *dependencies.Dependencies) *mux.Router {
	return ProviderRouter(dep.Controllers.PaymentMethods, dep.Controllers.Payouts, dep.Metrics)
}

// ProviderRouter registers the routes of api/mockprovider-api.yaml plus /metrics. /ping and /metrics
// take no key (VictoriaMetrics cannot send one). Every other route checks X-API-Key in its
// controller first. The controller suites drive this same router.
func ProviderRouter(paymentMethods *controllers.PaymentMethodsController, payouts *controllers.PayoutsController,
	metrics http.Handler) *mux.Router {
	router := mux.NewRouter()
	router.HandleFunc(config.GetAppHealthCheckAPIPath(), Ping).Methods(http.MethodGet)
	router.Handle("/metrics", metrics).Methods(http.MethodGet)
	router.HandleFunc("/users/{id}/payment-methods", paymentMethods.List).Methods(http.MethodGet)
	router.HandleFunc("/payouts", payouts.Create).Methods(http.MethodPost)
	router.HandleFunc("/payouts", payouts.Count).Methods(http.MethodGet)
	router.NotFoundHandler = http.HandlerFunc(RouteNotFoundHandler)
	router.MethodNotAllowedHandler = http.HandlerFunc(MethodNotAllowedHandler)
	return router
}
