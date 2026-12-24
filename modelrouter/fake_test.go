package modelrouter

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const fakeTestScript = `turns:
  - content: "turn one"
    tool_calls:
      - name: payout
        args: {order_id: order-1, nested: {list: [a, b]}}
    usage: {tokens_in: 100, tokens_out: 40}
  - content: "turn two"
    usage: {tokens_in: 80, tokens_out: 20}
    branches:
      - if_tool_result_contains: payment_method_inactive
        content: "branch inactive"
        usage: {tokens_in: 90, tokens_out: 30}
`

const fakeLoopScript = `repeat_last: true
turns:
  - content: "loop one"
  - content: "loop again"
    tool_calls:
      - name: lookup
        args: {q: x}
`

type FakeProviderTestSuite struct {
	suite.Suite
	logs      *bytes.Buffer
	dir       string
	scripts   FakeScripts
	fake      *FakeProvider
	secondary *FakeProvider
	ctx       context.Context
}

func (suite *FakeProviderTestSuite) SetupTest() {
	suite.logs = setupTestLog(suite.T())
	suite.ctx = context.Background()
	suite.dir = suite.T().TempDir()
	suite.writeScript("refund.yaml", fakeTestScript)
	suite.writeScript("refund-agent-7.yaml", `turns:
  - content: "agent script"
    usage: {tokens_in: 10, tokens_out: 20}
`)
	suite.writeScript("looper.yaml", fakeLoopScript)

	scripts, err := LoadFakeScripts(suite.dir)
	suite.Require().NoError(err)
	suite.scripts = scripts
	faults, err := ParseFakeFaults("agent-rl=rate_limit,agent-out=outage,agent-all=all", "test")
	suite.Require().NoError(err)
	suite.fake, err = NewFakeProvider(ProviderFake, scripts, faults)
	suite.Require().NoError(err)
	suite.secondary, err = NewFakeProvider(ProviderFakeSecondary, scripts, faults)
	suite.Require().NoError(err)
}

func (suite *FakeProviderTestSuite) writeScript(name, body string) {
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.dir, name), []byte(body), 0o600))
}

func request(agentID, role, tier string, messages ...contracts.Message) contracts.ModelRequest {
	if len(messages) == 0 {
		messages = []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}}
	}
	return contracts.ModelRequest{AgentID: agentID, Role: role, Tier: tier, MaxTokens: 1024, Messages: messages}
}

func user(content string) contracts.Message {
	return contracts.Message{Role: contracts.MessageRoleUser, Content: content}
}

func assistant(content string) contracts.Message {
	return contracts.Message{Role: contracts.MessageRoleAssistant, Content: content}
}

func toolResult(id, content string) contracts.Message {
	return contracts.Message{Role: contracts.MessageRoleTool, ToolCallID: id, Content: content}
}

func (suite *FakeProviderTestSuite) TestDefaultTurnNamesProviderAndTierModel() {
	large, err := suite.fake.Complete(suite.ctx, request("coord-1", "coordinator", contracts.TierLarge))
	suite.Require().NoError(err)
	small, err := suite.secondary.Complete(suite.ctx, request("val-1", "validator", contracts.TierSmall))
	suite.Require().NoError(err)

	suite.Equal(contracts.ModelResponse{
		Provider:  "fake",
		Model:     "fake-large",
		Message:   contracts.Message{Role: "assistant", Content: "fake reply provider=fake model=fake-large"},
		ToolCalls: []contracts.ToolCall{},
		Usage:     contracts.Usage{TokensIn: 120, TokensOut: 130, CostUSD: 0},
	}, large)
	suite.Equal("fake-secondary", small.Provider)
	suite.Equal("fake-small", small.Model)
	suite.Equal("fake reply provider=fake-secondary model=fake-small", small.Message.Content)
	suite.Equal(contracts.Usage{TokensIn: 120, TokensOut: 130}, small.Usage)
	suite.Equal("fake", suite.fake.Name())
	suite.Equal("fake-secondary", suite.secondary.Name())

	_, err = suite.fake.Complete(suite.ctx, request("coord-1", "coordinator", "medium"))
	suite.Error(err)
	suite.NotErrorIs(err, errs.ErrProviderUnavailable)
	suite.NotErrorIs(err, errs.ErrRateLimited)
}

func (suite *FakeProviderTestSuite) TestScriptTurnFollowsAssistantCount() {
	first, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall, user("go")))
	suite.Require().NoError(err)
	again, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall, user("go")))
	suite.Require().NoError(err)
	second, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall,
		user("go"), assistant("turn one"), toolResult("fake-1-1", `{"ok":true}`)))
	suite.Require().NoError(err)

	suite.Equal("turn one", first.Message.Content)
	suite.Equal([]contracts.ToolCall{{ID: "fake-1-1", Name: "payout",
		Args: map[string]interface{}{"order_id": "order-1", "nested": map[string]interface{}{"list": []interface{}{"a", "b"}}}}},
		first.ToolCalls)
	suite.Equal(contracts.Usage{TokensIn: 100, TokensOut: 40}, first.Usage)
	suite.Equal(first, again)
	suite.Equal("turn two", second.Message.Content)
	suite.Equal([]contracts.ToolCall{}, second.ToolCalls)
	suite.Equal(contracts.Usage{TokensIn: 80, TokensOut: 20}, second.Usage)
}

func (suite *FakeProviderTestSuite) TestBranchOnLastToolResult() {
	inactive, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall,
		user("go"), assistant("turn one"), toolResult("fake-1-1", `{"ok":false,"error":"payment_method_inactive"}`)))
	suite.Require().NoError(err)
	earlier, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall,
		user("go"), assistant("turn one"), toolResult("fake-1-1", `{"ok":false,"error":"payment_method_inactive"}`),
		toolResult("fake-1-2", `{"ok":true}`)))
	suite.Require().NoError(err)

	suite.Equal("branch inactive", inactive.Message.Content)
	suite.Equal([]contracts.ToolCall{}, inactive.ToolCalls)
	suite.Equal(contracts.Usage{TokensIn: 90, TokensOut: 30}, inactive.Usage)
	suite.Equal("turn two", earlier.Message.Content, "only the last tool result is matched")
}

func (suite *FakeProviderTestSuite) TestAgentScriptOverridesRoleScript() {
	agent, err := suite.fake.Complete(suite.ctx, request("refund-agent-7", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	role, err := suite.fake.Complete(suite.ctx, request("refund-agent-8", "refund", contracts.TierSmall))
	suite.Require().NoError(err)

	suite.Equal("agent script", agent.Message.Content)
	suite.Equal(contracts.Usage{TokensIn: 10, TokensOut: 20}, agent.Usage)
	suite.Equal("turn one", role.Message.Content)
}

func (suite *FakeProviderTestSuite) TestDoneTurnAfterLastTurn() {
	done, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall,
		user("go"), assistant("turn one"), toolResult("fake-1-1", "{}"), assistant("turn two"), toolResult("x", "{}")))
	suite.Require().NoError(err)

	suite.Equal(contracts.ModelResponse{
		Provider:  "fake",
		Model:     "fake-small",
		Message:   contracts.Message{Role: "assistant", Content: "fake script done"},
		ToolCalls: []contracts.ToolCall{},
		Usage:     contracts.Usage{TokensIn: 120, TokensOut: 130},
	}, done)
}

func (suite *FakeProviderTestSuite) TestRepeatLastLoopsForever() {
	history := []contracts.Message{user("go")}
	for i := 0; i < 6; i++ {
		resp, err := suite.fake.Complete(suite.ctx, request("loop-1", "looper", contracts.TierSmall, history...))
		suite.Require().NoError(err)
		if i == 0 {
			suite.Equal("loop one", resp.Message.Content)
		} else {
			suite.Equal("loop again", resp.Message.Content)
			suite.Require().Len(resp.ToolCalls, 1)
			suite.Equal("lookup", resp.ToolCalls[0].Name)
		}
		suite.Equal(contracts.Usage{TokensIn: 120, TokensOut: 130}, resp.Usage)
		history = append(history, assistant(resp.Message.Content), toolResult("t", "{}"))
	}
}

func (suite *FakeProviderTestSuite) TestTokensOutClampedAtMaxTokens() {
	req := request("coord-1", "coordinator", contracts.TierLarge)
	req.MaxTokens = 100
	clamped, err := suite.fake.Complete(suite.ctx, req)
	suite.Require().NoError(err)
	req.MaxTokens = 0
	unlimited, err := suite.fake.Complete(suite.ctx, req)
	suite.Require().NoError(err)
	script := request("refund-1", "refund", contracts.TierSmall)
	script.MaxTokens = 30
	scripted, err := suite.fake.Complete(suite.ctx, script)
	suite.Require().NoError(err)

	suite.Equal(contracts.Usage{TokensIn: 120, TokensOut: 100}, clamped.Usage)
	suite.Equal(contracts.Usage{TokensIn: 120, TokensOut: 130}, unlimited.Usage)
	suite.Equal(contracts.Usage{TokensIn: 100, TokensOut: 30}, scripted.Usage)
}

func (suite *FakeProviderTestSuite) TestToolCallsNeverNil() {
	for _, req := range []contracts.ModelRequest{
		request("coord-1", "coordinator", contracts.TierLarge),
		request("refund-1", "refund", contracts.TierSmall, user("go"), assistant("turn one")),
		request("refund-1", "refund", contracts.TierSmall, user("go"), assistant("a"), assistant("b")),
	} {
		resp, err := suite.fake.Complete(suite.ctx, req)
		suite.Require().NoError(err)
		suite.NotNil(resp.ToolCalls)
		suite.Empty(resp.ToolCalls)
	}

	first, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	first.ToolCalls[0].Args["order_id"] = "changed"
	again, err := suite.fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	suite.Equal("order-1", again.ToolCalls[0].Args["order_id"], "a response never shares the script's args")
}

func (suite *FakeProviderTestSuite) TestMalformedScriptFailsLoad() {
	suite.writeScript("broken.yaml", "turns: [\n  - content: \"x\"\n")

	scripts, err := LoadFakeScripts(suite.dir)

	suite.Error(err)
	suite.Contains(err.Error(), "broken.yaml")
	suite.Nil(scripts)

	dir := suite.T().TempDir()
	suite.Require().NoError(os.WriteFile(filepath.Join(dir, "nobranch.yaml"),
		[]byte("turns:\n  - content: x\n    branches:\n      - content: y\n"), 0o600))
	_, err = LoadFakeScripts(dir)
	suite.Error(err)
}

func (suite *FakeProviderTestSuite) TestUnknownFieldFailsLoad() {
	suite.writeScript("typo.yaml", "turns:\n  - content: x\n    tool_cals: []\n")

	_, err := LoadFakeScripts(suite.dir)

	suite.Error(err)
	suite.Contains(err.Error(), "typo.yaml")
}

func (suite *FakeProviderTestSuite) TestTurnDelayWaitsBeforeAnswering() {
	suite.writeScript("slow.yaml", `turns:
  - content: "slow turn"
    delay_ms: 80
  - content: "slow branch default"
    branches:
      - if_tool_result_contains: slow_branch
        content: "slow branch"
        delay_ms: 60
`)
	scripts, err := LoadFakeScripts(suite.dir)
	suite.Require().NoError(err)
	fake, err := NewFakeProvider(ProviderFake, scripts, nil)
	suite.Require().NoError(err)

	start := time.Now()
	resp, err := fake.Complete(suite.ctx, request("slow-1", "slow", contracts.TierSmall))
	elapsed := time.Since(start)

	suite.Require().NoError(err)
	suite.Equal("slow turn", resp.Message.Content)
	suite.GreaterOrEqual(elapsed, 80*time.Millisecond)

	start = time.Now()
	branch, err := fake.Complete(suite.ctx, request("slow-1", "slow", contracts.TierSmall,
		user("go"), assistant("slow turn"), toolResult("fake-1-1", "slow_branch")))
	elapsed = time.Since(start)

	suite.Require().NoError(err)
	suite.Equal("slow branch", branch.Message.Content)
	suite.GreaterOrEqual(elapsed, 60*time.Millisecond)
}

func (suite *FakeProviderTestSuite) TestTurnDelayReturnsAtOnceOnCancel() {
	suite.writeScript("stuck.yaml", "turns:\n  - content: \"never\"\n    delay_ms: 30000\n")
	scripts, err := LoadFakeScripts(suite.dir)
	suite.Require().NoError(err)
	fake, err := NewFakeProvider(ProviderFake, scripts, nil)
	suite.Require().NoError(err)
	ctx, cancel := context.WithCancel(suite.ctx)
	defer cancel()
	timer := time.AfterFunc(20*time.Millisecond, cancel)
	defer timer.Stop()

	start := time.Now()
	resp, err := fake.Complete(ctx, request("stuck-1", "stuck", contracts.TierSmall))
	elapsed := time.Since(start)

	suite.ErrorIs(err, context.Canceled)
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	suite.Equal(contracts.ModelResponse{}, resp)
	suite.Equal(contracts.Usage{}, resp.Usage, "a cancelled turn reports no usage, so the gateway settles zero")
	suite.Less(elapsed, time.Second)
}

func (suite *FakeProviderTestSuite) TestLoadRefusesADelayAboveThirtySeconds() {
	cases := map[string]string{
		"above.yaml":    "turns:\n  - content: x\n    delay_ms: 30001\n",
		"negative.yaml": "turns:\n  - content: x\n    delay_ms: -1\n",
		"branch.yaml": "turns:\n  - content: x\n    branches:\n      - if_tool_result_contains: y\n" +
			"        delay_ms: 30001\n",
	}
	for name, body := range cases {
		dir := suite.T().TempDir()
		suite.Require().NoError(os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))

		scripts, err := LoadFakeScripts(dir)

		suite.Error(err, name)
		suite.Contains(err.Error(), name)
		suite.Contains(err.Error(), "delay_ms outside 0 to 30000")
		suite.Nil(scripts, name)
	}

	dir := suite.T().TempDir()
	suite.Require().NoError(os.WriteFile(filepath.Join(dir, "cap.yaml"),
		[]byte("turns:\n  - content: x\n    delay_ms: 30000\n"), 0o600))
	scripts, err := LoadFakeScripts(dir)
	suite.Require().NoError(err, "the cap itself loads")
	suite.Equal(FakeMaxDelayMS, scripts["cap"].Turns[0].DelayMS)
}

func (suite *FakeProviderTestSuite) TestMissingScriptsDirMeansNoScripts() {
	suite.logs.Reset()

	scripts, err := LoadFakeScripts(filepath.Join(suite.dir, "absent"))

	suite.Require().NoError(err)
	suite.Empty(scripts)
	suite.Equal(1, bytes.Count(suite.logs.Bytes(), []byte("\n")))
	suite.Contains(suite.logs.String(), `"level":"info"`)
	suite.Contains(suite.logs.String(), "no scripts loaded")
	fake, err := NewFakeProvider(ProviderFake, scripts, nil)
	suite.Require().NoError(err)
	resp, err := fake.Complete(suite.ctx, request("refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	suite.Equal("fake reply provider=fake model=fake-small", resp.Message.Content)
}

func (suite *FakeProviderTestSuite) TestScriptKeyOutsidePatternIsNeverRead() {
	suite.writeScript("Bad_Name.yaml", "not: [valid")
	suite.writeScript("upper.YAML", "not: [valid")
	suite.writeScript("notes.yml", "not: [valid")
	suite.Require().NoError(os.Mkdir(filepath.Join(suite.dir, "sub"), 0o700))
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.dir, "sub", "refund.yaml"), []byte("not: [valid"), 0o600))

	scripts, err := LoadFakeScripts(suite.dir)
	suite.Require().NoError(err)
	suite.ElementsMatch([]string{"refund", "refund-agent-7", "looper"}, keys(scripts))

	fake, err := NewFakeProvider(ProviderFake, FakeScripts{"../secret": {Turns: []FakeTurn{{Content: "leak"}}}}, nil)
	suite.Require().NoError(err)
	for _, req := range []contracts.ModelRequest{
		request("../secret", "../secret", contracts.TierSmall),
		request("Refund", "REFUND", contracts.TierSmall),
	} {
		resp, err := fake.Complete(suite.ctx, req)
		suite.Require().NoError(err)
		suite.Equal("fake reply provider=fake model=fake-small", resp.Message.Content)
	}
}

func keys(scripts FakeScripts) []string {
	out := []string{}
	for key := range scripts {
		out = append(out, key)
	}
	return out
}

func (suite *FakeProviderTestSuite) TestLoadsConfigMapStyleSymlinkedScripts() {
	dir := suite.T().TempDir()
	stamp := filepath.Join(dir, "..2026_12_19_23_00_00.000000001")
	suite.Require().NoError(os.Mkdir(stamp, 0o700))
	suite.Require().NoError(os.WriteFile(filepath.Join(stamp, "refund.yaml"), []byte(fakeTestScript), 0o600))
	suite.Require().NoError(os.Symlink(filepath.Base(stamp), filepath.Join(dir, "..data")))
	suite.Require().NoError(os.Symlink(filepath.Join("..data", "refund.yaml"), filepath.Join(dir, "refund.yaml")))

	scripts, err := LoadFakeScripts(dir)

	suite.Require().NoError(err)
	suite.Equal([]string{"refund"}, keys(scripts))
	suite.Require().Len(scripts["refund"].Turns, 2)
	suite.Equal("turn one", scripts["refund"].Turns[0].Content)
}

func (suite *FakeProviderTestSuite) TestSymlinkOutsideScriptsDirFailsLoad() {
	dir := suite.T().TempDir()
	outside := suite.T().TempDir()
	suite.Require().NoError(os.WriteFile(filepath.Join(outside, "target.yaml"), []byte(fakeTestScript), 0o600))
	suite.Require().NoError(os.Symlink(filepath.Join(outside, "target.yaml"), filepath.Join(dir, "refund.yaml")))
	sibling := dir + "-evil"
	suite.Require().NoError(os.Mkdir(sibling, 0o700))
	suite.T().Cleanup(func() { _ = os.RemoveAll(sibling) })
	suite.Require().NoError(os.WriteFile(filepath.Join(sibling, "target.yaml"), []byte(fakeTestScript), 0o600))

	scripts, err := LoadFakeScripts(dir)

	suite.Nil(scripts)
	suite.Require().Error(err)
	suite.Equal("modelrouter: fake script "+filepath.Join(dir, "refund.yaml")+" resolves outside the scripts directory",
		err.Error())
	suite.NotContains(err.Error(), outside)

	suite.Require().NoError(os.Remove(filepath.Join(dir, "refund.yaml")))
	suite.Require().NoError(os.Symlink(filepath.Join(sibling, "target.yaml"), filepath.Join(dir, "refund.yaml")))
	_, err = LoadFakeScripts(dir)
	suite.Require().Error(err, "a sibling directory sharing the prefix is outside too")
	suite.NotContains(err.Error(), sibling)
}

func (suite *FakeProviderTestSuite) TestDecodeErrorNamesOnlyThePath() {
	canary := "canary-yaml-0001"
	suite.writeScript("leaky.yaml", "turns:\n  - content: x\n    tool_calls: "+canary+"\n")

	_, err := LoadFakeScripts(suite.dir)

	suite.Require().Error(err)
	suite.Equal("modelrouter: fake script "+filepath.Join(suite.dir, "leaky.yaml")+" does not parse", err.Error())
	suite.NotContains(err.Error(), canary)
}

func (suite *FakeProviderTestSuite) TestRateLimitFaultForListedAgentOnly() {
	_, err := suite.fake.Complete(suite.ctx, request("agent-rl", "resolution", contracts.TierLarge))
	suite.ErrorIs(err, errs.ErrRateLimited)
	suite.NotErrorIs(err, errs.ErrProviderUnavailable)

	served, err := suite.secondary.Complete(suite.ctx, request("agent-rl", "resolution", contracts.TierLarge))
	suite.Require().NoError(err)
	suite.Equal("fake reply provider=fake-secondary model=fake-large", served.Message.Content)

	other, err := suite.fake.Complete(suite.ctx, request("agent-ok", "resolution", contracts.TierLarge))
	suite.Require().NoError(err)
	suite.Equal("fake", other.Provider)
}

func (suite *FakeProviderTestSuite) TestOutageFaultSparesFallback() {
	_, err := suite.fake.Complete(suite.ctx, request("agent-out", "validator", contracts.TierSmall))
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	suite.NotErrorIs(err, errs.ErrRateLimited)

	served, err := suite.secondary.Complete(suite.ctx, request("agent-out", "validator", contracts.TierSmall))
	suite.Require().NoError(err)
	suite.Equal("fake reply provider=fake-secondary model=fake-small", served.Message.Content)
}

func (suite *FakeProviderTestSuite) TestAllFaultFailsBothFakes() {
	_, err := suite.fake.Complete(suite.ctx, request("agent-all", "validator", contracts.TierSmall))
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	_, err = suite.secondary.Complete(suite.ctx, request("agent-all", "validator", contracts.TierSmall))
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
}

func (suite *FakeProviderTestSuite) TestFaultsParseOnlyInLocalOrTest() {
	for _, environment := range []string{"local", "test"} {
		faults, err := ParseFakeFaults("a=rate_limit, b=outage,c=all", environment)
		suite.Require().NoError(err)
		suite.Equal(FakeFaults{"a": "rate_limit", "b": "outage", "c": "all"}, faults)
	}
	for _, environment := range []string{"production", "Production", "prod", "", "staging"} {
		_, err := ParseFakeFaults("a=outage", environment)
		suite.Error(err, environment)
	}
	empty, err := ParseFakeFaults("", "production")
	suite.Require().NoError(err)
	suite.Empty(empty)
	for _, spec := range []string{"a=oops", "a", "=outage", "a=outage=x", "a=outage,", "a=outage,a=all"} {
		_, err := ParseFakeFaults(spec, "test")
		suite.Error(err, spec)
	}
	_, err = NewFakeProvider("anthropic", nil, nil)
	suite.Error(err)
}

func TestFakeProviderTestSuite(t *testing.T) {
	suite.Run(t, new(FakeProviderTestSuite))
}

const fakePatternScript = `match_agent: '^refund-user-(?P<user>s[0-9]+)-order-(?P<order>[0-9]+)-refund-1$'
turns:
  - content: "pay order-${order}"
    tool_calls:
      - name: payout
        args:
          order_id: order-${order}
          nested: {payment_method_id: "pm-${user}-card", amount: 5}
          list: ["user-${user}", 7]
  - content: "paid order-${order} for user-${user}"
`

func (suite *FakeProviderTestSuite) patternProvider() *FakeProvider {
	suite.writeScript("swarm-refund.yaml", fakePatternScript)
	suite.writeScript("refund-user-s002-order-9-refund-1.yaml", "turns:\n  - content: \"own script\"\n")
	scripts, err := LoadFakeScripts(suite.dir)
	suite.Require().NoError(err)
	provider, err := NewFakeProvider(ProviderFake, scripts, nil)
	suite.Require().NoError(err)
	return provider
}

func (suite *FakeProviderTestSuite) TestPatternScriptFillsPlaceholdersFromTheAgentID() {
	provider := suite.patternProvider()

	first, err := provider.Complete(suite.ctx, request("refund-user-s001-order-1001-refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	second, err := provider.Complete(suite.ctx, request("refund-user-s001-order-1001-refund-1", "refund", contracts.TierSmall,
		user("go"), assistant("pay"), toolResult("fake-1-1", "ok")))
	suite.Require().NoError(err)

	suite.Equal("pay order-1001", first.Message.Content)
	suite.Require().Len(first.ToolCalls, 1)
	suite.Equal(map[string]interface{}{
		"order_id": "order-1001",
		"nested":   map[string]interface{}{"payment_method_id": "pm-s001-card", "amount": 5},
		"list":     []interface{}{"user-s001", 7},
	}, first.ToolCalls[0].Args)
	suite.Equal("paid order-1001 for user-s001", second.Message.Content)
}

func (suite *FakeProviderTestSuite) TestPatternScriptLeavesTheScriptUnchangedBetweenAgents() {
	provider := suite.patternProvider()

	_, err := provider.Complete(suite.ctx, request("refund-user-s001-order-1001-refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	other, err := provider.Complete(suite.ctx, request("refund-user-s100-order-1200-refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)

	suite.Equal("pay order-1200", other.Message.Content)
	suite.Equal("order-1200", other.ToolCalls[0].Args["order_id"])
}

func (suite *FakeProviderTestSuite) TestAgentScriptWinsOverPatternAndPatternOverRole() {
	provider := suite.patternProvider()

	own, err := provider.Complete(suite.ctx, request("refund-user-s002-order-9-refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	pattern, err := provider.Complete(suite.ctx, request("refund-user-s003-order-10-refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)
	role, err := provider.Complete(suite.ctx, request("refund-user-a-order-1-refund-1", "refund", contracts.TierSmall))
	suite.Require().NoError(err)

	suite.Equal("own script", own.Message.Content)
	suite.Equal("pay order-10", pattern.Message.Content)
	suite.Equal("turn one", role.Message.Content)
}

func (suite *FakeProviderTestSuite) TestPatternScriptIsNeverPlayedByItsFileName() {
	provider := suite.patternProvider()

	byName, err := provider.Complete(suite.ctx, request("swarm-refund", "comms", contracts.TierSmall))
	suite.Require().NoError(err)

	suite.Contains(byName.Message.Content, "fake reply provider=fake")
}

func (suite *FakeProviderTestSuite) TestMatchAgentThatDoesNotCompileFailsLoad() {
	suite.writeScript("badpattern.yaml", "match_agent: '^refund-(unclosed'\nturns:\n  - content: x\n")

	scripts, err := LoadFakeScripts(suite.dir)

	suite.Error(err)
	suite.Contains(err.Error(), "badpattern.yaml")
	suite.NotContains(err.Error(), "unclosed")
	suite.Nil(scripts)
}
