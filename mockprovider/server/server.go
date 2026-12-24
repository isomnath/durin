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

	"github.com/isomnath/durin/mockprovider/config"
	"github.com/isomnath/durin/mockprovider/contracts"
	"github.com/isomnath/durin/mockprovider/log"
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
				log.Log.HTTPErrorf(r, "recovered from panic: %v, stack: %s", err, debug.Stack())
				if nrw, ok := rw.(negroni.ResponseWriter); ok && nrw.Written() {
					return
				}
				contracts.ErrorResponse(rw, errors.New(internalErrorMsg), contracts.ErrorInternalServer)
			}
		}()
		next(rw, r)
	}
}

// httpStatLogger logs every request except the health check. It logs no header.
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

// NewHandler is the Negroni chain: stat logger, panic recovery, router.
func NewHandler(router *mux.Router) http.Handler {
	n := negroni.New()
	n.Use(httpStatLogger())
	n.Use(recoverFromPanic())
	n.UseHandlerFunc(router.ServeHTTP)
	return n
}

// StartServer serves the router on APP_API_PORT and blocks until SIGINT or SIGTERM, then shuts
// down gracefully.
func StartServer(router *mux.Router) {
	server := &http.Server{
		Addr:              ":" + strconv.Itoa(config.GetAppAPIPort()),
		Handler:           NewHandler(router),
		ReadHeaderTimeout: readHeaderTimeout,
	}
	go func() {
		log.Log.Infof("starting %s on %s", config.GetAppName(), server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Log.Fatalf("failed to start %s on %s: %v", config.GetAppName(), server.Addr, err)
		}
	}()
	waitForShutdown(server)
}

func waitForShutdown(server *http.Server) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	received := <-sig
	log.Log.Infof("received %s, shutting down %s", received, config.GetAppName())

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Log.Errorf("shutdown error: %v", err)
	}
	log.Log.Infof("%s shut down cleanly", config.GetAppName())
}
