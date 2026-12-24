package contracts

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/log"
)

type errReader struct{}

func (errReader) Read([]byte) (int, error) {
	return 0, errors.New("read failure")
}

type BaseContractTestSuite struct {
	suite.Suite
}

func (suite *BaseContractTestSuite) SetupTest() {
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
	config.LoadBaseConfig()
	log.Setup()
	log.Log.SetOutput(io.Discard)
}

func (suite *BaseContractTestSuite) TearDownTest() {
	viper.Reset()
}

func (suite *BaseContractTestSuite) TestSuccessResponseWritesSuccessEnvelopeWithMappedStatus() {
	rw := httptest.NewRecorder()

	SuccessResponse(rw, PingResponse{Message: "pong"}, SuccessOK)

	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal("application/json", rw.Header().Get("Content-Type"))
	suite.Equal(`{"success":true,"data":{"message":"pong"}}`, rw.Body.String())
}

func (suite *BaseContractTestSuite) TestErrorResponseWritesErrorEnvelopeForEachErrorKind() {
	for kind, status := range map[string]int{
		ErrorBadRequest:     http.StatusBadRequest,
		ErrorNotFound:       http.StatusNotFound,
		ErrorInternalServer: http.StatusInternalServerError,
	} {
		rw := httptest.NewRecorder()

		ErrorResponse(rw, errors.New("failure"), kind)

		suite.Equal(status, rw.Code, kind)
		suite.Equal(`{"success":false,"error":{"message":"failure"}}`, rw.Body.String(), kind)
	}
}

func (suite *BaseContractTestSuite) TestUnknownStatusConstantsFallBackToSafeStatuses() {
	errRW := httptest.NewRecorder()
	ErrorResponse(errRW, errors.New("failure"), "ERROR_TYPO")
	suite.Equal(http.StatusInternalServerError, errRW.Code)

	okRW := httptest.NewRecorder()
	SuccessResponse(okRW, nil, "SUCCESS_TYPO")
	suite.Equal(http.StatusOK, okRW.Code)
	suite.Equal(`{"success":true}`, okRW.Body.String())
}

func (suite *BaseContractTestSuite) TestUnmarshalRequestDecodesJSONBody() {
	var dest PingResponse
	r := httptest.NewRequest(http.MethodPost, "/v1/test", bytes.NewBufferString(`{"message":"hello"}`))

	suite.NoError(UnmarshalRequest(r, &dest))
	suite.Equal(PingResponse{Message: "hello"}, dest)
}

func (suite *BaseContractTestSuite) TestUnmarshalRequestReturnsStandardErrorOnInvalidJSON() {
	var dest PingResponse
	r := httptest.NewRequest(http.MethodPost, "/v1/test", bytes.NewBufferString(`{"message":`))

	err := UnmarshalRequest(r, &dest)

	suite.EqualError(err, "failed to deserialize json request body to destination interface")
}

func (suite *BaseContractTestSuite) TestUnmarshalRequestReturnsStandardErrorWhenBodyUnreadable() {
	var dest PingResponse
	r := httptest.NewRequest(http.MethodPost, "/v1/test", errReader{})

	err := UnmarshalRequest(r, &dest)

	suite.EqualError(err, "failed to read request body")
}

// countingReader counts the bytes a reader hands out, to prove an over-cap body is never read in full.
type countingReader struct {
	r    io.Reader
	read int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	return n, err
}

// invalidBodyHandler answers the way the refund and gateway controllers do on an UnmarshalRequest error.
// The literal must equal errs.PublicInvalidRequest (errs imports contracts, so it cannot be imported here).
func invalidBodyHandler(rw http.ResponseWriter, r *http.Request) {
	var dest map[string]interface{}
	if err := UnmarshalRequest(r, &dest); err != nil {
		ErrorResponse(rw, errors.New("invalid request body"), ErrorBadRequest)
		return
	}
	SuccessResponse(rw, nil, SuccessOK)
}

func (suite *BaseContractTestSuite) TestReadRequestBodyRefusesABodyOverTheCap() {
	r := httptest.NewRequest(http.MethodPost, "/refunds", bytes.NewReader(bytes.Repeat([]byte("a"), MaxRequestBodyBytes+1)))

	body, err := ReadRequestBody(r)

	suite.EqualError(err, "failed to read request body")
	suite.Nil(body)
}

func (suite *BaseContractTestSuite) TestReadRequestBodyAcceptsABodyAtTheCap() {
	r := httptest.NewRequest(http.MethodPost, "/refunds", bytes.NewReader(bytes.Repeat([]byte("a"), MaxRequestBodyBytes)))

	body, err := ReadRequestBody(r)

	suite.NoError(err)
	suite.Len(body, MaxRequestBodyBytes)
}

func (suite *BaseContractTestSuite) TestReadRequestBodyStopsReadingAHugeBodyNearTheCap() {
	counter := &countingReader{r: bytes.NewReader(bytes.Repeat([]byte("a"), 8*MaxRequestBodyBytes))}
	r := httptest.NewRequest(http.MethodPost, "/refunds", counter)

	_, err := ReadRequestBody(r)

	suite.Error(err)
	suite.LessOrEqual(counter.read, MaxRequestBodyBytes+64*1024)
}

func (suite *BaseContractTestSuite) TestOverCapBodyGetsTheInvalidBodyEnvelopeOnBothListenerPaths() {
	for _, path := range []string{"/refunds", "/v1/model/complete"} {
		payload := `{"pad":"` + string(bytes.Repeat([]byte("a"), MaxRequestBodyBytes)) + `"}`
		rw := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(payload))

		invalidBodyHandler(rw, r)

		suite.Equal(http.StatusBadRequest, rw.Code, path)
		suite.Equal(`{"success":false,"error":{"message":"invalid request body"}}`, rw.Body.String(), path)
	}
}

func (suite *BaseContractTestSuite) TestValidJSONBodyAtTheCapIsDecodedByUnmarshalRequest() {
	pad := MaxRequestBodyBytes - len(`{"pad":""}`)
	payload := `{"pad":"` + string(bytes.Repeat([]byte("a"), pad)) + `"}`
	rw := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/refunds", bytes.NewBufferString(payload))

	invalidBodyHandler(rw, r)

	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal(`{"success":true}`, rw.Body.String())
}

func TestBaseContractTestSuite(t *testing.T) {
	suite.Run(t, new(BaseContractTestSuite))
}
