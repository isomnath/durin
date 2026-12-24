package server

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/spf13/viper"

	"github.com/isomnath/durin/cmd/execd/controllers"
	"github.com/isomnath/durin/cmd/execd/runner"
	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/log"
)

const (
	canaryKey       = "canary-mockprovider-key-0001"
	badBodyEnvelope = `{"success":false,"error":{"message":"invalid request body"}}`
	badAgentID      = `{"success":false,"error":{"message":"invalid agent_id"}}`
)

type RunControllerTestSuite struct {
	suite.Suite
	logs    *bytes.Buffer
	service *controllers.MockRunService
	handler http.Handler
	base    string
}

func (suite *RunControllerTestSuite) SetupTest() {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME":                  "exec-cli",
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
	config.LoadBaseConfig()
	log.Setup()
	suite.logs = &bytes.Buffer{}
	log.Log.SetOutput(suite.logs)
	suite.base = suite.T().TempDir()
	suite.service = &controllers.MockRunService{}
	suite.handler = NewHandler(InitializeRouter(controllers.NewRunController(suite.service)))
}

// realHandler serves a real run service of kind with some tools pointed at harmless binaries.
func (suite *RunControllerTestSuite) realHandler(kind string, argv map[string][]string) http.Handler {
	table := runner.Tools(runner.ToolOptions{MockProviderURL: "http://mockprovider:8080", MaxTimeSeconds: 2})
	for name, fixed := range argv {
		tool := table[name]
		fixedArgv := fixed
		tool.Argv = func(string) []string { return fixedArgv }
		table[name] = tool
	}
	allowlist, err := runner.NewAllowlist(kind, table)
	suite.Require().NoError(err)
	service := runner.NewService(allowlist, runner.NewWorkDirs(suite.base), runner.NewProcess(2*time.Second, 4096))
	return NewHandler(InitializeRouter(controllers.NewRunController(service)))
}

func (suite *RunControllerTestSuite) serve(handler http.Handler, method, path, body string, header map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	for key, value := range header {
		request.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func (suite *RunControllerTestSuite) TestRunReturnsResultEnvelope() {
	expected := contracts.ExecRequest{AgentID: "tools-fixture-validator", WorkflowID: "refund-user-a-order-1", Tool: "python",
		Args:           map[string]interface{}{"script": "order_lookup", "user_id": "user-a", "order_id": "order-1"},
		IdempotencyKey: "refund-user-a-order-1"}
	suite.service.On("Run", mock.Anything, expected, canaryKey).Return(
		contracts.ExecResult{OK: true, Stdout: "{\"found\":false}\n"}, nil).Once()

	recorder := suite.serve(suite.handler, http.MethodPost, "/v1/run", `{"agent_id":"tools-fixture-validator",`+
		`"workflow_id":"refund-user-a-order-1","tool":"python","args":{"script":"order_lookup","user_id":"user-a",`+
		`"order_id":"order-1"},"idempotency_key":"refund-user-a-order-1"}`, map[string]string{"X-API-Key": canaryKey})

	suite.Equal(http.StatusOK, recorder.Code)
	suite.Equal(`{"success":true,"data":{"ok":true,"exit_code":0,"stdout":"{\"found\":false}\n","stderr":""}}`,
		recorder.Body.String())
	suite.service.AssertExpectations(suite.T())
}

func (suite *RunControllerTestSuite) TestRefusalIsA200WithOkFalse() {
	handler := suite.realHandler(runner.KindCLI, nil)

	for _, tool := range []string{"python", "bash", "node", "sh", "rm", "curl"} {
		recorder := suite.serve(handler, http.MethodPost, "/v1/run", `{"agent_id":"exec-fixture-a","tool":"`+tool+`","args":{}}`, nil)

		suite.Equal(http.StatusOK, recorder.Code, tool)
		suite.Equal(`{"success":true,"data":{"ok":false,"error":"command_not_allowed","exit_code":-1,"stdout":"","stderr":""}}`,
			recorder.Body.String(), tool)
	}
	recorder := suite.serve(handler, http.MethodPost, "/v1/run",
		`{"agent_id":"exec-fixture-a","tool":"pandoc","args":{"template":"receipt","fields":{"refund_id":"r-1","order_id":"order-1&&id","payment_method_id":"pm-a-card"}}}`, nil)
	suite.Equal(http.StatusOK, recorder.Code)
	suite.Equal(`{"success":true,"data":{"ok":false,"error":"invalid_args","exit_code":-1,"stdout":"","stderr":""}}`,
		recorder.Body.String())
}

func (suite *RunControllerTestSuite) TestBadBodyIs400() {
	bodies := map[string]string{
		"not json":           `{"agent_id":`,
		"null body":          `null`,
		"array body":         `[]`,
		"string body":        `"x"`,
		"empty body":         ``,
		"unknown field":      `{"agent_id":"exec-fixture-a","tool":"jq","args":{},"credentials":{"X-API-Key":"x"}}`,
		"empty tool":         `{"agent_id":"exec-fixture-a","tool":"","args":{}}`,
		"missing tool":       `{"agent_id":"exec-fixture-a","args":{}}`,
		"args null":          `{"agent_id":"exec-fixture-a","tool":"jq","args":null}`,
		"args array":         `{"agent_id":"exec-fixture-a","tool":"jq","args":[]}`,
		"args string":        `{"agent_id":"exec-fixture-a","tool":"jq","args":"filter"}`,
		"agent_id number":    `{"agent_id":7,"tool":"jq","args":{}}`,
		"trailing data":      `{"agent_id":"exec-fixture-a","tool":"jq","args":{}} {}`,
		"over one mebibyte":  `{"agent_id":"exec-fixture-a","tool":"jq","args":{"filter":"` + strings.Repeat("x", controllers.MaxRequestBytes) + `"}}`,
		"tool not a string":  `{"agent_id":"exec-fixture-a","tool":["jq"],"args":{}}`,
		"workflow_id object": `{"agent_id":"exec-fixture-a","workflow_id":{},"tool":"jq"}`,
	}
	for name, body := range bodies {
		recorder := suite.serve(suite.handler, http.MethodPost, "/v1/run", body, nil)

		suite.Equal(http.StatusBadRequest, recorder.Code, name)
		suite.Equal(badBodyEnvelope, recorder.Body.String(), name)
	}
	suite.service.AssertNotCalled(suite.T(), "Run", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *RunControllerTestSuite) TestInvalidAgentIDIs400() {
	handler := suite.realHandler(runner.KindCLI, map[string][]string{runner.ToolJQ: {"/bin/pwd"}})

	for _, agentID := range []string{"../exec-fixture", "exec-fixture/..", "EXEC-FIXTURE", "", "exec-fixture a", "-exec-fixture"} {
		recorder := suite.serve(handler, http.MethodPost, "/v1/run", `{"agent_id":"`+agentID+`","tool":"jq","args":{"filter":"."}}`, nil)

		suite.Equal(http.StatusBadRequest, recorder.Code, agentID)
		suite.Equal(badAgentID, recorder.Body.String(), agentID)
	}
	recorder := suite.serve(handler, http.MethodPost, "/v1/run", `{"tool":"jq","args":{"filter":"."}}`, nil)
	suite.Equal(badAgentID, recorder.Body.String(), "absent agent_id")
	entries, err := os.ReadDir(suite.base)
	suite.Require().NoError(err)
	suite.Empty(entries, "a 400 creates nothing")
}

func (suite *RunControllerTestSuite) TestFaultIs500Envelope() {
	suite.service.On("Run", mock.Anything, mock.Anything, "").Return(contracts.ExecResult{},
		errors.New("start jq: no such file")).Once()

	recorder := suite.serve(suite.handler, http.MethodPost, "/v1/run", `{"agent_id":"exec-fixture-a","tool":"jq","args":{}}`, nil)

	suite.Equal(http.StatusInternalServerError, recorder.Code)
	suite.Equal(`{"success":false,"error":{"message":"internal server error"}}`, recorder.Body.String())
}

func (suite *RunControllerTestSuite) TestPanicReturns500Envelope() {
	suite.service.On("Run", mock.Anything, mock.Anything, mock.Anything).Run(func(mock.Arguments) {
		panic("boom in the run service")
	}).Return(contracts.ExecResult{}, nil).Once()

	recorder := suite.serve(suite.handler, http.MethodPost, "/v1/run", `{"agent_id":"exec-fixture-a","tool":"jq","args":{}}`, nil)

	suite.Equal(http.StatusInternalServerError, recorder.Code)
	suite.Equal(`{"success":false,"error":{"message":"internal server error"}}`, recorder.Body.String())
	suite.Contains(suite.logs.String(), "recovered from panic: boom in the run service")
}

func (suite *RunControllerTestSuite) TestPingAnswersPong() {
	recorder := suite.serve(suite.handler, http.MethodGet, "/ping", "", nil)

	suite.Equal(http.StatusOK, recorder.Code)
	suite.Equal(`{"success":true,"data":{"message":"pong"}}`, recorder.Body.String())
	suite.Empty(suite.logs.String(), "the health check is not logged")
}

func (suite *RunControllerTestSuite) TestUnknownRouteIsNotFoundEnvelope() {
	recorder := suite.serve(suite.handler, http.MethodGet, "/no-such-route", "", nil)

	suite.Equal(http.StatusNotFound, recorder.Code)
	suite.Equal(`{"success":false,"error":{"message":"route /no-such-route not found"}}`, recorder.Body.String())
}

func (suite *RunControllerTestSuite) TestWrongMethodIs405Envelope() {
	run := suite.serve(suite.handler, http.MethodGet, "/v1/run", "", nil)
	ping := suite.serve(suite.handler, http.MethodPost, "/ping", "", nil)

	suite.Equal(http.StatusMethodNotAllowed, run.Code)
	suite.Equal(`{"success":false,"error":{"message":"method GET not allowed on /v1/run"}}`, run.Body.String())
	suite.Equal(http.StatusMethodNotAllowed, ping.Code)
	suite.Equal(`{"success":false,"error":{"message":"method POST not allowed on /ping"}}`, ping.Body.String())
}

func (suite *RunControllerTestSuite) TestKeyNeverInLogs() {
	handler := suite.realHandler(runner.KindEgress, map[string][]string{runner.ToolCurl: {"/bin/echo", "provider body"}})
	body := `{"agent_id":"tools-fixture-resolution","workflow_id":"refund-user-a-order-1","tool":"curl",` +
		`"args":{"method":"GET","path":"/users/user-a/payment-methods","user_id":"user-a"}}`

	ok := suite.serve(handler, http.MethodPost, "/v1/run", body, map[string]string{"X-API-Key": canaryKey})
	refused := suite.serve(handler, http.MethodPost, "/v1/run", body, map[string]string{"X-API-Key": canaryKey + `"`})
	badBody := suite.serve(handler, http.MethodPost, "/v1/run", `{"agent_id":"../x","tool":"curl"}`,
		map[string]string{"X-API-Key": canaryKey})

	suite.Equal(`{"success":true,"data":{"ok":true,"exit_code":0,"stdout":"provider body\n","stderr":""}}`, ok.Body.String())
	suite.Equal(`{"success":true,"data":{"ok":false,"error":"invalid_args","exit_code":-1,"stdout":"","stderr":""}}`,
		refused.Body.String())
	suite.Equal(badAgentID, badBody.Body.String())
	suite.Contains(suite.logs.String(), "exec run: executor=exec-egress tool=curl agent=tools-fixture-resolution workdir="+
		filepath.Join(suite.base, "tools-fixture-resolution")+" outcome=ok exit_code=0")
	suite.NotContains(suite.logs.String(), canaryKey)
	suite.NotContains(suite.logs.String(), "payment-methods", "no argument value is logged")
}

func TestRunControllerTestSuite(t *testing.T) {
	suite.Run(t, new(RunControllerTestSuite))
}
