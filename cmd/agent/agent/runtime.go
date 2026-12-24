// Package agent is the agent runtime loop. It calls only the
// gateway, with the pod's projected token. Everything it reads (the context, model output, tool
// results) is untrusted: it only proposes calls, and the gateway decides each one.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
)

// Exit codes of one run. ExitFailed makes the pod fail, so RunAgent retries it.
const (
	ExitDone   = 0
	ExitFailed = 1
)

// Tool results the runtime makes itself, fed back to the model as a tool message.
const (
	errorInvalidToolName = "invalid_tool_name"
	errorInvalidRequest  = "invalid_request"
)

// toolNamePattern is the only tool name the runtime sends. Any other name is never sent.
var toolNamePattern = regexp.MustCompile(`^[a-z]{1,32}$`)

// Runtime runs one agent until a turn has no tool call or its budget is spent.
type Runtime struct {
	gateway gatewayAPI
	role    string
	agentID string
	context map[string]interface{}
	tools   []contracts.ToolSpec
}

// NewRuntime builds the runtime. rawContext is AGENT_CONTEXT and must be a JSON object. A role outside
// the catalog is an error.
func NewRuntime(gateway gatewayAPI, role, agentID, rawContext string) (*Runtime, error) {
	tools, ok := toolSpecs(role)
	if !ok {
		return nil, fmt.Errorf("agent: role %q is not in the role catalog", role)
	}
	agentContext := map[string]interface{}{}
	if err := json.Unmarshal([]byte(rawContext), &agentContext); err != nil || agentContext == nil {
		return nil, errors.New("agent: AGENT_CONTEXT is not a JSON object")
	}
	return &Runtime{gateway: gateway, role: role, agentID: agentID, context: agentContext, tools: tools}, nil
}

// Run runs the loop and returns the process exit code.
func (r *Runtime) Run(ctx context.Context) int {
	entry := log.Log.For(log.ContextAgent, log.IDs{AgentID: r.agentID})

	state, err := r.gateway.SelfState(ctx)
	if err != nil {
		entry.Errorf("agent state read failed: %v", err)
		return ExitFailed
	}
	history, err := r.initialMessages()
	if err != nil {
		entry.Errorf("agent context encode failed: %v", err)
		return ExitFailed
	}
	for _, recorded := range state.Results {
		if done, _ := recorded.Result[contracts.StepKeyDone].(bool); done {
			entry.Infof("agent already finished at step %d", recorded.Step)
			return ExitDone
		}
		messages, err := decodeMessages(recorded.Result[contracts.StepKeyMessages])
		if err != nil {
			entry.Errorf("agent step %d unreadable: %v", recorded.Step, err)
			return ExitFailed
		}
		history = append(history, messages...)
	}
	step := state.LastCompletedStep + 1
	entry.Infof("agent run starts at step %d", step)

	for {
		resp, err := r.gateway.CompleteModel(ctx, contracts.ModelCompleteRequest{Messages: history, Tools: r.tools})
		if errors.Is(err, errs.ErrBudgetExhausted) {
			return r.finish(ctx, entry, step, map[string]interface{}{
				contracts.StepKeyMessages:       []contracts.Message{},
				contracts.StepKeyDone:           true,
				contracts.StepKeyStopped:        contracts.ReasonBudgetExhausted,
				contracts.StepKeyContent:        "",
				contracts.StepKeyLastToolResult: lastToolResult(history),
			})
		}
		if err != nil {
			entry.Errorf("agent model call failed at step %d: %v", step, err)
			return ExitFailed
		}
		assistant := resp.Message
		assistant.Role = contracts.MessageRoleAssistant
		assistant.ToolCalls = resp.ToolCalls

		if len(resp.ToolCalls) == 0 {
			return r.finish(ctx, entry, step, map[string]interface{}{
				contracts.StepKeyMessages:       []contracts.Message{assistant},
				contracts.StepKeyDone:           true,
				contracts.StepKeyContent:        assistant.Content,
				contracts.StepKeyLastToolResult: lastToolResult(history),
			})
		}

		messages := []contracts.Message{assistant}
		for index, call := range resp.ToolCalls {
			content, err := r.callTool(ctx, step, index, call)
			if err != nil {
				entry.Errorf("agent tool call failed at step %d: %v", step, err)
				return ExitFailed
			}
			messages = append(messages, contracts.Message{
				Role: contracts.MessageRoleTool, ToolCallID: call.ID, Content: content,
			})
		}
		if err := r.gateway.RecordStep(ctx, contracts.RecordStepRequest{
			Step:   step,
			Result: map[string]interface{}{contracts.StepKeyMessages: messages},
		}); err != nil {
			entry.Errorf("agent step %d record failed: %v", step, err)
			return ExitFailed
		}
		history = append(history, messages...)
		step++
	}
}

func (r *Runtime) finish(ctx context.Context, entry logEntry, step int, result map[string]interface{}) int {
	if err := r.gateway.RecordStep(ctx, contracts.RecordStepRequest{Step: step, Result: result}); err != nil {
		entry.Errorf("agent final step %d record failed: %v", step, err)
		return ExitFailed
	}
	if stopped, ok := result[contracts.StepKeyStopped].(string); ok {
		entry.Infof("agent stopped at step %d: %s", step, stopped)
		return ExitDone
	}
	entry.Infof("agent done at step %d", step)
	return ExitDone
}

// logEntry is the part of a logrus entry the runtime uses.
type logEntry interface {
	Infof(format string, args ...interface{})
	Errorf(format string, args ...interface{})
}

// callTool runs one proposed tool call and returns the tool message content. A deny or a refused
// request is a result fed back to the model. Any other failure is an error that ends the run.
func (r *Runtime) callTool(ctx context.Context, step, index int, call contracts.ToolCall) (string, error) {
	if !toolNamePattern.MatchString(call.Name) {
		return encodeResult(map[string]interface{}{"ok": false, "error": errorInvalidToolName})
	}
	args := call.Args
	if args == nil {
		args = map[string]interface{}{}
	}
	var result interface{}
	var err error
	if call.Name == contracts.SpawnToolName {
		role, _ := args["role"].(string)
		spawnContext, _ := args["context"].(map[string]interface{})
		if spawnContext == nil {
			spawnContext = map[string]interface{}{}
		}
		result, err = r.gateway.Spawn(ctx, contracts.SpawnRequest{Role: role, Context: spawnContext})
	} else {
		result, err = r.gateway.CallTool(ctx, call.Name, contracts.ToolCallRequest{
			Args:           args,
			IdempotencyKey: fmt.Sprintf("%s-%d-%d", r.agentID, step, index),
		})
	}
	if deny, ok := asDeny(err); ok {
		return encodeResult(map[string]interface{}{"ok": false, "error": deny.Reason})
	}
	if errors.Is(err, errs.ErrInvalidRequest) {
		return encodeResult(map[string]interface{}{"ok": false, "error": errorInvalidRequest})
	}
	if err != nil {
		return "", err
	}
	return encodeResult(result)
}

func encodeResult(result interface{}) (string, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return "", fmt.Errorf("agent: encode tool result: %w", err)
	}
	return string(raw), nil
}

// initialMessages are the system message naming the role and the catalog, and the user message with
// the context.
func (r *Runtime) initialMessages() ([]contracts.Message, error) {
	raw, err := json.Marshal(r.context)
	if err != nil {
		return nil, err
	}
	return []contracts.Message{
		{Role: contracts.MessageRoleSystem, Content: systemPrompt(r.role)},
		{Role: contracts.MessageRoleUser, Content: string(raw)},
	}, nil
}

// decodeMessages reads the messages of one recorded step. A step without messages adds none.
func decodeMessages(value interface{}) ([]contracts.Message, error) {
	if value == nil {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	messages := []contracts.Message{}
	if err := json.Unmarshal(raw, &messages); err != nil {
		return nil, err
	}
	return messages, nil
}

// lastToolResult is the decoded content of the last tool message in the history, or nil.
func lastToolResult(history []contracts.Message) interface{} {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role != contracts.MessageRoleTool {
			continue
		}
		var result interface{}
		if err := json.Unmarshal([]byte(history[i].Content), &result); err != nil {
			return history[i].Content
		}
		return result
	}
	return nil
}
