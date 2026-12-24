package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/dependencies"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
)

type ServerTestSuite struct {
	suite.Suite
	logs    *bytes.Buffer
	routers *Routers
}

func (suite *ServerTestSuite) SetupTest() {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME":                  "durin",
		"APP_VERSION":               "0.0.1",
		"APP_ENVIRONMENT":           "test",
		"APP_LOG_LEVEL":             "info",
		"APP_HEALTH_CHECK_API_PATH": "/ping",
		"APP_API_PORT":              "8080",
		"APP_GATEWAY_PORT":          "8081",
		"APP_METRICS_PORT":          "9090",
	} {
		suite.T().Setenv(key, value)
	}
	secretsFile := filepath.Join(suite.T().TempDir(), "secrets.yaml")
	suite.Require().NoError(os.WriteFile(secretsFile, []byte("MOCKPROVIDER_API_KEY: \"dummy-mockprovider-key\"\n"), 0o600))
	for key, value := range map[string]string{
		"GATEWAY_POLICY_FILE":                   filepath.Join("..", "policy", "policy.yaml"),
		"GATEWAY_SECRETS_FILE":                  secretsFile,
		"GATEWAY_TOKEN_AUDIENCE":                "durin-gateway",
		"GATEWAY_AGENT_NAMESPACE":               "durin-agents",
		"GATEWAY_KUBERNETES_URL":                "https://127.0.0.1:1",
		"GATEWAY_TOKENREVIEW_TIMEOUT_MS":        "500",
		"GATEWAY_MODEL_RESERVE_TOKENS":          "1024",
		"GATEWAY_AUDIT_RING_SIZE":               "1000",
		"GATEWAY_MOCKPROVIDER_URL":              "http://127.0.0.1:1",
		"GATEWAY_UPSTREAM_TIMEOUT_MS":           "500",
		"GATEWAY_EXEC_SCRIPTS_URL":              "http://127.0.0.1:1",
		"GATEWAY_EXEC_CLI_URL":                  "http://127.0.0.1:1",
		"GATEWAY_EXEC_EGRESS_URL":               "http://127.0.0.1:1",
		"GATEWAY_EXEC_TIMEOUT_MS":               "500",
		"MODELROUTER_MODE":                      "fake",
		"MODELROUTER_PRIMARY":                   "lmstudio",
		"MODELROUTER_SECONDARY":                 "anthropic",
		"MODELROUTER_PRIMARY_TOKENS_PER_MINUTE": "20000",
		"MODELROUTER_TIMEOUT_MS":                "60000",
		"MODELROUTER_FAKE_SCRIPTS_DIR":          suite.T().TempDir(),
		"MODELROUTER_ANTHROPIC_URL":             "https://api.anthropic.com",
		"MODELROUTER_ANTHROPIC_MODEL_LARGE":     "claude-sonnet-5-5",
		"MODELROUTER_ANTHROPIC_MODEL_SMALL":     "claude-haiku-5-5",
		"MODELROUTER_ANTHROPIC_PRICE_LARGE_IN":  "2",
		"MODELROUTER_ANTHROPIC_PRICE_LARGE_OUT": "10",
		"MODELROUTER_ANTHROPIC_PRICE_SMALL_IN":  "0.10",
		"MODELROUTER_ANTHROPIC_PRICE_SMALL_OUT": "0.50",
		"MODELROUTER_LMSTUDIO_URL":              "http://127.0.0.1:1/v1",
		"MODELROUTER_LMSTUDIO_MODEL":            "qwen/qwen3-30b-a3b-2507",
		"TEMPORAL_ADDRESS":                      "127.0.0.1:1",
		"TEMPORAL_NAMESPACE":                    "durin",
		"TEMPORAL_TASK_QUEUE":                   "durin-refunds",
		"TEMPORAL_SPAWN_TIMEOUT_MS":             "900000",
		"ORCHESTRATION_AGENT_GATEWAY_URL":       "http://127.0.0.1:1",
		"ORCHESTRATION_AGENT_IMAGE_TAG":         "dev",
	} {
		suite.T().Setenv(key, value)
	}
	config.LoadBaseConfig()
	config.LoadGatewayConfig()
	config.LoadModelRouterConfig()
	config.LoadOrchestrationConfig()
	log.Setup()
	suite.logs = &bytes.Buffer{}
	log.Log.SetOutput(suite.logs)
	suite.routers = InitializeRouter(dependencies.InitializeDependencies())
}

func (suite *ServerTestSuite) TearDownTest() {
	viper.Reset()
}

func (suite *ServerTestSuite) serve(router *mux.Router, method, path string) *httptest.ResponseRecorder {
	rw := httptest.NewRecorder()
	r := httptest.NewRequest(method, path, nil)
	newHandler("test", router, nil).ServeHTTP(rw, r)
	return rw
}

func (suite *ServerTestSuite) allRouters() map[string]*mux.Router {
	return map[string]*mux.Router{
		"api":     suite.routers.API,
		"gateway": suite.routers.Gateway,
		"metrics": suite.routers.Metrics,
	}
}

func (suite *ServerTestSuite) TestPanickingHandlerReturnsInternalServerErrorEnvelope() {
	router := newBaseRouter()
	router.HandleFunc("/v1/panic", func(http.ResponseWriter, *http.Request) {
		panic("secret detail that must not reach the client")
	}).Methods(http.MethodGet)

	rw := suite.serve(router, http.MethodGet, "/v1/panic")

	suite.Equal(http.StatusInternalServerError, rw.Code)
	suite.Equal("application/json", rw.Header().Get("Content-Type"))
	suite.Equal(`{"success":false,"error":{"message":"internal server error"}}`, rw.Body.String())
	suite.Contains(suite.logs.String(), "recovered from panic")
}

func (suite *ServerTestSuite) TestUnknownRouteReturnsNotFoundEnvelopeOnEveryListener() {
	for name, router := range suite.allRouters() {
		rw := suite.serve(router, http.MethodGet, "/v1/does-not-exist")

		suite.Equal(http.StatusNotFound, rw.Code, name)
		suite.Equal(`{"success":false,"error":{"message":"route /v1/does-not-exist not found"}}`, rw.Body.String(), name)
	}
}

func (suite *ServerTestSuite) TestPingReturnsSuccessEnvelopeOnEveryListener() {
	for name, router := range suite.allRouters() {
		rw := suite.serve(router, http.MethodGet, "/ping")

		suite.Equal(http.StatusOK, rw.Code, name)
		suite.Equal(`{"success":true,"data":{"message":"pong"}}`, rw.Body.String(), name)
	}
}

func (suite *ServerTestSuite) TestWrongMethodOnPingReturnsMethodNotAllowedEnvelopeOnEveryListener() {
	for name, router := range suite.allRouters() {
		rw := suite.serve(router, http.MethodPost, "/ping")

		suite.Equal(http.StatusMethodNotAllowed, rw.Code, name)
		suite.Equal("application/json", rw.Header().Get("Content-Type"), name)
		suite.Equal(`{"success":false,"error":{"message":"method POST not allowed on /ping"}}`, rw.Body.String(), name)
	}
}

func (suite *ServerTestSuite) TestWrongMethodOnMetricsReturnsMethodNotAllowedEnvelope() {
	rw := suite.serve(suite.routers.Metrics, http.MethodPost, "/metrics")

	suite.Equal(http.StatusMethodNotAllowed, rw.Code)
	suite.Equal("application/json", rw.Header().Get("Content-Type"))
	suite.Equal(`{"success":false,"error":{"message":"method POST not allowed on /metrics"}}`, rw.Body.String())
}

func (suite *ServerTestSuite) TestMetricsListenerServesPrometheusGoMetrics() {
	rw := suite.serve(suite.routers.Metrics, http.MethodGet, "/metrics")

	suite.Equal(http.StatusOK, rw.Code)
	suite.Contains(rw.Body.String(), "go_goroutines")
}

func (suite *ServerTestSuite) TestMetricsPathIsNotFoundOnAPIAndGatewayListeners() {
	for _, router := range []*mux.Router{suite.routers.API, suite.routers.Gateway} {
		rw := suite.serve(router, http.MethodGet, "/metrics")

		suite.Equal(http.StatusNotFound, rw.Code)
	}
}

func (suite *ServerTestSuite) TestStatLoggerSkipsHealthCheckButLogsOtherRequests() {
	suite.serve(suite.routers.API, http.MethodGet, "/ping")
	suite.Empty(suite.logs.String())

	suite.serve(suite.routers.API, http.MethodGet, "/v1/other")
	lines := strings.Split(strings.TrimSpace(suite.logs.String()), "\n")
	suite.Len(lines, 1)
	suite.Contains(lines[0], `"context":"http.request"`)
	suite.Contains(lines[0], `"path":"/v1/other"`)
	suite.Contains(lines[0], `"status":404`)
}

func (suite *ServerTestSuite) TestGatewayRouteWithoutTokenReturnsAuditedDenyThroughChain() {
	rw := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/v1/tools/payout/call", strings.NewReader("{}"))
	newHandler("gateway", suite.routers.Gateway, nil).ServeHTTP(rw, r)

	suite.Equal(http.StatusUnauthorized, rw.Code)
	suite.Regexp(`^\{"success":false,"error":\{"message":"agent not authenticated"\},"reason":"unauthenticated","audit_id":"aud-[0-9a-f]{32}"\}$`,
		rw.Body.String())
}

func (suite *ServerTestSuite) TestWrongMethodOnGatewayV1RouteReturnsMethodNotAllowedThroughChain() {
	rw := suite.serve(suite.routers.Gateway, http.MethodGet, "/v1/model/complete")

	suite.Equal(http.StatusMethodNotAllowed, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"method GET not allowed on /v1/model/complete"}}`, rw.Body.String())
}

func (suite *ServerTestSuite) TestAuditRouteReturnsRingLines() {
	for _, path := range []string{"/v1/tools/payout/call", "/v1/model/complete"} {
		rw := httptest.NewRecorder()
		newHandler("gateway", suite.routers.Gateway, nil).ServeHTTP(rw, httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}")))
		suite.Equal(http.StatusUnauthorized, rw.Code)
	}

	rw := suite.serve(suite.routers.Metrics, http.MethodGet, "/audit")

	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal("application/json", rw.Header().Get("Content-Type"))
	suite.Regexp(`^\{"success":true,"data":\{"lines":\[`+
		`\{"ts":"[^"]+","audit_id":"aud-[0-9a-f]{32}","workflow_id":"unknown","agent_id":"unknown","role":"unknown",`+
		`"tenant":"unknown","user":"unknown","kind":"tool","target":"payout","decision":"deny","reason":"unauthenticated",`+
		`"tokens_in":0,"tokens_out":0\},`+
		`\{"ts":"[^"]+","audit_id":"aud-[0-9a-f]{32}","workflow_id":"unknown","agent_id":"unknown","role":"unknown",`+
		`"tenant":"unknown","user":"unknown","kind":"model","target":"unknown","decision":"deny","reason":"unauthenticated",`+
		`"tokens_in":0,"tokens_out":0\}\]\}\}$`, rw.Body.String())
	suite.Equal(`{"success":true,"data":{"lines":[]}}`,
		suite.serve(suite.routers.Metrics, http.MethodGet, "/audit?agent_id=gateway-fixture-cap").Body.String())
	suite.Equal(rw.Body.String(), suite.serve(suite.routers.Metrics, http.MethodGet, "/audit?agent_id=").Body.String())
}

func (suite *ServerTestSuite) TestAuditRouteReturnsEmptyArrayWhenRingEmpty() {
	rw := suite.serve(suite.routers.Metrics, http.MethodGet, "/audit")

	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal(`{"success":true,"data":{"lines":[]}}`, rw.Body.String())
	wrong := suite.serve(suite.routers.Metrics, http.MethodPost, "/audit")
	suite.Equal(http.StatusMethodNotAllowed, wrong.Code)
	suite.Equal(`{"success":false,"error":{"message":"method POST not allowed on /audit"}}`, wrong.Body.String())
}

func (suite *ServerTestSuite) TestMetricsRouteServesObsRegistry() {
	rw := httptest.NewRecorder()
	newHandler("gateway", suite.routers.Gateway, nil).ServeHTTP(rw,
		httptest.NewRequest(http.MethodPost, "/v1/tools/python/call", strings.NewReader("{}")))

	metrics := suite.serve(suite.routers.Metrics, http.MethodGet, "/metrics")

	suite.Equal(http.StatusOK, metrics.Code)
	suite.Contains(metrics.Body.String(), "go_goroutines")
	suite.Contains(metrics.Body.String(), `durin_gateway_decisions_total{decision="deny",role="unknown",tool="python"} 1`)
}

func (suite *ServerTestSuite) TestRefundRoutesAreOnTheAPIListenerOnly() {
	rw := suite.serve(suite.routers.API, http.MethodGet, "/refunds/refund-user-a-order-12345678901")
	suite.Equal(http.StatusNotFound, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"refund refund-user-a-order-12345678901 not found"}}`, rw.Body.String())

	rw = suite.serve(suite.routers.API, http.MethodPut, "/refunds")
	suite.Equal(http.StatusMethodNotAllowed, rw.Code)

	for _, router := range []*mux.Router{suite.routers.Gateway, suite.routers.Metrics} {
		rw := suite.serve(router, http.MethodPost, "/refunds")
		suite.Equal(http.StatusNotFound, rw.Code)
		suite.Equal(`{"success":false,"error":{"message":"route /refunds not found"}}`, rw.Body.String())
	}
}

func (suite *ServerTestSuite) TestSubmitAnswersUnavailableWithTemporalDown() {
	rw := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/refunds",
		strings.NewReader(`{"user_id":"user-a","order_id":"order-1","ticket_text":"Please refund."}`))
	newHandler("api", suite.routers.API, nil).ServeHTTP(rw, r)

	suite.Equal(http.StatusServiceUnavailable, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"workflow service unavailable"}}`, rw.Body.String())
}

func TestServerTestSuite(t *testing.T) {
	suite.Run(t, new(ServerTestSuite))
}

// recordedRequest is one ObserveHTTPRequest call.
type recordedRequest struct {
	listener, route, method string
	code                    int
}

// requestLog is a hand-written requestRecorder that keeps every call.
type requestLog struct {
	requests []recordedRequest
}

func (l *requestLog) ObserveHTTPRequest(listener, route, method string, code int, _ time.Duration) {
	l.requests = append(l.requests, recordedRequest{listener, route, method, code})
}

func (suite *ServerTestSuite) TestRequestMetricsUseTheRouteTemplateAndSkipThePing() {
	recorded := &requestLog{}
	handler := newHandler("api", suite.routers.API, recorded)
	for _, target := range []struct{ method, path string }{
		{http.MethodGet, "/refunds/refund-user-a-order-1"},
		{http.MethodGet, "/refunds/refund-user-b-order-3"},
		{http.MethodGet, "/no-such-route"},
		{http.MethodDelete, "/refunds/refund-user-a-order-1"},
		{http.MethodGet, "/ping"},
	} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(target.method, target.path, nil))
	}

	suite.Require().Len(recorded.requests, 4, "the health check is not recorded")
	suite.Equal("api", recorded.requests[0].listener)
	suite.Equal("/refunds/{id}", recorded.requests[0].route)
	suite.Equal("/refunds/{id}", recorded.requests[1].route, "the refund ID never becomes a label")
	suite.Equal(recordedRequest{"api", obs.RouteUnmatched, http.MethodGet, http.StatusNotFound}, recorded.requests[2])
	suite.Equal(recordedRequest{"api", obs.RouteUnmatched, http.MethodDelete, http.StatusMethodNotAllowed}, recorded.requests[3])
}

func (suite *ServerTestSuite) TestInitializeRouterRecordsRequestsOnTheMetricsRegistry() {
	suite.NotNil(suite.routers.Requests)
}
