package server

import (
	"net/http"

	"github.com/gorilla/mux"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/controllers"
	"github.com/isomnath/durin/dependencies"
)

// Routers holds one mux router per listener.
type Routers struct {
	API     *mux.Router // :8080 refund API
	Gateway *mux.Router // :8081 gateway, agents only
	Metrics *mux.Router // :9090 /metrics and /audit
	// Requests records every request of the three listeners. Nil records nothing.
	Requests requestRecorder
}

// InitializeRouter builds the three routers. Each one has /ping and the not-found and
// method-not-allowed envelopes.
func InitializeRouter(dep *dependencies.Dependencies) *Routers {
	return &Routers{
		API:      APIRouter(dep.Controllers.Refund),
		Gateway:  GatewayRouter(dep.Controllers.Gateway),
		Metrics:  MetricsRouter(dep.Metrics.Handler(), dep.Controllers.Audit),
		Requests: dep.Metrics,
	}
}

// APIRouter is the :8080 router with the two refund routes (api/refund-api.yaml). The controller suite
// drives this same router.
func APIRouter(ctrl *controllers.RefundController) *mux.Router {
	router := newBaseRouter()
	router.HandleFunc("/refunds", ctrl.Submit).Methods(http.MethodPost)
	router.HandleFunc("/refunds/{id}", ctrl.Status).Methods(http.MethodGet)
	return router
}

// GatewayRouter is the :8081 router with the five agent routes (api/gateway-api.yaml). A wrong method on
// any of them answers through MethodNotAllowedHandler, before authentication and without an audit line.
// The controller suite drives this same router.
func GatewayRouter(ctrl *controllers.GatewayController) *mux.Router {
	router := newBaseRouter()
	router.HandleFunc("/v1/model/complete", ctrl.CompleteModel).Methods(http.MethodPost)
	router.HandleFunc("/v1/tools/{tool}/call", ctrl.CallTool).Methods(http.MethodPost)
	router.HandleFunc("/v1/agents/spawn", ctrl.Spawn).Methods(http.MethodPost)
	router.HandleFunc("/v1/agents/self/state", ctrl.SelfState).Methods(http.MethodGet)
	router.HandleFunc("/v1/agents/self/steps", ctrl.RecordStep).Methods(http.MethodPost)
	return router
}

// MetricsRouter is the :9090 router: /metrics on the obs registry (it keeps the go_ series) and
// GET /audit with the gateway audit ring (api/ops-api.yaml).
func MetricsRouter(metrics http.Handler, audit *controllers.GatewayAuditController) *mux.Router {
	router := newBaseRouter()
	router.Handle("/metrics", metrics).Methods(http.MethodGet)
	router.HandleFunc("/audit", audit.List).Methods(http.MethodGet)
	return router
}

func newBaseRouter() *mux.Router {
	router := mux.NewRouter()
	router.HandleFunc(config.GetAppHealthCheckAPIPath(), Ping).Methods(http.MethodGet)
	router.NotFoundHandler = http.HandlerFunc(RouteNotFoundHandler)
	router.MethodNotAllowedHandler = http.HandlerFunc(MethodNotAllowedHandler)
	return router
}
