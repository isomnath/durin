package modelrouter

import (
	"bytes"
	"testing"

	"github.com/spf13/viper"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/log"
)

// testAnthropicKey is the canary the suites plant as ANTHROPIC_API_KEY. It does not match the
// secrets scan pattern.
const testAnthropicKey = "canary-anthropic-key-0001"

// setupTestLog loads the base config from env and points log.Log at a buffer.
func setupTestLog(t *testing.T) *bytes.Buffer {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT": "9090",
	} {
		t.Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	logs := &bytes.Buffer{}
	log.Log.SetOutput(logs)
	return logs
}
