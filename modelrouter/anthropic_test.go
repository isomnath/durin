package modelrouter

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const anthropicTestAnswer = `{"id":"msg_1","type":"message","role":"assistant","content":[` +
	`{"type":"thinking","thinking":"","signature":"sig"},` +
	`{"type":"text","text":"Looking up "},{"type":"text","text":"the order."},` +
	`{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":{"order_id":"order-1"}}],` +
	`"stop_reason":"tool_use","usage":{"input_tokens":321,"output_tokens":45}}`

type AnthropicProviderTestSuite struct {
	suite.Suite
	server   *httptest.Server
	store    *MockSecretStore
	provider *AnthropicProvider
	ctx      context.Context

	mu      sync.Mutex
	calls   int
	headers []http.Header
	paths   []string
	bodies  []map[string]interface{}
	status  int
	answer  string
	delay   time.Duration
}

func (suite *AnthropicProviderTestSuite) SetupTest() {
	setupTestLog(suite.T())
	suite.ctx = context.Background()
	suite.calls = 0
	suite.headers = nil
	suite.paths = nil
	suite.bodies = nil
	suite.status = http.StatusOK
	suite.answer = anthropicTestAnswer
	suite.delay = 0
	suite.server = httptest.NewServer(http.HandlerFunc(suite.handle))
	suite.store = &MockSecretStore{}
	suite.store.On("Get", contracts.SecretAnthropicAPIKey).Return(testAnthropicKey, nil)
	suite.provider = NewAnthropicProvider(suite.server.URL+"/", "model-large-x", "model-small-y", TierPrices{}, suite.store, nil)
}

func (suite *AnthropicProviderTestSuite) TearDownTest() {
	suite.server.Close()
}

func (suite *AnthropicProviderTestSuite) handle(rw http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := map[string]interface{}{}
	_ = json.Unmarshal(raw, &body)
	suite.mu.Lock()
	suite.calls++
	suite.headers = append(suite.headers, r.Header.Clone())
	suite.paths = append(suite.paths, r.Method+" "+r.URL.Path)
	suite.bodies = append(suite.bodies, body)
	status, answer, delay := suite.status, suite.answer, suite.delay
	suite.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_, _ = rw.Write([]byte(answer))
}

func (suite *AnthropicProviderTestSuite) modelRequest() contracts.ModelRequest {
	return contracts.ModelRequest{
		AgentID:    "coord-1",
		Role:       "coordinator",
		WorkflowID: "refund-user-a-order-n5",
		UserID:     "user-n5",
		Tenant:     "tenant-n5",
		Tier:       contracts.TierLarge,
		MaxTokens:  777,
		Messages:   []contracts.Message{{Role: contracts.MessageRoleUser, Content: "refund order-1"}},
		Tools:      []contracts.ToolSpec{},
	}
}

func (suite *AnthropicProviderTestSuite) TestCompleteSendsKeyAndVersionHeaders() {
	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

	suite.Require().NoError(err)
	suite.Require().Len(suite.headers, 1)
	suite.Equal([]string{"POST /v1/messages"}, suite.paths)
	suite.Equal(testAnthropicKey, suite.headers[0].Get("x-api-key"))
	suite.Equal("2023-06-01", suite.headers[0].Get("anthropic-version"))
	suite.Equal("application/json", suite.headers[0].Get("Content-Type"))
	suite.Empty(suite.headers[0].Get("Authorization"))
	suite.Equal("anthropic", suite.provider.Name())
}

func (suite *AnthropicProviderTestSuite) TestCompleteNeverSendsWorkflowUserOrTenantUpstream() {
	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

	suite.Require().NoError(err)
	suite.Require().Len(suite.bodies, 1)
	raw, err := json.Marshal(suite.bodies[0])
	suite.Require().NoError(err)
	for _, value := range []string{"refund-user-a-order-n5", "user-n5", "tenant-n5"} {
		suite.NotContains(string(raw), value)
		for name, values := range suite.headers[0] {
			suite.NotContains(strings.Join(values, ","), value, "header %s", name)
		}
	}
	suite.NotContains(suite.bodies[0], "metadata")
}

func (suite *AnthropicProviderTestSuite) TestCompleteSendsMaxTokens() {
	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

	suite.Require().NoError(err)
	suite.Equal(float64(777), suite.bodies[0]["max_tokens"])
}

func (suite *AnthropicProviderTestSuite) TestCompleteMapsSystemToolsAndToolResults() {
	req := suite.modelRequest()
	req.Messages = []contracts.Message{
		{Role: contracts.MessageRoleSystem, Content: "you are the coordinator"},
		{Role: contracts.MessageRoleUser, Content: "refund order-1"},
		{Role: contracts.MessageRoleAssistant, Content: "checking", ToolCalls: []contracts.ToolCall{
			{ID: "toolu_a", Name: "lookup_order", Args: map[string]interface{}{"order_id": "order-1"}},
			{ID: "toolu_b", Name: "ping"},
		}},
		{Role: contracts.MessageRoleTool, ToolCallID: "toolu_a", Content: `{"ok":true}`},
		{Role: contracts.MessageRoleTool, ToolCallID: "toolu_b", Content: `{"pong":1}`},
	}
	req.Tools = []contracts.ToolSpec{
		{Name: "lookup_order", Description: "find an order", InputSchema: map[string]interface{}{
			"type": "object", "properties": map[string]interface{}{"order_id": map[string]interface{}{"type": "string"}},
		}},
		{Name: "ping", Description: "no input"},
	}

	_, err := suite.provider.Complete(suite.ctx, req)

	suite.Require().NoError(err)
	raw, err := json.Marshal(suite.bodies[0])
	suite.Require().NoError(err)
	suite.JSONEq(`{
		"model": "model-large-x",
		"max_tokens": 777,
		"system": "you are the coordinator",
		"messages": [
			{"role": "user", "content": [{"type": "text", "text": "refund order-1"}]},
			{"role": "assistant", "content": [
				{"type": "text", "text": "checking"},
				{"type": "tool_use", "id": "toolu_a", "name": "lookup_order", "input": {"order_id": "order-1"}},
				{"type": "tool_use", "id": "toolu_b", "name": "ping", "input": {}}
			]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "toolu_a", "content": "{\"ok\":true}"},
				{"type": "tool_result", "tool_use_id": "toolu_b", "content": "{\"pong\":1}"}
			]}
		],
		"tools": [
			{"name": "lookup_order", "description": "find an order", "input_schema":
				{"type": "object", "properties": {"order_id": {"type": "string"}}}},
			{"name": "ping", "description": "no input", "input_schema": {"type": "object"}}
		]
	}`, string(raw))
}

func (suite *AnthropicProviderTestSuite) TestCompleteMapsToolUseToToolCalls() {
	resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

	suite.Require().NoError(err)
	suite.Equal(contracts.Message{Role: "assistant", Content: "Looking up the order."}, resp.Message)
	suite.Equal([]contracts.ToolCall{{ID: "toolu_1", Name: "lookup_order", Args: map[string]interface{}{"order_id": "order-1"}}},
		resp.ToolCalls)

	suite.answer = `{"content":[{"type":"text","text":"done"}],"usage":{"input_tokens":1,"output_tokens":1}}`
	plain, err := suite.provider.Complete(suite.ctx, suite.modelRequest())
	suite.Require().NoError(err)
	suite.NotNil(plain.ToolCalls)
	suite.Empty(plain.ToolCalls)
}

func (suite *AnthropicProviderTestSuite) TestNonObjectToolInputWrapsErrProviderUnavailable() {
	for _, input := range []string{`"order-1"`, `["order-1"]`, `null`, `7`} {
		suite.answer = `{"content":[{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":` + input + `}],` +
			`"usage":{"input_tokens":1,"output_tokens":1}}`

		resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

		suite.ErrorIs(err, errs.ErrProviderUnavailable, input)
		suite.EqualError(err, "model provider unavailable: anthropic tool call input is not a JSON object", input)
		suite.Equal(contracts.ModelResponse{}, resp, input)
	}
}

func (suite *AnthropicProviderTestSuite) TestCompleteReportsUsage() {
	resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

	suite.Require().NoError(err)
	suite.Equal(321, resp.Usage.TokensIn)
	suite.Equal(45, resp.Usage.TokensOut)
	suite.Equal("anthropic", resp.Provider)
}

func (suite *AnthropicProviderTestSuite) TestMissingOrZeroUsageDecodesToZeroUsage() {
	prices := TierPrices{LargeIn: 3, LargeOut: 15, SmallIn: 1, SmallOut: 5}
	provider := NewAnthropicProvider(suite.server.URL, "model-large-x", "model-small-y", prices, suite.store, nil)
	answers := []string{
		`{"content":[{"type":"text","text":"no usage"}],"stop_reason":"end_turn"}`,
		`{"content":[{"type":"text","text":"zero usage"}],"stop_reason":"end_turn","usage":{"input_tokens":0,"output_tokens":0}}`,
		`{"content":[{"type":"text","text":"empty usage"}],"stop_reason":"end_turn","usage":{}}`,
	}
	for _, answer := range answers {
		suite.answer = answer

		resp, err := provider.Complete(suite.ctx, suite.modelRequest())

		suite.Require().NoError(err, answer)
		suite.Equal(contracts.Usage{}, resp.Usage, answer)
	}
}

func (suite *AnthropicProviderTestSuite) TestTierSelectsConfiguredModel() {
	large, err := suite.provider.Complete(suite.ctx, suite.modelRequest())
	suite.Require().NoError(err)
	req := suite.modelRequest()
	req.Tier = contracts.TierSmall
	small, err := suite.provider.Complete(suite.ctx, req)
	suite.Require().NoError(err)

	suite.Equal("model-large-x", large.Model)
	suite.Equal("model-large-x", suite.bodies[0]["model"])
	suite.Equal("model-small-y", small.Model)
	suite.Equal("model-small-y", suite.bodies[1]["model"])

	req.Tier = "huge"
	_, err = suite.provider.Complete(suite.ctx, req)
	suite.Error(err)
	suite.NotErrorIs(err, errs.ErrProviderUnavailable)
	suite.Equal(2, suite.calls)
}

func (suite *AnthropicProviderTestSuite) TestSmallTierSendsThinkingDisabledAndLargeTierSendsNoThinking() {
	req := suite.modelRequest()
	req.Tier = contracts.TierSmall
	_, err := suite.provider.Complete(suite.ctx, req)
	suite.Require().NoError(err)
	_, err = suite.provider.Complete(suite.ctx, suite.modelRequest())
	suite.Require().NoError(err)

	suite.Require().Len(suite.bodies, 2)
	suite.Equal(map[string]interface{}{"type": "disabled"}, suite.bodies[0]["thinking"])
	suite.NotContains(suite.bodies[1], "thinking")
}

func (suite *AnthropicProviderTestSuite) TestRateLimitWrapsErrRateLimited() {
	suite.status = http.StatusTooManyRequests
	suite.answer = `{"type":"error","error":{"type":"rate_limit_error","message":"slow down body-text"}}`

	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

	suite.ErrorIs(err, errs.ErrRateLimited)
	suite.NotErrorIs(err, errs.ErrProviderUnavailable)
	suite.Contains(err.Error(), "anthropic")
	suite.Contains(err.Error(), "429")
	suite.NotContains(err.Error(), "body-text")
}

func (suite *AnthropicProviderTestSuite) TestServerErrorWrapsErrProviderUnavailable() {
	for _, status := range []int{500, 502, 503, 529, http.StatusRequestTimeout} {
		suite.status = status
		suite.answer = `{"error":{"message":"body-text"}}`

		_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

		suite.ErrorIs(err, errs.ErrProviderUnavailable, status)
		suite.NotErrorIs(err, errs.ErrRateLimited, status)
		suite.NotContains(err.Error(), "body-text")
	}
	suite.status = http.StatusOK
	suite.answer = `not json`
	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
}

// TestClientErrorWrapsErrProviderRejected: 400 and 404 do not count as an outage:
// a 4xx other than 401, 403, 408 and 429 is a rejected request.
func (suite *AnthropicProviderTestSuite) TestClientErrorWrapsErrProviderRejected() {
	for _, status := range []int{400, 404, 409, 413, 422} {
		suite.status = status
		suite.answer = `{"type":"error","error":{"type":"invalid_request_error","message":"body-text"}}`

		resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

		suite.ErrorIs(err, errs.ErrProviderRejected, status)
		suite.NotErrorIs(err, errs.ErrProviderUnavailable, status)
		suite.NotErrorIs(err, errs.ErrRateLimited, status)
		suite.Contains(err.Error(), "anthropic", status)
		suite.NotContains(err.Error(), "body-text", status)
		suite.Equal(contracts.ModelResponse{}, resp, status)
	}
}

func (suite *AnthropicProviderTestSuite) TestMaxTokensStopDropsToolCallsAndKeepsText() {
	for _, input := range []string{`{"order_id":"ord"}`, `"ord"`, `null`} {
		suite.answer = `{"content":[{"type":"text","text":"Looking up "},` +
			`{"type":"tool_use","id":"toolu_1","name":"lookup_order","input":` + input + `}],` +
			`"stop_reason":"max_tokens","usage":{"input_tokens":5,"output_tokens":777}}`

		resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

		suite.Require().NoError(err, input)
		suite.NotNil(resp.ToolCalls, input)
		suite.Empty(resp.ToolCalls, input)
		suite.Equal("Looking up ", resp.Message.Content, input)
		suite.Equal(contracts.Usage{TokensIn: 5, TokensOut: 777}, resp.Usage, input)
	}

	suite.answer = anthropicTestAnswer
	resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest())
	suite.Require().NoError(err)
	suite.Len(resp.ToolCalls, 1, "a tool_use stop keeps its tool calls")
}

func (suite *AnthropicProviderTestSuite) TestAuthFailureWrapsErrProviderUnavailable() {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		suite.status = status
		suite.answer = `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`

		_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())

		suite.ErrorIs(err, errs.ErrProviderUnavailable, status)
		suite.NotErrorIs(err, errs.ErrRateLimited, status)
	}
}

func (suite *AnthropicProviderTestSuite) TestTimeoutWrapsErrProviderUnavailable() {
	suite.delay = 5 * time.Second
	ctx, cancel := context.WithTimeout(suite.ctx, 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := suite.provider.Complete(ctx, suite.modelRequest())

	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	suite.Contains(err.Error(), "timed out")
	suite.Less(time.Since(start), 2*time.Second)

	suite.server.Close()
	_, err = suite.provider.Complete(suite.ctx, suite.modelRequest())
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	suite.NotContains(err.Error(), suite.server.URL)
}

func (suite *AnthropicProviderTestSuite) TestEmptyKeyFailsWithoutNetworkCall() {
	for _, storeErr := range []error{nil, errors.New("secrets: key ANTHROPIC_API_KEY is not set")} {
		store := &MockSecretStore{}
		store.On("Get", contracts.SecretAnthropicAPIKey).Return("", storeErr).Once()
		provider := NewAnthropicProvider(suite.server.URL, "l", "s", TierPrices{}, store, nil)

		_, err := provider.Complete(suite.ctx, suite.modelRequest())

		suite.ErrorIs(err, errs.ErrProviderUnavailable)
		suite.NotErrorIs(err, errs.ErrRateLimited)
		store.AssertExpectations(suite.T())
	}
	suite.Equal(0, suite.calls)
}

func (suite *AnthropicProviderTestSuite) TestKeyNeverInErrorText() {
	redirect := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, suite.server.URL+"/v1/messages", http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	suite.status = http.StatusUnauthorized
	suite.answer = `{"error":{"message":"bad key ` + testAnthropicKey + `"}}`
	cases := []func() error{
		func() error { _, err := suite.provider.Complete(suite.ctx, suite.modelRequest()); return err },
		func() error {
			suite.status = http.StatusOK
			suite.answer = `{"content": [` + testAnthropicKey
			_, err := suite.provider.Complete(suite.ctx, suite.modelRequest())
			return err
		},
		func() error {
			_, err := NewAnthropicProvider(redirect.URL, "l", "s", TierPrices{}, suite.store, nil).Complete(suite.ctx, suite.modelRequest())
			return err
		},
		func() error {
			_, err := NewAnthropicProvider("http://127.0.0.1:1/"+testAnthropicKey, "l", "s", TierPrices{}, suite.store, nil).
				Complete(suite.ctx, suite.modelRequest())
			return err
		},
	}
	for i, run := range cases {
		err := run()
		suite.Error(err, i)
		suite.NotContains(err.Error(), testAnthropicKey, i)
	}
	suite.Equal(2, suite.calls, "the redirect is never followed, so the key never reaches the redirect target")
}

func TestAnthropicProviderTestSuite(t *testing.T) {
	suite.Run(t, new(AnthropicProviderTestSuite))
}
