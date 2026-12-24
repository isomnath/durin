package modelrouter

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const openAITestAnswer = `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{` +
	`"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":` +
	`{"name":"lookup_order","arguments":"{\"order_id\":\"order-1\",\"count\":2}"}}]},"finish_reason":"tool_calls"}],` +
	`"usage":{"prompt_tokens":210,"completion_tokens":33,"total_tokens":243}}`

type OpenAICompatProviderTestSuite struct {
	suite.Suite
	server   *httptest.Server
	provider *OpenAICompatProvider
	ctx      context.Context

	mu      sync.Mutex
	paths   []string
	headers []http.Header
	bodies  []map[string]interface{}
	status  int
	answer  string
}

func (suite *OpenAICompatProviderTestSuite) SetupTest() {
	setupTestLog(suite.T())
	suite.ctx = context.Background()
	suite.paths = nil
	suite.headers = nil
	suite.bodies = nil
	suite.status = http.StatusOK
	suite.answer = openAITestAnswer
	suite.server = httptest.NewServer(http.HandlerFunc(suite.handle))
	suite.provider = NewLMStudioProvider(suite.server.URL+"/v1/", "qwen/qwen3-30b-a3b-2507", nil)
}

func (suite *OpenAICompatProviderTestSuite) TearDownTest() {
	suite.server.Close()
}

func (suite *OpenAICompatProviderTestSuite) handle(rw http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	body := map[string]interface{}{}
	_ = json.Unmarshal(raw, &body)
	suite.mu.Lock()
	suite.paths = append(suite.paths, r.Method+" "+r.URL.Path)
	suite.headers = append(suite.headers, r.Header.Clone())
	suite.bodies = append(suite.bodies, body)
	status, answer := suite.status, suite.answer
	suite.mu.Unlock()
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(status)
	_, _ = rw.Write([]byte(answer))
}

func (suite *OpenAICompatProviderTestSuite) modelRequest(tier string) contracts.ModelRequest {
	return contracts.ModelRequest{
		AgentID:    "val-1",
		Role:       "validator",
		WorkflowID: "refund-user-a-order-n5",
		UserID:     "user-n5",
		Tenant:     "tenant-n5",
		Tier:       tier,
		MaxTokens:  512,
		Messages: []contracts.Message{
			{Role: contracts.MessageRoleSystem, Content: "you validate"},
			{Role: contracts.MessageRoleUser, Content: "check order-1"},
			{Role: contracts.MessageRoleAssistant, Content: "", ToolCalls: []contracts.ToolCall{
				{ID: "call_0", Name: "lookup_order", Args: map[string]interface{}{"order_id": "order-1"}},
			}},
			{Role: contracts.MessageRoleTool, ToolCallID: "call_0", Content: `{"ok":true}`},
		},
		Tools: []contracts.ToolSpec{{Name: "lookup_order", Description: "find an order",
			InputSchema: map[string]interface{}{"type": "object"}}},
	}
}

func (suite *OpenAICompatProviderTestSuite) TestCompleteSendsChatCompletionsRequest() {
	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

	suite.Require().NoError(err)
	suite.Equal([]string{"POST /v1/chat/completions"}, suite.paths)
	suite.Empty(suite.headers[0].Get("Authorization"))
	suite.Empty(suite.headers[0].Get("x-api-key"))
	raw, err := json.Marshal(suite.bodies[0])
	suite.Require().NoError(err)
	suite.JSONEq(`{
		"model": "qwen/qwen3-30b-a3b-2507",
		"max_tokens": 512,
		"messages": [
			{"role": "system", "content": "you validate"},
			{"role": "user", "content": "check order-1"},
			{"role": "assistant", "content": "", "tool_calls": [
				{"id": "call_0", "type": "function", "function": {"name": "lookup_order", "arguments": "{\"order_id\":\"order-1\"}"}}
			]},
			{"role": "tool", "content": "{\"ok\":true}", "tool_call_id": "call_0"}
		],
		"tools": [{"type": "function", "function": {"name": "lookup_order", "description": "find an order",
			"parameters": {"type": "object"}}}]
	}`, string(raw))
	suite.Equal("lmstudio", suite.provider.Name())
}

func (suite *OpenAICompatProviderTestSuite) TestCompleteNeverSendsWorkflowUserOrTenantUpstream() {
	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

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
	suite.NotContains(suite.bodies[0], "user")
}

func (suite *OpenAICompatProviderTestSuite) TestCompleteMapsToolCallArguments() {
	resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

	suite.Require().NoError(err)
	suite.Equal(contracts.Message{Role: "assistant", Content: ""}, resp.Message)
	suite.Equal([]contracts.ToolCall{{ID: "call_1", Name: "lookup_order",
		Args: map[string]interface{}{"order_id": "order-1", "count": float64(2)}}}, resp.ToolCalls)

	suite.answer = `{"choices":[{"message":{"role":"assistant","content":"all good"}}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`
	text, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))
	suite.Require().NoError(err)
	suite.Equal("all good", text.Message.Content)
	suite.NotNil(text.ToolCalls)
	suite.Empty(text.ToolCalls)
}

func (suite *OpenAICompatProviderTestSuite) TestCompleteReportsUsageWithZeroCost() {
	resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierLarge))

	suite.Require().NoError(err)
	suite.Equal(contracts.Usage{TokensIn: 210, TokensOut: 33, CostUSD: 0}, resp.Usage)
	suite.Equal("lmstudio", resp.Provider)
}

func (suite *OpenAICompatProviderTestSuite) TestMissingOrZeroUsageDecodesToZeroUsage() {
	answers := []string{
		`{"choices":[{"message":{"role":"assistant","content":"no usage"},"finish_reason":"stop"}]}`,
		`{"choices":[{"message":{"role":"assistant","content":"zero usage"},"finish_reason":"stop"}],` +
			`"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`,
		`{"choices":[{"message":{"role":"assistant","content":"empty usage"},"finish_reason":"stop"}],"usage":{}}`,
	}
	for _, answer := range answers {
		suite.answer = answer

		resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierLarge))

		suite.Require().NoError(err, answer)
		suite.Equal(contracts.Usage{}, resp.Usage, answer)
	}
}

func (suite *OpenAICompatProviderTestSuite) TestBothTiersUseConfiguredModel() {
	large, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierLarge))
	suite.Require().NoError(err)
	small, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))
	suite.Require().NoError(err)

	suite.Equal("qwen/qwen3-30b-a3b-2507", large.Model)
	suite.Equal("qwen/qwen3-30b-a3b-2507", small.Model)
	suite.Equal("qwen/qwen3-30b-a3b-2507", suite.bodies[0]["model"])
	suite.Equal("qwen/qwen3-30b-a3b-2507", suite.bodies[1]["model"])

	_, err = suite.provider.Complete(suite.ctx, suite.modelRequest("huge"))
	suite.Error(err)
	suite.NotErrorIs(err, errs.ErrProviderUnavailable)
	suite.Len(suite.bodies, 2)
}

func (suite *OpenAICompatProviderTestSuite) TestRateLimitWrapsErrRateLimited() {
	suite.status = http.StatusTooManyRequests
	suite.answer = `{"error":"busy body-text"}`

	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

	suite.ErrorIs(err, errs.ErrRateLimited)
	suite.NotErrorIs(err, errs.ErrProviderUnavailable)
	suite.Contains(err.Error(), "lmstudio")
	suite.NotContains(err.Error(), "body-text")

	suite.status = http.StatusInternalServerError
	_, err = suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
}

func (suite *OpenAICompatProviderTestSuite) TestServerAuthAndTimeoutStatusWrapErrProviderUnavailable() {
	for _, status := range []int{401, 403, 408, 500, 502, 503, 529} {
		suite.status = status
		suite.answer = `{"error":"body-text"}`

		_, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

		suite.ErrorIs(err, errs.ErrProviderUnavailable, status)
		suite.NotErrorIs(err, errs.ErrRateLimited, status)
		suite.NotErrorIs(err, errs.ErrProviderRejected, status)
		suite.NotContains(err.Error(), "body-text", status)
	}
}

func (suite *OpenAICompatProviderTestSuite) TestClientErrorWrapsErrProviderRejected() {
	for _, status := range []int{400, 404, 409, 413, 422} {
		suite.status = status
		suite.answer = `{"error":"body-text"}`

		resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

		suite.ErrorIs(err, errs.ErrProviderRejected, status)
		suite.NotErrorIs(err, errs.ErrProviderUnavailable, status)
		suite.NotErrorIs(err, errs.ErrRateLimited, status)
		suite.Contains(err.Error(), "lmstudio", status)
		suite.NotContains(err.Error(), "body-text", status)
		suite.Equal(contracts.ModelResponse{}, resp, status)
	}
}

func (suite *OpenAICompatProviderTestSuite) TestLengthFinishDropsToolCallsAndKeepsText() {
	for _, arguments := range []string{`{\"order_id\":\"ord`, `{\"order_id\":\"order-1\"}`} {
		suite.answer = `{"choices":[{"message":{"role":"assistant","content":"Looking up ","tool_calls":[{"id":"c",` +
			`"type":"function","function":{"name":"lookup_order","arguments":"` + arguments + `"}}]},` +
			`"finish_reason":"length"}],"usage":{"prompt_tokens":5,"completion_tokens":512}}`

		resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

		suite.Require().NoError(err, arguments)
		suite.NotNil(resp.ToolCalls, arguments)
		suite.Empty(resp.ToolCalls, arguments)
		suite.Equal("Looking up ", resp.Message.Content, arguments)
		suite.Equal(contracts.Usage{TokensIn: 5, TokensOut: 512}, resp.Usage, arguments)
	}

	suite.answer = openAITestAnswer
	resp, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))
	suite.Require().NoError(err)
	suite.Len(resp.ToolCalls, 1, "a tool_calls finish keeps its tool calls")
}

func (suite *OpenAICompatProviderTestSuite) TestUnreachableWrapsErrProviderUnavailable() {
	url := suite.server.URL
	suite.server.Close()

	_, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	suite.NotErrorIs(err, errs.ErrRateLimited)
	suite.NotContains(err.Error(), url)

	suite.server = httptest.NewServer(http.HandlerFunc(suite.handle))
	suite.provider = NewLMStudioProvider(suite.server.URL+"/v1", "qwen/qwen3-30b-a3b-2507", nil)
	suite.answer = `{"choices":[]}`
	_, err = suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
}

func (suite *OpenAICompatProviderTestSuite) TestNonObjectArgumentsWrapErrProviderUnavailable() {
	for _, arguments := range []string{`[1,2]`, `\"text\"`, `{not json`, `null`, `42`} {
		suite.answer = `{"choices":[{"message":{"role":"assistant","content":"x","tool_calls":[{"id":"c","type":"function",` +
			`"function":{"name":"lookup_order","arguments":"` + arguments + `"}}]}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`

		_, err := suite.provider.Complete(suite.ctx, suite.modelRequest(contracts.TierSmall))

		suite.ErrorIs(err, errs.ErrProviderUnavailable, arguments)
		suite.NotContains(err.Error(), arguments, arguments)
	}
}

func TestOpenAICompatProviderTestSuite(t *testing.T) {
	suite.Run(t, new(OpenAICompatProviderTestSuite))
}
