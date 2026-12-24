package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/isomnath/durin/contracts"
)

// Redacted replaces every secret value in an agent-visible body.
const Redacted = "[REDACTED]"

// minSecretLength is the shortest SecretStore value the scrubber redacts. Shorter values would redact
// ordinary text.
const minSecretLength = 8

// scrubSecretKeys is the fixed list of SecretStore keys whose values never reach an agent.
var scrubSecretKeys = []string{contracts.SecretMockProviderAPIKey, contracts.SecretAnthropicAPIKey}

// Scrubber is the thin context scrub. It runs on every agent-visible 200 body: it
// replaces every secret value inside any string, map keys included, at any depth, and removes every JSON
// object whose user_id is not the agent's user. The tool calls of a model reply get the redaction only
// (RedactInto), so a proposal reaches the agent unchanged and CheckTool decides it.
type Scrubber struct {
	store SecretStore
}

// NewScrubber builds the scrubber over the SecretStore.
func NewScrubber(store SecretStore) *Scrubber {
	return &Scrubber{store: store}
}

// ScrubInto marshals value, scrubs it for the agent's user and decodes the result into out, which is
// usually a pointer to the same type (a ToolResult, a ModelCompleteResponse, a SpawnResponse).
// When the top-level object itself has another user's user_id, the whole object is removed and out
// gets the decoding of {}: the agent sees nothing of it.
func (scrubber *Scrubber) ScrubInto(value interface{}, userID string, out interface{}) error {
	return scrubber.scrubInto(value, userID, true, out)
}

// stdoutField is the tool result field that carries an executor's stdout (ExecToolResult).
const stdoutField = "stdout"

// ScrubToolResultInto is ScrubInto for a tool result, plus the scrub inside stdout. The python, jq and
// curl executors answer their data as JSON text on stdout, which the string scrub would only redact.
// When stdout parses as a stream of one or more JSON values, each value gets the same scrub as a
// structured result (another user's object is dropped, a top-level one becomes {}) and is re-encoded
// compact, one value per line, keeping a trailing newline. Stdout that does not parse whole stays text
// with its secrets redacted.
func (scrubber *Scrubber) ScrubToolResultInto(result contracts.ToolResult, userID string, out *contracts.ToolResult) error {
	if err := scrubber.ScrubInto(result, userID, out); err != nil {
		return err
	}
	stdout, ok := out.Fields[stdoutField].(string)
	if !ok {
		return nil
	}
	scrubbed, ok, err := scrubber.scrubJSONText(stdout, userID)
	if err != nil {
		return err
	}
	if ok {
		out.Fields[stdoutField] = scrubbed
	}
	return nil
}

// scrubJSONText scrubs text that is a stream of JSON values. ok is false when the text holds no value or
// does not parse whole, and the caller keeps the text as it is.
func (scrubber *Scrubber) scrubJSONText(text, userID string) (string, bool, error) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var values []interface{}
	for {
		var value interface{}
		err := decoder.Decode(&value)
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", false, nil
		}
		values = append(values, value)
	}
	if len(values) == 0 {
		return "", false, nil
	}
	secrets := scrubber.secrets()
	lines := make([]string, 0, len(values))
	for _, value := range values {
		cleaned, keep := scrubValue(value, userID, true, secrets)
		if !keep {
			cleaned = map[string]interface{}{}
		}
		var raw bytes.Buffer
		encoder := json.NewEncoder(&raw)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(cleaned); err != nil {
			return "", false, fmt.Errorf("gateway: scrub stdout re-encode: %w", err)
		}
		lines = append(lines, strings.TrimSuffix(raw.String(), "\n"))
	}
	scrubbed := strings.Join(lines, "\n")
	if strings.HasSuffix(text, "\n") {
		scrubbed += "\n"
	}
	return scrubbed, true, nil
}

// RedactInto is ScrubInto without the other-user drop: it replaces every secret value in every string
// and map key, at any depth, and keeps every object. CompleteModel runs it on the agent's messages and
// tool specs and on the model's tool calls. A proposal naming another user is untrusted input that
// CheckTool denies and audits as cross_user when the agent submits it. Dropping it here would hide the attempt, not prevent it.
func (scrubber *Scrubber) RedactInto(value interface{}, out interface{}) error {
	return scrubber.scrubInto(value, "", false, out)
}

func (scrubber *Scrubber) scrubInto(value interface{}, userID string, dropForeign bool, out interface{}) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("gateway: scrub encode: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var tree interface{}
	if err := decoder.Decode(&tree); err != nil {
		return fmt.Errorf("gateway: scrub decode: %w", err)
	}
	cleaned, keep := scrubValue(tree, userID, dropForeign, scrubber.secrets())
	if !keep {
		cleaned = map[string]interface{}{}
	}
	scrubbed, err := json.Marshal(cleaned)
	if err != nil {
		return fmt.Errorf("gateway: scrub re-encode: %w", err)
	}
	if err := json.Unmarshal(scrubbed, out); err != nil {
		return fmt.Errorf("gateway: scrub re-decode: %w", err)
	}
	return nil
}

// Redact replaces every secret value in text. The gateway runs every logged error string through it, so
// no secret reaches the log stream.
func (scrubber *Scrubber) Redact(text string) string {
	return redact(text, scrubber.secrets())
}

// secrets returns the current redactable values, longest first, so a secret that contains another is
// replaced whole. A key the store cannot read has no value to leak and is skipped.
func (scrubber *Scrubber) secrets() []string {
	values := make([]string, 0, len(scrubSecretKeys))
	for _, key := range scrubSecretKeys {
		value, err := scrubber.store.Get(key)
		if err != nil || len(value) < minSecretLength {
			continue
		}
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	return values
}

// scrubValue returns the scrubbed value and false when dropForeign is set and the value is an object of
// another user.
func scrubValue(value interface{}, userID string, dropForeign bool, secrets []string) (interface{}, bool) {
	switch typed := value.(type) {
	case string:
		return redact(typed, secrets), true
	case []interface{}:
		kept := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			if cleaned, keep := scrubValue(item, userID, dropForeign, secrets); keep {
				kept = append(kept, cleaned)
			}
		}
		return kept, true
	case map[string]interface{}:
		if owner, present := typed[ArgUserID]; present && dropForeign {
			if user, ok := owner.(string); !ok || user != userID {
				return nil, false
			}
		}
		kept := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			if cleaned, keep := scrubValue(item, userID, dropForeign, secrets); keep {
				kept[redact(key, secrets)] = cleaned
			}
		}
		return kept, true
	default:
		return value, true
	}
}

func redact(text string, secrets []string) string {
	for _, secret := range secrets {
		text = strings.ReplaceAll(text, secret, Redacted)
	}
	return text
}
