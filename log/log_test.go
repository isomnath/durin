package log

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
)

type LogTestSuite struct {
	suite.Suite
	out *bytes.Buffer
}

func (suite *LogTestSuite) SetupTest() {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME":                  "durin",
		"APP_VERSION":               "0.0.1",
		"APP_ENVIRONMENT":           "test",
		"APP_LOG_LEVEL":             "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping",
		"APP_API_PORT":              "8080",
		"APP_GATEWAY_PORT":          "8081",
		"APP_METRICS_PORT":          "9090",
	} {
		suite.T().Setenv(key, value)
	}
	config.LoadBaseConfig()
	Setup()
	suite.out = &bytes.Buffer{}
	Log.SetOutput(suite.out)
}

func (suite *LogTestSuite) TearDownTest() {
	viper.Reset()
}

func (suite *LogTestSuite) lastEntry() map[string]interface{} {
	lines := strings.Split(strings.TrimSpace(suite.out.String()), "\n")
	entry := map[string]interface{}{}
	suite.Require().NoError(json.Unmarshal([]byte(lines[len(lines)-1]), &entry))
	return entry
}

func (suite *LogTestSuite) TestSetupUsesConfiguredLevel() {
	suite.Equal("debug", Log.GetLevel().String())
}

func (suite *LogTestSuite) TestInfofCarriesBaseFieldsContextAndCaller() {
	Log.Infof("hello %s", "durin")

	entry := suite.lastEntry()
	suite.Equal("hello durin", entry["msg"])
	suite.Equal(map[string]interface{}{"name": "durin", "version": "0.0.1", "environment": "test"}, entry["application"])
	suite.Equal(ContextNA, entry["context"])
	suite.Contains(entry["file"], "log_test.go:")
	suite.Equal("TestInfofCarriesBaseFieldsContextAndCaller", entry["function"])
}

func (suite *LogTestSuite) TestForAddsAreaContextAndNonEmptyIDs() {
	Log.For(ContextGateway, IDs{RequestID: "req-1", WorkflowID: "refund-user-a-order-1", AgentID: "agent-1", User: "user-a"}).Info("decision")

	entry := suite.lastEntry()
	suite.Equal(ContextGateway, entry["context"])
	suite.Equal("req-1", entry["request_id"])
	suite.Equal("refund-user-a-order-1", entry["workflow_id"])
	suite.Equal("agent-1", entry["agent_id"])
	suite.Equal("user-a", entry["user"])
	suite.NotContains(entry, "tenant")
}

func (suite *LogTestSuite) TestHTTPStatInfoLogsRequestAndResponse() {
	r := httptest.NewRequest(http.MethodGet, "/v1/x", nil)
	start := time.Now()

	Log.HTTPStatInfo(r, start, start.Add(5*time.Millisecond), http.StatusOK)

	entry := suite.lastEntry()
	suite.Equal(ContextHTTPRequest, entry["context"])
	suite.Equal("/v1/x", entry["request"].(map[string]interface{})["path"])
	suite.Equal(float64(http.StatusOK), entry["response"].(map[string]interface{})["status"])
	suite.Equal("5 ms", entry["response"].(map[string]interface{})["latency"])
}

func (suite *LogTestSuite) TestHTTPErrorfLogsAtErrorLevelWithRequest() {
	r := httptest.NewRequest(http.MethodPost, "/v1/y", nil)

	Log.HTTPErrorf(r, "bad %d", 1)

	entry := suite.lastEntry()
	suite.Equal("error", entry["level"])
	suite.Equal("bad 1", entry["msg"])
	suite.Equal("/v1/y", entry["request"].(map[string]interface{})["path"])
}

func TestLogTestSuite(t *testing.T) {
	suite.Run(t, new(LogTestSuite))
}
