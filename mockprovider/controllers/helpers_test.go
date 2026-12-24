package controllers_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"

	"github.com/isomnath/durin/mockprovider/config"
	"github.com/isomnath/durin/mockprovider/log"
)

const (
	canaryKey = "canary-mockprovider-key-0001"
	wrongKey  = "canary-mockprovider-wrong-0002"
)

// loadTestConfig loads the base config from env and points log.Log at a buffer it returns.
func loadTestConfig(t *testing.T) *bytes.Buffer {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME":                  "mockprovider",
		"APP_VERSION":               "0.0.1",
		"APP_ENVIRONMENT":           "test",
		"APP_LOG_LEVEL":             "debug",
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
	return logs
}

// serve sends one request through handler and returns the status and the body.
func serve(handler http.Handler, method, target, apiKey string, headers map[string]string, body io.Reader) (int, string) {
	request := httptest.NewRequest(method, target, body)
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

// unreadableBody records whether anything read it.
type unreadableBody struct {
	read bool
}

func (b *unreadableBody) Read(_ []byte) (int, error) {
	b.read = true
	return 0, io.ErrUnexpectedEOF
}
