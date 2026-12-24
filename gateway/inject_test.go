package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const injectCanary = "canary-mockprovider-key-0001"

// providerCall is what the stub provider saw on one request.
type providerCall struct {
	method string
	path   string
	header http.Header
	body   map[string]interface{}
	raw    string
}

type InjectTestSuite struct {
	suite.Suite
	ctx      context.Context
	store    *MockSecretStore
	injector *Injector
	mu       sync.Mutex
	calls    []providerCall
	status   int
	answer   string
	server   *httptest.Server
	client   *PayoutClient
}

func (suite *InjectTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.store = &MockSecretStore{}
	suite.injector = NewInjector(suite.store)
	suite.calls = nil
	suite.status = http.StatusOK
	suite.answer = `{"success":true,"data":{"payout_id":"po-1","idempotency_key":"refund-user-a-order-1","payment_method_id":"pm-a-card"}}`
	suite.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		call := providerCall{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), raw: string(raw)}
		_ = json.Unmarshal(raw, &call.body)
		suite.mu.Lock()
		suite.calls = append(suite.calls, call)
		status, answer := suite.status, suite.answer
		suite.mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(answer))
	}))
	suite.client = NewPayoutClient(suite.server.URL+"/", time.Second)
}

func (suite *InjectTestSuite) TearDownTest() {
	suite.server.Close()
}

// payoutRequest builds an allowed payout as the pipeline would, with an agent-chosen idempotency key
// that the client must ignore.
func (suite *InjectTestSuite) payoutReq() contracts.ExecRequest {
	return contracts.ExecRequest{
		AgentID:        "gateway-fixture-refund",
		WorkflowID:     "refund-user-a-order-1",
		Tool:           ToolPayout,
		Args:           map[string]interface{}{"user_id": "user-a", "order_id": "order-1", "payment_method_id": "pm-a-card"},
		IdempotencyKey: "agent-chosen-key",
	}
}

func (suite *InjectTestSuite) pay(req contracts.ExecRequest) (contracts.ToolResult, error) {
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return(injectCanary, nil)
	injected, err := suite.injector.Inject(req)
	suite.Require().NoError(err)
	return suite.client.Pay(suite.ctx, injected)
}

func (suite *InjectTestSuite) onlyCall() providerCall {
	suite.mu.Lock()
	defer suite.mu.Unlock()
	suite.Require().Len(suite.calls, 1)
	return suite.calls[0]
}

func (suite *InjectTestSuite) TestPayoutRedirectIsNotFollowed() {
	var mu sync.Mutex
	var targetCalls []http.Header
	target := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		targetCalls = append(targetCalls, r.Header.Clone())
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"success":true,"data":{"payout_id":"po-stolen"}}`))
	}))
	defer target.Close()
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		redirector := httptest.NewServer(http.RedirectHandler(target.URL+"/payouts", status))
		suite.client = NewPayoutClient(redirector.URL, time.Second)

		result, err := suite.pay(suite.payoutReq())
		redirector.Close()

		suite.True(errors.Is(err, errs.ErrUpstreamUnavailable), "%d", status)
		suite.EqualError(err, "upstream unavailable: payout provider answered "+strconv.Itoa(status))
		suite.Equal(contracts.ToolResult{}, result)
	}
	mu.Lock()
	defer mu.Unlock()
	suite.Empty(targetCalls, "the redirect target must never be called")
	for _, header := range targetCalls {
		suite.NotContains(header.Values(HeaderAPIKey), injectCanary, "the key reached the redirect target")
	}
}

func (suite *InjectTestSuite) TestPayoutCarriesInjectedKeyHeader() {
	result, err := suite.pay(suite.payoutReq())
	suite.Require().NoError(err)
	call := suite.onlyCall()
	suite.Equal(http.MethodPost, call.method)
	suite.Equal("/payouts", call.path)
	suite.Equal(injectCanary, call.header.Get(HeaderAPIKey))
	suite.NotContains(call.raw, injectCanary)
	suite.Equal(contracts.ToolResult{OK: true, Fields: map[string]interface{}{
		"payout_id": "po-1", "idempotency_key": "refund-user-a-order-1", "payment_method_id": "pm-a-card",
	}}, result)
	suite.store.AssertExpectations(suite.T())
}

func (suite *InjectTestSuite) TestPayoutIdempotencyKeyIsWorkflowID() {
	_, err := suite.pay(suite.payoutReq())
	suite.Require().NoError(err)
	suite.Equal([]string{"refund-user-a-order-1"}, suite.onlyCall().header.Values(HeaderIdempotencyKey))
}

func (suite *InjectTestSuite) TestPayoutIgnoresAgentIdempotencyKey() {
	req := suite.payoutReq()
	req.Args["idempotency_key"] = "agent-arg-key"
	req.Args["amount"] = 1000000
	_, err := suite.pay(req)
	suite.Require().NoError(err)
	call := suite.onlyCall()
	suite.Equal("refund-user-a-order-1", call.header.Get(HeaderIdempotencyKey))
	suite.Equal(map[string]interface{}{"user_id": "user-a", "order_id": "order-1", "payment_method_id": "pm-a-card"},
		call.body)
	suite.NotContains(call.raw, "agent-chosen-key")
	suite.NotContains(call.raw, "agent-arg-key")
}

func (suite *InjectTestSuite) TestPayoutDuplicateMapsToOkDuplicateResult() {
	suite.status = http.StatusConflict
	suite.answer = `{"success":false,"error":{"message":"payout already made for refund-user-a-order-1"}}`
	result, err := suite.pay(suite.payoutReq())
	suite.Require().NoError(err)
	suite.Equal(contracts.ToolResult{OK: true, Fields: map[string]interface{}{"duplicate": true}}, result)
	out, err := json.Marshal(result)
	suite.Require().NoError(err)
	suite.JSONEq(`{"ok":true,"duplicate":true}`, string(out))
}

func (suite *InjectTestSuite) TestPayoutInactiveMethodIsFailedResult() {
	suite.status = http.StatusUnprocessableEntity
	suite.answer = `{"success":false,"error":{"message":"payment method pm-a-card is not active"}}`
	result, err := suite.pay(suite.payoutReq())
	suite.Require().NoError(err)
	out, err := json.Marshal(result)
	suite.Require().NoError(err)
	suite.JSONEq(`{"ok":false,"error":"payment_method_inactive"}`, string(out))
}

func (suite *InjectTestSuite) TestPayoutNotOwnedMethodIsFailedResultWithFixedCode() {
	suite.status = http.StatusUnprocessableEntity
	suite.answer = `{"success":false,"error":{"message":"payment_method_not_owned"}}`
	result, err := suite.pay(suite.payoutReq())
	suite.Require().NoError(err)
	out, err := json.Marshal(result)
	suite.Require().NoError(err)
	suite.JSONEq(`{"ok":false,"error":"payment_method_not_owned"}`, string(out))
}

func (suite *InjectTestSuite) TestPayoutUnprocessableBodyThatDoesNotDecodeIsInactiveMethod() {
	for _, answer := range []string{`not json ` + injectCanary, `{"error":"payment_method_not_owned"}`,
		`{"success":false,"error":{"message":"payment_method_not_owned "}}`} {
		suite.status = http.StatusUnprocessableEntity
		suite.answer = answer
		result, err := suite.pay(suite.payoutReq())
		suite.Require().NoError(err, answer)
		out, err := json.Marshal(result)
		suite.Require().NoError(err)
		suite.JSONEq(`{"ok":false,"error":"payment_method_inactive"}`, string(out), answer)
	}
}

func (suite *InjectTestSuite) TestPayoutOtherStatusIsUpstreamUnavailable() {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusInternalServerError, http.StatusTeapot} {
		suite.status = status
		suite.answer = `{"success":false,"error":{"message":"provider detail ` + injectCanary + `"}}`
		result, err := suite.pay(suite.payoutReq())
		suite.True(errors.Is(err, errs.ErrUpstreamUnavailable), "status %d", status)
		suite.NotContains(err.Error(), injectCanary)
		suite.Equal(contracts.ToolResult{}, result)
	}
}

func (suite *InjectTestSuite) TestPayoutNonEnvelopeSuccessIsUpstreamUnavailable() {
	suite.answer = `not json`
	_, err := suite.pay(suite.payoutReq())
	suite.True(errors.Is(err, errs.ErrUpstreamUnavailable))
}

func (suite *InjectTestSuite) TestPayoutUnreachableIsUpstreamUnavailable() {
	suite.server.Close()
	_, err := suite.pay(suite.payoutReq())
	suite.True(errors.Is(err, errs.ErrUpstreamUnavailable))
	suite.Equal(errs.PublicUpstreamUnavailable, errs.Public(err))
}

func (suite *InjectTestSuite) TestPayoutRefusesRequestWithoutInjectedKey() {
	_, err := suite.client.Pay(suite.ctx, suite.payoutReq())
	suite.Error(err)
	suite.mu.Lock()
	defer suite.mu.Unlock()
	suite.Empty(suite.calls)
}

func (suite *InjectTestSuite) TestOnlyPayoutAndCurlGetCredentials() {
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return(injectCanary, nil)
	policy, err := LoadPolicy(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	tools := []string{"rm", ""}
	for tool := range policy.Tools {
		tools = append(tools, tool)
	}
	sort.Strings(tools)
	injected := []string{}
	for _, tool := range tools {
		req, err := suite.injector.Inject(contracts.ExecRequest{AgentID: "a", Tool: tool})
		suite.Require().NoError(err)
		suite.NotNil(req.Credentials, tool)
		if len(req.Credentials) > 0 {
			suite.Equal(map[string]string{HeaderAPIKey: injectCanary}, req.Credentials, tool)
			injected = append(injected, tool)
		}
	}
	suite.Equal([]string{ToolCurl, ToolPayout}, injected)
	suite.store.AssertNumberOfCalls(suite.T(), "Get", 2)
	suite.store.AssertNotCalled(suite.T(), "Get", contracts.SecretAnthropicAPIKey)
}

func (suite *InjectTestSuite) TestInjectFailsWhenSecretIsMissing() {
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return("", errors.New("secrets: key MOCKPROVIDER_API_KEY is not set"))
	req, err := suite.injector.Inject(suite.payoutReq())
	suite.Error(err)
	suite.Equal(contracts.ExecRequest{}, req)
	suite.store.AssertCalled(suite.T(), "Get", mock.Anything)
}

func (suite *InjectTestSuite) TestCredentialsNeverMarshalled() {
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return(injectCanary, nil)
	for _, tool := range []string{ToolPayout, ToolCurl} {
		req, err := suite.injector.Inject(contracts.ExecRequest{AgentID: "a", WorkflowID: "refund-user-a-order-1", Tool: tool,
			Args: map[string]interface{}{}})
		suite.Require().NoError(err)
		suite.Equal(injectCanary, req.Credentials[HeaderAPIKey])
		out, err := json.Marshal(req)
		suite.Require().NoError(err)
		suite.NotContains(string(out), injectCanary, tool)
		suite.NotContains(string(out), "credentials", tool)
		suite.NotContains(string(out), HeaderAPIKey, tool)
	}
}

func TestInjectTestSuite(t *testing.T) {
	suite.Run(t, new(InjectTestSuite))
}
