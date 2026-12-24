package contracts

import "encoding/json"

// Message roles in a model conversation.
const (
	MessageRoleSystem    = "system"
	MessageRoleUser      = "user"
	MessageRoleAssistant = "assistant"
	MessageRoleTool      = "tool"
)

// MessageRoles lists every message role, equal to the Message role enum in api/gateway-api.yaml.
var MessageRoles = []string{MessageRoleSystem, MessageRoleUser, MessageRoleAssistant, MessageRoleTool}

// Message is one turn of a model conversation, in the request messages and as the response message.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

// ToolSpec describes one tool the model may call. InputSchema is a JSON Schema object.
type ToolSpec struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"input_schema"`
}

// ToolCall is one tool call the model emitted. Args is free-form per tool.
type ToolCall struct {
	ID   string                 `json:"id"`
	Name string                 `json:"name"`
	Args map[string]interface{} `json:"args"`
}

// Usage is the token and cost charge of one model call.
type Usage struct {
	TokensIn  int     `json:"tokens_in"`
	TokensOut int     `json:"tokens_out"`
	CostUSD   float64 `json:"cost_usd"`
}

// ModelCompleteRequest is the body of POST /v1/model/complete.
type ModelCompleteRequest struct {
	Messages []Message  `json:"messages"`
	Tools    []ToolSpec `json:"tools"`
}

// ModelCompleteResponse is the 200 data of POST /v1/model/complete.
// ToolCalls is authoritative. Message.ToolCalls stays nil in a response, so it is omitted.
type ModelCompleteResponse struct {
	Message   Message    `json:"message"`
	ToolCalls []ToolCall `json:"tool_calls"`
	Usage     Usage      `json:"usage"`
}

// ToolCallRequest is the body of POST /v1/tools/{tool}/call. Args is free-form per tool.
// For a payout the gateway sets the provider Idempotency-Key to the verified workflow ID and ignores
// IdempotencyKey.
type ToolCallRequest struct {
	Args           map[string]interface{} `json:"args"`
	IdempotencyKey string                 `json:"idempotency_key"`
}

// ToolCallResponse is the 200 data of POST /v1/tools/{tool}/call, after scrubbing.
type ToolCallResponse struct {
	Result ToolResult `json:"result"`
}

// ToolResult is the result object of a tool call. OK false with Error set is a tool that ran and failed.
// Fields holds the free-form result fields, written next to ok and error on the wire.
type ToolResult struct {
	OK     bool
	Error  string
	Fields map[string]interface{}
}

// MarshalJSON writes ok, error when set, and every free-form field as one flat object.
// The ok and error keys always win over a free-form field of the same name.
func (r ToolResult) MarshalJSON() ([]byte, error) {
	out := make(map[string]interface{}, len(r.Fields)+2)
	for key, value := range r.Fields {
		out[key] = value
	}
	out["ok"] = r.OK
	delete(out, "error")
	if r.Error != "" {
		out["error"] = r.Error
	}
	return json.Marshal(out)
}

// UnmarshalJSON reads ok and error into their fields and keeps every other key in Fields.
func (r *ToolResult) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	result := ToolResult{}
	if value, ok := raw["ok"]; ok {
		if err := json.Unmarshal(value, &result.OK); err != nil {
			return err
		}
		delete(raw, "ok")
	}
	if value, ok := raw["error"]; ok {
		if err := json.Unmarshal(value, &result.Error); err != nil {
			return err
		}
		delete(raw, "error")
	}
	if len(raw) > 0 {
		result.Fields = make(map[string]interface{}, len(raw))
		for key, value := range raw {
			var field interface{}
			if err := json.Unmarshal(value, &field); err != nil {
				return err
			}
			result.Fields[key] = field
		}
	}
	*r = result
	return nil
}

// SpawnRequest is the body of POST /v1/agents/spawn. Role is any string on the wire. A role the caller
// may not spawn, or one outside the catalog, is a 403 spawn_not_allowed from the gateway.
type SpawnRequest struct {
	Role    string                 `json:"role"`
	Context map[string]interface{} `json:"context"`
}

// SpawnResponse is the 200 data of POST /v1/agents/spawn, returned when the sub-agent finishes.
type SpawnResponse struct {
	AgentID string                 `json:"agent_id"`
	Result  map[string]interface{} `json:"result"`
}

// SelfStateResponse is the 200 data of GET /v1/agents/self/state. LastCompletedStep 0 means no step yet.
type SelfStateResponse struct {
	LastCompletedStep int          `json:"last_completed_step"`
	Results           []StepResult `json:"results"`
}

// StepResult is one recorded step result in SelfStateResponse.
type StepResult struct {
	Step   int                    `json:"step"`
	Result map[string]interface{} `json:"result"`
}

// RecordStepRequest is the body of POST /v1/agents/self/steps. Step starts at 1.
type RecordStepRequest struct {
	Step   int                    `json:"step"`
	Result map[string]interface{} `json:"result"`
}
