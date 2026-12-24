package modelrouter

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
)

// Fake models and default values, pinned.
const (
	FakeModelLarge       = "fake-large"
	FakeModelSmall       = "fake-small"
	FakeDefaultTokensIn  = 120
	FakeDefaultTokensOut = 130
	FakeDoneContent      = "fake script done"
	// FakeMaxDelayMS caps delay_ms on a turn or a branch.
	FakeMaxDelayMS = 30000
)

// Fault kinds of MODELROUTER_FAKE_FAULTS.
const (
	FaultRateLimit = "rate_limit"
	FaultOutage    = "outage"
	FaultAll       = "all"
)

var (
	// scriptKeyPattern is the only shape of agent ID or role that is ever looked up.
	scriptKeyPattern = regexp.MustCompile(`^[a-z0-9-]+$`)
	// scriptFilePattern is the only shape of file name that is ever read from the scripts directory.
	scriptFilePattern = regexp.MustCompile(`^[a-z0-9-]+\.yaml$`)
)

// FakeUsage is the usage of one scripted turn.
type FakeUsage struct {
	TokensIn  int `yaml:"tokens_in"`
	TokensOut int `yaml:"tokens_out"`
}

// FakeToolCall is one scripted tool call.
type FakeToolCall struct {
	Name string                 `yaml:"name"`
	Args map[string]interface{} `yaml:"args"`
}

// FakeBranch replaces its turn, its delay included, when IfToolResultContains is a substring of the
// last tool result.
type FakeBranch struct {
	IfToolResultContains string         `yaml:"if_tool_result_contains"`
	Content              string         `yaml:"content"`
	ToolCalls            []FakeToolCall `yaml:"tool_calls"`
	Usage                *FakeUsage     `yaml:"usage"`
	DelayMS              int            `yaml:"delay_ms"`
}

// FakeTurn is one scripted model turn. A nil Usage means the default usage. DelayMS (0 to
// FakeMaxDelayMS, default 0) is how long the fake waits before it answers, a stand-in for a slow model.
type FakeTurn struct {
	Content   string         `yaml:"content"`
	ToolCalls []FakeToolCall `yaml:"tool_calls"`
	Usage     *FakeUsage     `yaml:"usage"`
	DelayMS   int            `yaml:"delay_ms"`
	Branches  []FakeBranch   `yaml:"branches"`
}

// FakeScript is one script file. After the last turn the last turn repeats when RepeatLast is true,
// else the done turn answers.
//
// A script with MatchAgent is a pattern script. It is not looked up by its file name. It plays for every
// agent ID that its regular expression matches and that has no script of its own. Each named group of
// the expression, such as (?P<order>[0-9]+), fills the placeholder ${order} in the content and in every
// string of the tool call arguments. One set of files can so script many refunds of the same shape.
type FakeScript struct {
	RepeatLast bool       `yaml:"repeat_last"`
	MatchAgent string     `yaml:"match_agent"`
	Turns      []FakeTurn `yaml:"turns"`

	match *regexp.Regexp
}

// FakeScripts maps a script key (an agent ID or a role) to its script.
type FakeScripts map[string]FakeScript

// FakeFaults maps an agent ID to a fault kind.
type FakeFaults map[string]string

// LoadFakeScripts reads every <key>.yaml at the top level of dir (MODELROUTER_FAKE_SCRIPTS_DIR) once.
// Only names matching ^[a-z0-9-]+\.yaml$ are read, so the ..data entries are skipped. A symlinked entry
// is followed only when it resolves inside dir, which keeps the ConfigMap layout working and refuses a
// link anywhere else. A missing directory means no scripts. A file that does not parse, or has an
// unknown field, is an error that names only the entry's path.
func LoadFakeScripts(dir string) (FakeScripts, error) {
	scripts := FakeScripts{}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		log.Log.For(log.ContextModelRouter, log.IDs{}).Infof("fake scripts directory %s is absent, no scripts loaded", dir)
		return scripts, nil
	}
	if err != nil {
		return nil, fmt.Errorf("modelrouter: read fake scripts directory %s: %w", dir, err)
	}
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("modelrouter: resolve fake scripts directory %s", dir)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !scriptFilePattern.MatchString(name) {
			continue
		}
		script, err := loadFakeScript(root, filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		scripts[strings.TrimSuffix(name, ".yaml")] = script
	}
	return scripts, nil
}

// loadFakeScript reads the entry at path after resolving it, and only when it resolves under root, the
// resolved scripts directory. No error quotes the link target or the file content, so a value in a
// script never reaches a log line.
func loadFakeScript(root, path string) (FakeScript, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return FakeScript{}, fmt.Errorf("modelrouter: fake script %s does not resolve", path)
	}
	if !insideDir(root, resolved) {
		return FakeScript{}, fmt.Errorf("modelrouter: fake script %s resolves outside the scripts directory", path)
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return FakeScript{}, fmt.Errorf("modelrouter: fake script %s cannot be read", path)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	var script FakeScript
	if err := decoder.Decode(&script); err != nil {
		return FakeScript{}, fmt.Errorf("modelrouter: fake script %s does not parse", path)
	}
	if script.MatchAgent != "" {
		match, err := regexp.Compile(script.MatchAgent)
		if err != nil {
			return FakeScript{}, fmt.Errorf("modelrouter: fake script %s has a match_agent that does not compile", path)
		}
		script.match = match
	}
	for i, turn := range script.Turns {
		if !validDelay(turn.DelayMS) {
			return FakeScript{}, fmt.Errorf("modelrouter: fake script %s turn %d has delay_ms outside 0 to %d",
				path, i+1, FakeMaxDelayMS)
		}
		for _, branch := range turn.Branches {
			if branch.IfToolResultContains == "" {
				return FakeScript{}, fmt.Errorf("modelrouter: fake script %s turn %d has a branch without if_tool_result_contains",
					path, i+1)
			}
			if !validDelay(branch.DelayMS) {
				return FakeScript{}, fmt.Errorf("modelrouter: fake script %s turn %d has a branch with delay_ms outside 0 to %d",
					path, i+1, FakeMaxDelayMS)
			}
		}
	}
	return script, nil
}

func validDelay(delayMS int) bool {
	return delayMS >= 0 && delayMS <= FakeMaxDelayMS
}

// insideDir reports whether path sits under root. Both are already resolved. A name such as
// ..2026_12_19/refund.yaml is inside, a sibling such as <root>-evil is not.
func insideDir(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ParseFakeFaults parses MODELROUTER_FAKE_FAULTS, "<agent_id>=<kind>" joined by commas. An empty value
// means no faults. A malformed entry, a repeated agent or an unknown kind is an error, and so is any
// value when environment is not exactly local or test.
func ParseFakeFaults(spec, environment string) (FakeFaults, error) {
	faults := FakeFaults{}
	if strings.TrimSpace(spec) == "" {
		return faults, nil
	}
	if !testOnlyEnvironment(environment) {
		return nil, fmt.Errorf("modelrouter: MODELROUTER_FAKE_FAULTS is set in APP_ENVIRONMENT %q, allowed only in local or test",
			environment)
	}
	for _, entry := range strings.Split(spec, ",") {
		parts := strings.Split(strings.TrimSpace(entry), "=")
		if len(parts) != 2 || parts[0] == "" {
			return nil, fmt.Errorf("modelrouter: MODELROUTER_FAKE_FAULTS entry %q is not <agent_id>=<kind>", entry)
		}
		agentID, kind := parts[0], parts[1]
		if kind != FaultRateLimit && kind != FaultOutage && kind != FaultAll {
			return nil, fmt.Errorf("modelrouter: MODELROUTER_FAKE_FAULTS kind %q is not rate_limit, outage or all", kind)
		}
		if _, seen := faults[agentID]; seen {
			return nil, fmt.Errorf("modelrouter: MODELROUTER_FAKE_FAULTS names agent %q twice", agentID)
		}
		faults[agentID] = kind
	}
	return faults, nil
}

// FakeProvider plays scripted turns. One implementation serves the names fake and
// fake-secondary. It keeps no state between calls.
type FakeProvider struct {
	name    string
	scripts FakeScripts
	faults  FakeFaults
	// patterns holds the keys of the pattern scripts, sorted, so the first match is always the same one.
	patterns []string
}

// NewFakeProvider builds a fake named fake or fake-secondary.
func NewFakeProvider(name string, scripts FakeScripts, faults FakeFaults) (*FakeProvider, error) {
	if name != ProviderFake && name != ProviderFakeSecondary {
		return nil, fmt.Errorf("modelrouter: %q is not a fake provider name", name)
	}
	if scripts == nil {
		scripts = FakeScripts{}
	}
	if faults == nil {
		faults = FakeFaults{}
	}
	patterns := make([]string, 0)
	for key, script := range scripts {
		if script.match != nil {
			patterns = append(patterns, key)
		}
	}
	sort.Strings(patterns)
	return &FakeProvider{name: name, scripts: scripts, faults: faults, patterns: patterns}, nil
}

// Name returns fake or fake-secondary.
func (provider *FakeProvider) Name() string {
	return provider.name
}

// Complete answers the next scripted turn for the request's history, or the default turn. A turn with
// delay_ms waits that long first. A cancel or deadline during the wait returns at once with an error
// that wraps ErrProviderUnavailable and the context error, so the gateway settles zero.
func (provider *FakeProvider) Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error) {
	model, err := tierModel(provider.name, req.Tier, FakeModelLarge, FakeModelSmall)
	if err != nil {
		return contracts.ModelResponse{}, err
	}
	if err := provider.fault(req.AgentID); err != nil {
		return contracts.ModelResponse{}, err
	}
	if ctx.Err() != nil {
		return contracts.ModelResponse{}, unavailable(provider.name, "timed out")
	}

	index := assistantCount(req.Messages)
	content, calls, usage, delayMS := provider.turn(req, model, index)
	if err := provider.wait(ctx, delayMS); err != nil {
		return contracts.ModelResponse{}, err
	}
	if req.MaxTokens > 0 && usage.TokensOut > req.MaxTokens {
		usage.TokensOut = req.MaxTokens
	}
	toolCalls := make([]contracts.ToolCall, 0, len(calls))
	for i, call := range calls {
		toolCalls = append(toolCalls, contracts.ToolCall{
			ID:   fmt.Sprintf("fake-%d-%d", index+1, i+1),
			Name: call.Name,
			Args: copyArgs(call.Args),
		})
	}
	return contracts.ModelResponse{
		Provider:  provider.name,
		Model:     model,
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: content},
		ToolCalls: toolCalls,
		Usage:     contracts.Usage{TokensIn: usage.TokensIn, TokensOut: usage.TokensOut, CostUSD: 0},
	}, nil
}

func (provider *FakeProvider) fault(agentID string) error {
	switch kind := provider.faults[agentID]; {
	case kind == FaultAll:
		return unavailable(provider.name, "fault injected")
	case provider.name != ProviderFake:
		return nil
	case kind == FaultRateLimit:
		return fmt.Errorf("%w: %s fault injected", errs.ErrRateLimited, provider.name)
	case kind == FaultOutage:
		return unavailable(provider.name, "fault injected")
	}
	return nil
}

// wait sleeps delayMS milliseconds, or less when ctx ends first.
func (provider *FakeProvider) wait(ctx context.Context, delayMS int) error {
	if delayMS <= 0 {
		return nil
	}
	timer := time.NewTimer(time.Duration(delayMS) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%w: %s timed out: %w", errs.ErrProviderUnavailable, provider.name, ctx.Err())
	}
}

// turn picks the content, tool calls, usage and delay for turn index of the request's script.
func (provider *FakeProvider) turn(req contracts.ModelRequest, model string, index int) (string, []FakeToolCall, FakeUsage, int) {
	script, fill, ok := provider.script(req)
	if !ok {
		return fmt.Sprintf("fake reply provider=%s model=%s", provider.name, model), nil, defaultUsage(nil), 0
	}
	var turn FakeTurn
	switch {
	case index < len(script.Turns):
		turn = script.Turns[index]
	case script.RepeatLast && len(script.Turns) > 0:
		turn = script.Turns[len(script.Turns)-1]
	default:
		return FakeDoneContent, nil, defaultUsage(nil), 0
	}
	if result, ok := lastToolResult(req.Messages); ok {
		for _, branch := range turn.Branches {
			if strings.Contains(result, branch.IfToolResultContains) {
				return fillString(fill, branch.Content), fillCalls(fill, branch.ToolCalls), defaultUsage(branch.Usage), branch.DelayMS
			}
		}
	}
	return fillString(fill, turn.Content), fillCalls(fill, turn.ToolCalls), defaultUsage(turn.Usage), turn.DelayMS
}

// script looks up the agent's own script, then the first pattern script that matches the agent ID, then
// its role's. A key outside ^[a-z0-9-]+$ is never looked up. fill is nil except for a pattern script,
// where it replaces each ${group} placeholder by what the group matched.
func (provider *FakeProvider) script(req contracts.ModelRequest) (script FakeScript, fill *strings.Replacer, ok bool) {
	agentKey := scriptKeyPattern.MatchString(req.AgentID)
	if agentKey {
		if script, ok := provider.scripts[req.AgentID]; ok && script.match == nil {
			return script, nil, true
		}
		for _, key := range provider.patterns {
			pattern := provider.scripts[key]
			groups := pattern.match.FindStringSubmatch(req.AgentID)
			if groups == nil {
				continue
			}
			pairs := make([]string, 0, 2*len(groups))
			for i, name := range pattern.match.SubexpNames() {
				if name != "" {
					pairs = append(pairs, "${"+name+"}", groups[i])
				}
			}
			return pattern, strings.NewReplacer(pairs...), true
		}
	}
	if scriptKeyPattern.MatchString(req.Role) {
		if script, ok := provider.scripts[req.Role]; ok && script.match == nil {
			return script, nil, true
		}
	}
	return FakeScript{}, nil, false
}

// fillString replaces the placeholders of a pattern script in one string. A nil fill changes nothing.
func fillString(fill *strings.Replacer, text string) string {
	if fill == nil {
		return text
	}
	return fill.Replace(text)
}

// fillCalls returns the tool calls with the placeholders replaced in every string argument, at any
// depth. A nil fill returns the calls as they are. The script's own calls are never changed.
func fillCalls(fill *strings.Replacer, calls []FakeToolCall) []FakeToolCall {
	if fill == nil {
		return calls
	}
	out := make([]FakeToolCall, 0, len(calls))
	for _, call := range calls {
		args, _ := fillValue(fill, call.Args).(map[string]interface{})
		out = append(out, FakeToolCall{Name: call.Name, Args: args})
	}
	return out
}

func fillValue(fill *strings.Replacer, value interface{}) interface{} {
	switch typed := value.(type) {
	case string:
		return fill.Replace(typed)
	case map[string]interface{}:
		out := make(map[string]interface{}, len(typed))
		for key, item := range typed {
			out[key] = fillValue(fill, item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(typed))
		for _, item := range typed {
			out = append(out, fillValue(fill, item))
		}
		return out
	default:
		return value
	}
}

func defaultUsage(usage *FakeUsage) FakeUsage {
	if usage == nil {
		return FakeUsage{TokensIn: FakeDefaultTokensIn, TokensOut: FakeDefaultTokensOut}
	}
	return *usage
}

func assistantCount(messages []contracts.Message) int {
	count := 0
	for _, message := range messages {
		if message.Role == contracts.MessageRoleAssistant {
			count++
		}
	}
	return count
}

func lastToolResult(messages []contracts.Message) (string, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == contracts.MessageRoleTool {
			return messages[i].Content, true
		}
	}
	return "", false
}

// copyArgs deep-copies scripted args, so a caller that changes a response never changes the script.
func copyArgs(args map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(args))
	for key, value := range args {
		out[key] = copyValue(value)
	}
	return out
}

func copyValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		return copyArgs(typed)
	case []interface{}:
		out := make([]interface{}, len(typed))
		for i, item := range typed {
			out[i] = copyValue(item)
		}
		return out
	default:
		return value
	}
}
