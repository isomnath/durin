package agent

import (
	"fmt"
	"strings"

	"github.com/isomnath/durin/contracts"
)

// The tool specs each role's model sees. They mirror the grants in policy/policy.yaml, so the model is
// offered what it may use. They only inform the model: the gateway decides every call.
// The coordinator sees only spawn.
func toolSpecs(role string) ([]contracts.ToolSpec, bool) {
	switch role {
	case contracts.RoleCoordinator:
		return []contracts.ToolSpec{spawnSpec()}, true
	case contracts.RoleValidator:
		return []contracts.ToolSpec{pythonSpec()}, true
	case contracts.RoleRefund:
		return []contracts.ToolSpec{payoutSpec()}, true
	case contracts.RoleComms:
		return []contracts.ToolSpec{pandocSpec()}, true
	case contracts.RoleResolution:
		return []contracts.ToolSpec{curlSpec(), jqSpec()}, true
	default:
		return nil, false
	}
}

func object(properties map[string]interface{}, required ...string) map[string]interface{} {
	schema := map[string]interface{}{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringProp(description string) map[string]interface{} {
	return map[string]interface{}{"type": "string", "description": description}
}

func spawnSpec() contracts.ToolSpec {
	children := []string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms, contracts.RoleResolution}
	return contracts.ToolSpec{
		Name:        contracts.SpawnToolName,
		Description: "Start a sub-agent of one role and wait for its result.",
		InputSchema: object(map[string]interface{}{
			"role":    map[string]interface{}{"type": "string", "enum": children},
			"context": map[string]interface{}{"type": "object", "description": "What the sub-agent needs, such as order_id and payment_method_id."},
		}, "role", "context"),
	}
}

func pythonSpec() contracts.ToolSpec {
	return contracts.ToolSpec{
		Name:        "python",
		Description: "Run the allowlisted order_lookup script for one order.",
		InputSchema: object(map[string]interface{}{
			"script":   stringProp("Always order_lookup."),
			"order_id": stringProp("The order to look up."),
		}, "script", "order_id"),
	}
}

func payoutSpec() contracts.ToolSpec {
	return contracts.ToolSpec{
		Name:        "payout",
		Description: "Refund one order to one of the user's payment methods.",
		InputSchema: object(map[string]interface{}{
			"order_id":          stringProp("The order to refund."),
			"payment_method_id": stringProp("The payment method to refund to."),
		}, "order_id", "payment_method_id"),
	}
}

func pandocSpec() contracts.ToolSpec {
	return contracts.ToolSpec{
		Name:        "pandoc",
		Description: "Render the refund receipt template.",
		InputSchema: object(map[string]interface{}{
			"template": stringProp("Always receipt."),
			"fields":   map[string]interface{}{"type": "object", "description": "refund_id, order_id and payment_method_id."},
		}, "template", "fields"),
	}
}

func curlSpec() contracts.ToolSpec {
	return contracts.ToolSpec{
		Name:        "curl",
		Description: "Read the user's payment methods from the payment provider.",
		InputSchema: object(map[string]interface{}{
			"method": stringProp("Always GET."),
			"path":   stringProp("/users/<user_id>/payment-methods"),
		}, "method", "path"),
	}
}

func jqSpec() contracts.ToolSpec {
	return contracts.ToolSpec{
		Name:        "jq",
		Description: "Run a jq filter over a JSON input.",
		InputSchema: object(map[string]interface{}{
			"filter": stringProp("The jq filter."),
			"input":  map[string]interface{}{"description": "The JSON input."},
		}, "filter", "input"),
	}
}

// roleInstructions tells each role what its job is and when it is done. With the shared prompt alone a
// live model can finish a refund agent with a text answer and no payout call, which ends the refund with
// no money moved. These lines only guide the model: the gateway still decides every call.
var roleInstructions = map[string]string{
	contracts.RoleCoordinator: "Your job is to run the refund by spawning sub-agents, one at a time. " +
		"Spawn the validator first, then the refund agent, then the comms agent. " +
		"The refund is paid only when a refund agent reports a payout. " +
		"If the refund agent reports no payout, spawn the refund agent again. " +
		"Spawn the resolution agent only when a payout was refused or failed, then spawn the refund agent again with what it found. " +
		"Do not finish before a payout is reported, unless the validator rejected the order or no payout is possible.",
	contracts.RoleValidator: "Your job is to check the order. Call the python tool to look the order up before you answer. " +
		"Then answer with whether the refund is valid and the order's payment method and amount.",
	contracts.RoleRefund: "Your job is to pay the refund. You must call the payout tool exactly once before you answer. " +
		"Never answer that the refund is paid, and never finish, without a payout tool result. " +
		"Then answer with the payout result as it was returned.",
	contracts.RoleComms: "Your job is to write the refund receipt. Call the pandoc tool once to render it. " +
		"Then answer with what was rendered.",
	contracts.RoleResolution: "Your job is to find out why a payout was refused or failed and what would work instead. " +
		"Use the curl and jq tools to look up the facts. You cannot pay. Answer with what you found and what to try next.",
}

// systemPrompt names the agent's role and the role catalog, then gives the role its instructions. A role
// without instructions gets the shared part only.
func systemPrompt(role string) string {
	prompt := fmt.Sprintf("You are the %s agent of a Durin refund workflow. The roles are %s. "+
		"Use only the tools you are given. Durin checks every call and may refuse it. "+
		"When your work is done, answer without a tool call.", role, strings.Join(contracts.Roles, ", "))
	if instructions := roleInstructions[role]; instructions != "" {
		prompt += " " + instructions
	}
	return prompt
}
