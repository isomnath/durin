package modelrouter

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/isomnath/durin/contracts"
)

// OpenAICompatProvider calls an OpenAI-compatible chat completions API with no auth header. Durin
// uses it for LM Studio, named lmstudio, with one model for both tiers.
type OpenAICompatProvider struct {
	name    string
	baseURL string
	model   string
	client  *http.Client
}

// NewLMStudioProvider builds the lmstudio provider for baseURL (MODELROUTER_LMSTUDIO_URL, ending in /v1)
// and model (MODELROUTER_LMSTUDIO_MODEL). A nil client means a default client that never follows redirects.
func NewLMStudioProvider(baseURL, model string, client *http.Client) *OpenAICompatProvider {
	if client == nil {
		client = newHTTPClient()
	}
	return &OpenAICompatProvider{name: ProviderLMStudio, baseURL: strings.TrimRight(baseURL, "/"), model: model, client: client}
}

// Name returns lmstudio.
func (provider *OpenAICompatProvider) Name() string {
	return provider.name
}

type openAIFunction struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	Parameters  map[string]interface{} `json:"parameters,omitempty"`
	Arguments   string                 `json:"arguments,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIToolCall struct {
	ID       string         `json:"id"`
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
}

type openAIRequest struct {
	Model     string          `json:"model"`
	Messages  []openAIMessage `json:"messages"`
	Tools     []openAITool    `json:"tools,omitempty"`
	MaxTokens int             `json:"max_tokens,omitempty"`
}

// openAIFinishLength is the finish_reason of a reply cut off at max_tokens.
const openAIFinishLength = "length"

type openAIResponse struct {
	Choices []struct {
		Message      openAIMessage `json:"message"`
		FinishReason string        `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Complete serves one turn. Arguments that do not parse as a JSON object are an outage. A reply cut off
// at max_tokens (finish_reason length) keeps its text and drops its tool calls, whose arguments may be
// cut off too.
func (provider *OpenAICompatProvider) Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error) {
	model, err := tierModel(provider.name, req.Tier, provider.model, provider.model)
	if err != nil {
		return contracts.ModelResponse{}, err
	}
	var out openAIResponse
	if err := postJSON(ctx, provider.client, provider.name, provider.baseURL+"/chat/completions", nil,
		openAIBody(model, req), &out); err != nil {
		return contracts.ModelResponse{}, err
	}
	if len(out.Choices) == 0 {
		return contracts.ModelResponse{}, unavailable(provider.name, "response had no choices")
	}
	message := out.Choices[0].Message
	if out.Choices[0].FinishReason == openAIFinishLength {
		message.ToolCalls = nil
	}
	toolCalls := []contracts.ToolCall{}
	for _, call := range message.ToolCalls {
		args := map[string]interface{}{}
		if strings.TrimSpace(call.Function.Arguments) != "" {
			if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil || args == nil {
				return contracts.ModelResponse{}, unavailable(provider.name, "tool call arguments are not a JSON object")
			}
		}
		toolCalls = append(toolCalls, contracts.ToolCall{ID: call.ID, Name: call.Function.Name, Args: args})
	}
	content := ""
	if message.Content != nil {
		content = *message.Content
	}
	return contracts.ModelResponse{
		Provider:  provider.name,
		Model:     model,
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: content},
		ToolCalls: toolCalls,
		Usage:     contracts.Usage{TokensIn: out.Usage.PromptTokens, TokensOut: out.Usage.CompletionTokens, CostUSD: 0},
	}, nil
}

func openAIBody(model string, req contracts.ModelRequest) openAIRequest {
	body := openAIRequest{Model: model, MaxTokens: req.MaxTokens, Messages: []openAIMessage{}}
	for _, message := range req.Messages {
		content := message.Content
		out := openAIMessage{Role: message.Role, Content: &content, ToolCallID: message.ToolCallID}
		for _, call := range message.ToolCalls {
			args := call.Args
			if args == nil {
				args = map[string]interface{}{}
			}
			raw, _ := json.Marshal(args)
			out.ToolCalls = append(out.ToolCalls, openAIToolCall{
				ID: call.ID, Type: "function", Function: openAIFunction{Name: call.Name, Arguments: string(raw)},
			})
		}
		body.Messages = append(body.Messages, out)
	}
	for _, tool := range req.Tools {
		schema := tool.InputSchema
		if schema == nil {
			schema = map[string]interface{}{"type": "object"}
		}
		body.Tools = append(body.Tools, openAITool{
			Type:     "function",
			Function: openAIFunction{Name: tool.Name, Description: tool.Description, Parameters: schema},
		})
	}
	return body
}
