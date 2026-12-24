package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/gorilla/mux"
	"github.com/urfave/negroni/v3"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
)

const (
	shutdownTimeout   = 10 * time.Second
	readHeaderTimeout = 10 * time.Second
	internalErrorMsg  = "internal server error"
)

// recoverFromPanic turns a handler panic into the 500 ERROR_INTERNAL_SERVER envelope.
// The panic value is logged, never returned to the client.
func recoverFromPanic() negroni.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
		defer func() {
			if err := recover(); err != nil {
				log.Log.HTTPErrorf(r, "recovered from panic: %v; stack: %s", err, debug.Stack())
				if nrw, ok := rw.(negroni.ResponseWriter); ok && nrw.Written() {
					return
				}
				contracts.ErrorResponse(rw, errors.New(internalErrorMsg), contracts.ErrorInternalServer)
			}
		}()
		next(rw, r)
	}
}

// httpStatLogger logs every request except the health check.
func httpStatLogger() negroni.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
		startTime := time.Now()
		next(rw, r)

		response := rw.(negroni.ResponseWriter)
		if r.URL.Path != config.GetAppHealthCheckAPIPath() {
			log.Log.HTTPStatInfo(r, startTime, time.Now(), response.Status())
		}
	}
}

// requestRecorder records one finished HTTP request. obs.Metrics implements it.
type requestRecorder interface {
	ObserveHTTPRequest(listener, route, method string, code int, duration time.Duration)
}

// httpMetrics records every request of one listener: its count by route template, method and status
// code, and its duration. The route is the matched route's path template, so a path value such as a
// refund ID never becomes a label. A request no route matches is recorded as obs.RouteUnmatched.
// The health check is not recorded. A nil recorder records nothing.
func httpMetrics(name string, router *mux.Router, recorder requestRecorder) negroni.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
		if recorder == nil || r.URL.Path == config.GetAppHealthCheckAPIPath() {
			next(rw, r)
			return
		}
		startTime := time.Now()
		next(rw, r)
		response := rw.(negroni.ResponseWriter)
		recorder.ObserveHTTPRequest(name, routeTemplate(router, r), r.Method, response.Status(), time.Since(startTime))
	}
}

// routeTemplate returns the path template of the route that serves r, or obs.RouteUnmatched.
func routeTemplate(router *mux.Router, r *http.Request) string {
	var match mux.RouteMatch
	if !router.Match(r, &match) || match.Route == nil {
		return obs.RouteUnmatched
	}
	template, err := match.Route.GetPathTemplate()
	if err != nil || template == "" {
		return obs.RouteUnmatched
	}
	return template
}

// newHandler is the Negroni chain every listener uses: stat logger, request metrics, panic recovery,
// router.
func newHandler(name string, router *mux.Router, recorder requestRecorder) http.Handler {
	n := negroni.New()
	n.Use(httpStatLogger())
	n.Use(httpMetrics(name, router, recorder))
	n.Use(recoverFromPanic())
	n.UseHandlerFunc(router.ServeHTTP)
	return n
}

type listener struct {
	name   string
	server *http.Server
}

func newListener(name string, port int, router *mux.Router, recorder requestRecorder) listener {
	return listener{
		name: name,
		server: &http.Server{
			Addr:              ":" + strconv.Itoa(port),
			Handler:           newHandler(name, router, recorder),
			ReadHeaderTimeout: readHeaderTimeout,
		},
	}
}

func listenAndServe(l listener) {
	log.Log.Infof("starting %s %s listener on %s", config.GetAppName(), l.name, l.server.Addr)
	if err := l.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Log.Fatalf("failed to start %s listener on %s: %v", l.name, l.server.Addr, err)
	}
}

// waitForShutdown blocks until SIGINT or SIGTERM, then shuts every listener down gracefully.
func waitForShutdown(listeners []listener) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	received := <-sig
	log.Log.Infof("received %s, shutting down %s", received, config.GetAppName())

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, l := range listeners {
		// Finish in-flight requests on each listener before returning.
		if err := l.server.Shutdown(ctx); err != nil {
			log.Log.Errorf("%s listener shutdown error: %v", l.name, err)
		}
	}
	log.Log.Infof("%s shut down cleanly", config.GetAppName())
}

// StartServer starts the API, gateway and metrics listeners and blocks until shutdown.
func StartServer(routers *Routers) {
	listeners := []listener{
		newListener("api", config.GetAppAPIPort(), routers.API, routers.Requests),
		newListener("gateway", config.GetAppGatewayPort(), routers.Gateway, routers.Requests),
		newListener("metrics", config.GetAppMetricsPort(), routers.Metrics, routers.Requests),
	}
	for _, l := range listeners {
		go listenAndServe(l)
	}
	waitForShutdown(listeners)
}
