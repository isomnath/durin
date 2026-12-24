package server

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/mockprovider/config"
	"github.com/isomnath/durin/mockprovider/dependencies"
	"github.com/isomnath/durin/mockprovider/log"
)

const canaryKey = "canary-mockprovider-key-0001"

// loadTestConfig loads the config from env, points log.Log at a buffer and returns the full
// handler (Negroni chain and router) built from the real dependencies.
func loadTestConfig(t *testing.T) (http.Handler, *bytes.Buffer) {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME":                  "mockprovider",
		"APP_VERSION":               "0.0.1",
		"APP_ENVIRONMENT":           "test",
		"APP_LOG_LEVEL":             "info",
		"APP_HEALTH_CHECK_API_PATH": "/ping",
		"APP_API_PORT":              "8080",
		"MOCKPROVIDER_API_KEY":      canaryKey,
	} {
		t.Setenv(key, value)
	}
	config.LoadBaseConfig()
	config.LoadProviderConfig()
	log.Setup()
	logs := &bytes.Buffer{}
	log.Log.SetOutput(logs)
	router := InitializeRouter(dependencies.InitializeDependencies())
	router.HandleFunc("/test/panic", func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}).Methods(http.MethodGet)
	return NewHandler(router), logs
}

func send(handler http.Handler, method, target, apiKey string, headers map[string]string, body string) (int, string) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, target, reader)
	if apiKey != "" {
		request.Header.Set("X-API-Key", apiKey)
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.String()
}

type ServerTestSuite struct {
	suite.Suite
	handler http.Handler
	logs    *bytes.Buffer
}

func (suite *ServerTestSuite) SetupTest() {
	suite.handler, suite.logs = loadTestConfig(suite.T())
}

func (suite *ServerTestSuite) TestPanicReturns500Envelope() {
	status, body := send(suite.handler, http.MethodGet, "/test/panic", "", nil, "")

	suite.Equal(http.StatusInternalServerError, status)
	suite.Equal(`{"success":false,"error":{"message":"internal server error"}}`, body)
	suite.Contains(suite.logs.String(), "recovered from panic: boom")
}

func (suite *ServerTestSuite) TestUnknownRouteIsNotFoundEnvelope() {
	status, body := send(suite.handler, http.MethodGet, "/no-such-route", "", nil, "")

	suite.Equal(http.StatusNotFound, status)
	suite.Equal(`{"success":false,"error":{"message":"route /no-such-route not found"}}`, body)
}

func (suite *ServerTestSuite) TestWrongMethodIs405Envelope() {
	status, body := send(suite.handler, http.MethodPost, "/ping", "", nil, "")
	suite.Equal(http.StatusMethodNotAllowed, status)
	suite.Equal(`{"success":false,"error":{"message":"method POST not allowed on /ping"}}`, body)

	status, body = send(suite.handler, http.MethodPut, "/payouts", canaryKey, nil, "")
	suite.Equal(http.StatusMethodNotAllowed, status)
	suite.Equal(`{"success":false,"error":{"message":"method PUT not allowed on /payouts"}}`, body)
}

func (suite *ServerTestSuite) TestPingNeedsNoKey() {
	status, body := send(suite.handler, http.MethodGet, "/ping", "", nil, "")

	suite.Equal(http.StatusOK, status)
	suite.Equal(`{"success":true,"data":{"message":"pong"}}`, body)
}

func (suite *ServerTestSuite) TestMetricsNeedNoKey() {
	status, body := send(suite.handler, http.MethodGet, "/metrics", "", nil, "")

	suite.Equal(http.StatusOK, status)
	suite.Contains(body, `durin_mockprovider_payouts_total{result="ok"} 0`)
}

func TestServerTestSuite(t *testing.T) {
	suite.Run(t, new(ServerTestSuite))
}
