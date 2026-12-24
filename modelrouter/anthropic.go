package modelrouter

import (
	"context"
	"net/http"
	"strings"

	"github.com/isomnath/durin/contracts"
)

// AnthropicVersion is the anthropic-version header the Messages API is called with.
const AnthropicVersion = "2023-06-01"

// AnthropicProvider calls the Anthropic Messages API over plain net/http. The key is read
// from the SecretStore on every call and is never logged or put into an error.
type AnthropicProvider struct {
	baseURL    string
	modelLarge string
	modelSmall string
	prices     TierPrices
	store      SecretStore
	client     *http.Client
}

// NewAnthropicProvider builds the provider for baseURL (MODELROUTER_ANTHROPIC_URL) with the large and
// small tier models and their prices. A nil client means a default client that never follows redirects.
func NewAnthropicProvider(baseURL, modelLarge, modelSmall string, prices TierPrices, store SecretStore,
	client *http.Client) *AnthropicProvider {
	if client == nil {
		client = newHTTPClient()
	}
	return &AnthropicProvider{
		baseURL:    strings.TrimRight(baseURL, "/"),
		modelLarge: modelLarge,
		modelSmall: modelSmall,
		prices:     prices,
		store:      store,
		client:     client,
	}
}

// Name returns anthropic.
func (provider *AnthropicProvider) Name() string {
	return ProviderAnthropic
}

type anthropicTool struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"input_schema"`
}

type anthropicBlock struct {
	Type      string      `json:"type"`
	Text      string      `json:"text,omitempty"`
	ID        string      `json:"id,omitempty"`
	Name      string      `json:"name,omitempty"`
	Input     interface{} `json:"input,omitempty"`
	ToolUseID string      `json:"tool_use_id,omitempty"`
	Content   string      `json:"content,omitempty"`
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicRequest struct {
	Model     string             `json:"model"`
	MaxTokens int                `json:"max_tokens"`
	System    string             `json:"system,omitempty"`
	Messages  []anthropicMessage `json:"messages"`
	Tools     []anthropicTool    `json:"tools,omitempty"`
	Thinking  *anthropicThinking `json:"thinking,omitempty"`
}

// anthropicThinking is the extended thinking setting of a request.
type anthropicThinking struct {
	Type string `json:"type"`
}

// thinkingDisabled is sent on the small tier (Haiku), whose model allows thinking to be turned off.
// contracts.Message cannot carry thinking blocks back on the next turn, so thinking stays off where the
// model allows it. The large tier sends no thinking field (a known gap).
const thinkingDisabled = "disabled"

// anthropicStopMaxTokens is the stop_reason of a reply cut off at max_tokens.
const anthropicStopMaxTokens = "max_tokens"

type anthropicResponse struct {
	Content    []anthropicBlock `json:"content"`
	StopReason string           `json:"stop_reason"`
	Usage      struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// Complete serves one turn. An empty key or a SecretStore error is an outage before any network call.
// A reply cut off at max_tokens keeps its text and drops its tool calls, whose input may be cut off too.
func (provider *AnthropicProvider) Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error) {
	model, err := tierModel(ProviderAnthropic, req.Tier, provider.modelLarge, provider.modelSmall)
	if err != nil {
		return contracts.ModelResponse{}, err
	}
	key, err := provider.store.Get(contracts.SecretAnthropicAPIKey)
	if err != nil || key == "" {
		return contracts.ModelResponse{}, unavailable(ProviderAnthropic, "has no API key")
	}

	body := anthropicBody(model, req)
	headers := map[string]string{"x-api-key": key, "anthropic-version": AnthropicVersion}
	var out anthropicResponse
	if err := postJSON(ctx, provider.client, ProviderAnthropic, provider.baseURL+"/v1/messages", headers, body, &out); err != nil {
		return contracts.ModelResponse{}, err
	}

	var texts []string
	toolCalls := []contracts.ToolCall{}
	for _, block := range out.Content {
		switch block.Type {
		case "text":
			texts = append(texts, block.Text)
		case "tool_use":
			if out.StopReason == anthropicStopMaxTokens {
				continue
			}
			args, ok := block.Input.(map[string]interface{})
			if !ok || args == nil {
				return contracts.ModelResponse{}, unavailable(ProviderAnthropic, "tool call input is not a JSON object")
			}
			toolCalls = append(toolCalls, contracts.ToolCall{ID: block.ID, Name: block.Name, Args: args})
		}
	}
	usage := contracts.Usage{TokensIn: out.Usage.InputTokens, TokensOut: out.Usage.OutputTokens}
	usage.CostUSD = provider.prices.Cost(req.Tier, usage)
	return contracts.ModelResponse{
		Provider:  ProviderAnthropic,
		Model:     model,
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: strings.Join(texts, "")},
		ToolCalls: toolCalls,
		Usage:     usage,
	}, nil
}

// anthropicBody maps the request: system messages to the top-level system field, assistant tool calls
// to tool_use blocks, and tool messages to tool_result blocks in one user message per run of results.
func anthropicBody(model string, req contracts.ModelRequest) anthropicRequest {
	body := anthropicRequest{Model: model, MaxTokens: req.MaxTokens, Messages: []anthropicMessage{}}
	if req.Tier == contracts.TierSmall {
		body.Thinking = &anthropicThinking{Type: thinkingDisabled}
	}
	var system []string
	for _, message := range req.Messages {
		switch message.Role {
		case contracts.MessageRoleSystem:
			system = append(system, message.Content)
		case contracts.MessageRoleTool:
			block := anthropicBlock{Type: "tool_result", ToolUseID: message.ToolCallID, Content: message.Content}
			last := len(body.Messages) - 1
			if last >= 0 && body.Messages[last].Role == contracts.MessageRoleUser && isToolResults(body.Messages[last]) {
				body.Messages[last].Content = append(body.Messages[last].Content, block)
				continue
			}
			body.Messages = append(body.Messages, anthropicMessage{Role: contracts.MessageRoleUser, Content: []anthropicBlock{block}})
		default:
			var blocks []anthropicBlock
			if message.Content != "" {
				blocks = append(blocks, anthropicBlock{Type: "text", Text: message.Content})
			}
			for _, call := range message.ToolCalls {
				input := call.Args
				if input == nil {
					input = map[string]interface{}{}
				}
				blocks = append(blocks, anthropicBlock{Type: "tool_use", ID: call.ID, Name: call.Name, Input: input})
			}
			if len(blocks) == 0 {
				continue
			}
			body.Messages = append(body.Messages, anthropicMessage{Role: message.Role, Content: blocks})
		}
	}
	body.System = strings.Join(system, "\n\n")
	for _, tool := range req.Tools {
		schema := tool.InputSchema
		if schema == nil {
			schema = map[string]interface{}{"type": "object"}
		}
		body.Tools = append(body.Tools, anthropicTool{Name: tool.Name, Description: tool.Description, InputSchema: schema})
	}
	return body
}

func isToolResults(message anthropicMessage) bool {
	for _, block := range message.Content {
		if block.Type != "tool_result" {
			return false
		}
	}
	return len(message.Content) > 0
}
