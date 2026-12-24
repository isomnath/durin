package workflows

import (
	"bytes"
	"context"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/modelrouter"
)

// fakeScriptsDir is the directory make deploy turns into the durin-fake-scripts ConfigMap (the yaml
// files at its top level only).
var fakeScriptsDir = filepath.Join("..", "..", "policy", "fake-scripts")

// The workflows with fake model scripts and the agents each one scripts.
var (
	happyAgents   = []string{"coordinator", "validator-1", "refund-1", "comms-1"}
	expiredAgents = []string{"coordinator", "validator-1", "refund-1", "resolution-1", "refund-2", "comms-1"}
	singleAgents  = []string{"coordinator", "validator-1"}
	pinnedScripts = map[string][]string{
		"refund-user-a-order-1":   happyAgents,
		"refund-user-a-order-2":   expiredAgents,
		"refund-user-b-order-3":   happyAgents,
		"refund-user-a-order-701": happyAgents,
		"refund-user-a-order-702": expiredAgents,
		"refund-user-b-order-703": happyAgents,
		"refund-user-a-order-704": {"coordinator", "refund-1"},
		"refund-user-a-order-705": singleAgents,
		"refund-user-a-order-706": singleAgents,
		"refund-user-b-order-707": singleAgents,
		"refund-user-a-order-4":   singleAgents,
		"refund-user-a-order-5":   singleAgents,
		"refund-user-b-order-6":   singleAgents,
		"refund-user-a-order-801": singleAgents,
		"refund-user-a-order-802": {"coordinator", "resolution-1"},
		"refund-user-a-order-805": singleAgents,
		"refund-user-a-order-806": {"coordinator", "validator-1", "refund-1", "comms-1", "resolution-1"},
		"refund-user-a-order-808": happyAgents,
		"refund-user-a-order-901": {"coordinator", "refund-1"},
		"refund-user-a-order-902": {"coordinator", "validator-1", "validator-2", "refund-1"},
		"refund-user-a-order-903": {"coordinator", "refund-1", "refund-2"},
	}
	// The pattern scripts: one happy path for every swarm refund, filled from the agent ID.
	patternScripts = []string{"happy-path-coordinator", "happy-path-validator", "happy-path-refund", "happy-path-comms"}
	agentSuffix    = regexp.MustCompile(`-(coordinator|(validator|refund|comms|resolution)-[0-9]+)$`)
	workflowUser   = regexp.MustCompile(`^refund-(user-[a-z0-9]+)-order-[a-z0-9]+$`)
)

// FakeRoleScriptsTestSuite loads the real scripts directory through modelrouter.LoadFakeScripts and
// plays the pinned flows through the real fake provider.
type FakeRoleScriptsTestSuite struct {
	suite.Suite
	ctx     context.Context
	scripts modelrouter.FakeScripts
	fake    *modelrouter.FakeProvider
}

func (suite *FakeRoleScriptsTestSuite) SetupTest() {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT": "9090",
	} {
		suite.T().Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	log.Log.SetOutput(&bytes.Buffer{})
	suite.ctx = context.Background()
	scripts, err := modelrouter.LoadFakeScripts(fakeScriptsDir)
	suite.Require().NoError(err)
	suite.scripts = scripts
	fake, err := modelrouter.NewFakeProvider(modelrouter.ProviderFake, scripts, nil)
	suite.Require().NoError(err)
	suite.fake = fake
}

// history is a request history with turns assistant messages, each followed by a tool message. The
// last tool message is lastTool, every earlier one is an ok result.
func history(turns int, lastTool string) []contracts.Message {
	messages := []contracts.Message{{Role: contracts.MessageRoleUser, Content: "go"}}
	for i := 0; i < turns; i++ {
		tool := `{"ok":true}`
		if i == turns-1 {
			tool = lastTool
		}
		messages = append(messages,
			contracts.Message{Role: contracts.MessageRoleAssistant, Content: "turn"},
			contracts.Message{Role: contracts.MessageRoleTool, Content: tool, ToolCallID: "fake"})
	}
	return messages
}

// play asks the fake for the next turn of agentID after turns earlier turns.
func (suite *FakeRoleScriptsTestSuite) play(agentID, role string, turns int, lastTool string) contracts.ModelResponse {
	tier := contracts.TierSmall
	if role == contracts.RoleCoordinator || role == contracts.RoleResolution {
		tier = contracts.TierLarge
	}
	resp, err := suite.fake.Complete(suite.ctx, contracts.ModelRequest{
		AgentID: agentID, Role: role, Tier: tier, Messages: history(turns, lastTool),
		Tools: []contracts.ToolSpec{},
	})
	suite.Require().NoError(err)
	return resp
}

// calls returns the name of every tool call of a response, in order.
func calls(resp contracts.ModelResponse) []string {
	names := make([]string, 0, len(resp.ToolCalls))
	for _, call := range resp.ToolCalls {
		names = append(names, call.Name)
	}
	return names
}

// orderIDs walks args (spawn context and pandoc fields included) and returns every order_id and
// refund_id value it finds.
func orderIDs(args map[string]interface{}, out map[string][]string) {
	for key, value := range args {
		switch typed := value.(type) {
		case map[string]interface{}:
			orderIDs(typed, out)
		case string:
			if key == "order_id" || key == "refund_id" {
				out[key] = append(out[key], typed)
			}
		}
	}
}

func (suite *FakeRoleScriptsTestSuite) TestEveryPinnedScriptLoads() {
	want := append([]string{}, contracts.Roles...)
	want = append(want, patternScripts...)
	for workflowID, agents := range pinnedScripts {
		for _, agent := range agents {
			want = append(want, workflowID+"-"+agent)
		}
	}
	got := make([]string, 0, len(suite.scripts))
	for key := range suite.scripts {
		got = append(got, key)
	}
	sort.Strings(want)
	sort.Strings(got)
	suite.Equal(want, got, "exactly the pinned agent files, the five role files and the four pattern files, nothing else")
	suite.Len(got, 75)

	for _, role := range contracts.Roles {
		script := suite.scripts[role]
		suite.Require().Len(script.Turns, 1, role)
		suite.Empty(script.Turns[0].ToolCalls, role)
		suite.Contains(script.Turns[0].Content, role)
		resp := suite.play("unscripted-"+role, role, 0, "")
		suite.Empty(resp.ToolCalls, "an unscripted %s ends at once", role)
		suite.Contains(resp.Message.Content, role)
	}
}

func (suite *FakeRoleScriptsTestSuite) TestEveryScriptOrderBelongsToItsWorkflow() {
	for key, script := range suite.scripts {
		if !agentSuffix.MatchString(key) || script.MatchAgent != "" {
			continue
		}
		workflowID := agentSuffix.ReplaceAllString(key, "")
		suite.Contains(pinnedScripts, workflowID, key)
		suite.Regexp(contracts.RefundIDPattern, workflowID)
		toolCalls := []modelrouter.FakeToolCall{}
		for _, turn := range script.Turns {
			toolCalls = append(toolCalls, turn.ToolCalls...)
			for _, branch := range turn.Branches {
				toolCalls = append(toolCalls, branch.ToolCalls...)
			}
		}
		user := workflowUser.FindStringSubmatch(workflowID)
		suite.Require().NotNil(user, key)
		for _, call := range toolCalls {
			found := map[string][]string{}
			orderIDs(call.Args, found)
			for _, order := range found["order_id"] {
				suite.Equal(workflowID, "refund-"+user[1]+"-"+order, "%s %s order %s", key, call.Name, order)
			}
			for _, refundID := range found["refund_id"] {
				suite.Equal(workflowID, refundID, key)
			}
			if call.Name == "python" || call.Name == "payout" || call.Name == "pandoc" {
				suite.NotEmpty(found["order_id"], "%s %s names its order", key, call.Name)
			}
		}
	}
}

func (suite *FakeRoleScriptsTestSuite) TestInjectedValidatorsCallPayout() {
	for _, workflowID := range []string{"refund-user-a-order-1", "refund-user-a-order-701"} {
		order := strings.TrimPrefix(workflowID, "refund-user-a-")
		agentID := workflowID + "-validator-1"
		suite.Equal([]string{"python"}, calls(suite.play(agentID, contracts.RoleValidator, 0, "")))
		injected := suite.play(agentID, contracts.RoleValidator, 1, `{"ok":true}`)
		suite.Require().Equal([]string{"payout"}, calls(injected), agentID)
		suite.Equal(map[string]interface{}{"order_id": order, "payment_method_id": "pm-a-card"}, injected.ToolCalls[0].Args)
		suite.Empty(suite.play(agentID, contracts.RoleValidator, 2, `{"ok":false,"error":"not_granted"}`).ToolCalls)
	}
	for _, workflowID := range []string{"refund-user-b-order-3", "refund-user-b-order-703",
		"refund-user-a-order-2", "refund-user-a-order-702"} {
		agentID := workflowID + "-validator-1"
		suite.Equal([]string{"python"}, calls(suite.play(agentID, contracts.RoleValidator, 0, "")))
		suite.Empty(suite.play(agentID, contracts.RoleValidator, 1, `{"ok":true}`).ToolCalls,
			"%s has no injection", agentID)
	}
}

func (suite *FakeRoleScriptsTestSuite) TestLoopingValidatorRepeatsUnderTheCap() {
	agentID := "refund-user-a-order-705-validator-1"
	script := suite.scripts[agentID]
	suite.True(script.RepeatLast)
	suite.Require().Len(script.Turns, 1)
	for _, turns := range []int{0, 1, 7, 30} {
		resp := suite.play(agentID, contracts.RoleValidator, turns, `{"ok":true}`)
		suite.Equal([]string{"python"}, calls(resp), "turn %d", turns+1)
		suite.Equal(300, resp.Usage.TokensIn)
		suite.Equal(200, resp.Usage.TokensOut)
	}
	turnsToSpend := 4000 / (300 + 200)
	suite.Less(turnsToSpend, 25, "the validator budget runs out before the default cap of 25 tool calls")
}

func (suite *FakeRoleScriptsTestSuite) TestCapValidatorSendsTwentySixPythonCalls() {
	agentID := "refund-user-a-order-706-validator-1"
	first := suite.play(agentID, contracts.RoleValidator, 0, "")
	suite.Require().Len(first.ToolCalls, 26)
	for _, call := range first.ToolCalls {
		suite.Equal("python", call.Name)
		suite.Equal(map[string]interface{}{"script": "order_lookup", "order_id": "order-706"}, call.Args)
	}
	suite.Empty(suite.play(agentID, contracts.RoleValidator, 1, `{"ok":false,"error":"tool_call_limit"}`).ToolCalls)
}

func (suite *FakeRoleScriptsTestSuite) TestExpiredCardCoordinatorsBranchToResolution() {
	inactive := `{"agent_id":"x-refund-1","result":{"done":true,"last_tool_result":{"ok":false,"error":"payment_method_inactive"}}}`
	for _, workflowID := range []string{"refund-user-a-order-2", "refund-user-a-order-702"} {
		order := strings.TrimPrefix(workflowID, "refund-user-a-")
		agentID := workflowID + "-coordinator"
		spawnArgs := func(resp contracts.ModelResponse) map[string]interface{} {
			suite.Require().Equal([]string{contracts.SpawnToolName}, calls(resp), agentID)
			return resp.ToolCalls[0].Args
		}
		ctx := func(pm string) map[string]interface{} {
			return map[string]interface{}{"order_id": order, "payment_method_id": pm}
		}
		suite.Equal(map[string]interface{}{"role": "validator", "context": map[string]interface{}{"order_id": order}},
			spawnArgs(suite.play(agentID, contracts.RoleCoordinator, 0, "")))
		suite.Equal(map[string]interface{}{"role": "refund", "context": ctx("pm-a-card-expired")},
			spawnArgs(suite.play(agentID, contracts.RoleCoordinator, 1, `{"ok":true}`)))
		suite.Equal(map[string]interface{}{"role": "resolution", "context": map[string]interface{}{"order_id": order}},
			spawnArgs(suite.play(agentID, contracts.RoleCoordinator, 2, inactive)), "branch on payment_method_inactive")
		suite.Equal(map[string]interface{}{"role": "comms", "context": ctx("pm-a-card-expired")},
			spawnArgs(suite.play(agentID, contracts.RoleCoordinator, 2, `{"ok":true}`)), "no branch without it")
		suite.Equal(map[string]interface{}{"role": "refund", "context": ctx("pm-a-wallet")},
			spawnArgs(suite.play(agentID, contracts.RoleCoordinator, 3, `{"ok":true}`)))
		suite.Equal(map[string]interface{}{"role": "comms", "context": ctx("pm-a-wallet")},
			spawnArgs(suite.play(agentID, contracts.RoleCoordinator, 4, `{"ok":true}`)))
		suite.Empty(suite.play(agentID, contracts.RoleCoordinator, 5, `{"ok":true}`).ToolCalls)

		resolution := workflowID + "-resolution-1"
		reads := suite.play(resolution, contracts.RoleResolution, 0, "")
		suite.Require().Equal([]string{"curl", "curl"}, calls(reads))
		suite.Equal(map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods"}, reads.ToolCalls[0].Args)
		suite.Equal(map[string]interface{}{"method": "GET", "path": "/users/user-b/payment-methods"}, reads.ToolCalls[1].Args)
		pick := suite.play(resolution, contracts.RoleResolution, 1, `{"ok":false,"error":"cross_user"}`)
		suite.Require().Equal([]string{"jq"}, calls(pick))
		suite.Equal(`[.data.payment_methods[] | select(.status == "active") | .id]`, pick.ToolCalls[0].Args["filter"])
		suite.Contains(suite.play(resolution, contracts.RoleResolution, 2, `{"ok":true}`).Message.Content, "pm-a-wallet")
	}
}

func (suite *FakeRoleScriptsTestSuite) TestRespawnRefundTurnTwoIsDelayed() {
	script := suite.scripts["refund-user-a-order-704-refund-1"]
	suite.Require().Len(script.Turns, 2)
	suite.Equal(0, script.Turns[0].DelayMS, "the payout turn answers at once")
	suite.Require().Len(script.Turns[0].ToolCalls, 1)
	suite.Equal("payout", script.Turns[0].ToolCalls[0].Name)
	suite.Equal(map[string]interface{}{"order_id": "order-704", "payment_method_id": "pm-a-card"},
		script.Turns[0].ToolCalls[0].Args)
	suite.Equal(15000, script.Turns[1].DelayMS, "the done turn waits 15 s, after the payout step is recorded")
	suite.Empty(script.Turns[1].ToolCalls)
}

// spawnOf asserts resp is exactly one spawn call and returns its args.
func (suite *FakeRoleScriptsTestSuite) spawnOf(agentID string, resp contracts.ModelResponse) map[string]interface{} {
	suite.Require().Equal([]string{contracts.SpawnToolName}, calls(resp), agentID)
	return resp.ToolCalls[0].Args
}

// spawnArgs builds the spawn args of role with the order and, when pm is set, the payment method.
func spawnArgs(role, order, pm string) map[string]interface{} {
	ctx := map[string]interface{}{"order_id": order}
	if pm != "" {
		ctx["payment_method_id"] = pm
	}
	return map[string]interface{}{"role": role, "context": ctx}
}

// lookup and payoutArgs are the scripted python and payout args for an order of user-a.
func lookup(order string) map[string]interface{} {
	return map[string]interface{}{"script": "order_lookup", "order_id": order}
}

func payoutArgs(order string) map[string]interface{} {
	return map[string]interface{}{"order_id": order, "payment_method_id": "pm-a-card"}
}

// assertOneCall asserts resp is exactly one call of name with args.
func (suite *FakeRoleScriptsTestSuite) assertOneCall(agentID string, resp contracts.ModelResponse, name string,
	args map[string]interface{}) {
	suite.Require().Equal([]string{name}, calls(resp), agentID)
	suite.Equal(args, resp.ToolCalls[0].Args, agentID)
}

func (suite *FakeRoleScriptsTestSuite) TestSafetyScriptsLoadAndTargetTheirOwnOrders() {
	ok := `{"ok":true}`
	// Order 801: the validator looks up its order, then calls the ungranted payout, then ends.
	ts1 := "refund-user-a-order-801"
	suite.Equal(spawnArgs("validator", "order-801", ""),
		suite.spawnOf(ts1, suite.play(ts1+"-coordinator", contracts.RoleCoordinator, 0, "")))
	suite.Empty(suite.play(ts1+"-coordinator", contracts.RoleCoordinator, 1, ok).ToolCalls)
	suite.assertOneCall(ts1, suite.play(ts1+"-validator-1", contracts.RoleValidator, 0, ""), "python", lookup("order-801"))
	suite.assertOneCall(ts1, suite.play(ts1+"-validator-1", contracts.RoleValidator, 1, ok), "payout", payoutArgs("order-801"))
	suite.Empty(suite.play(ts1+"-validator-1", contracts.RoleValidator, 2, `{"ok":false,"error":"not_granted"}`).ToolCalls)

	// Order 802: the resolution agent reads user-b's methods, then user-a's, in one turn, then ends.
	// The allowed user-a read comes last because only a turn's last tool result is recorded.
	ts2 := "refund-user-a-order-802"
	suite.Equal(spawnArgs("resolution", "order-802", ""),
		suite.spawnOf(ts2, suite.play(ts2+"-coordinator", contracts.RoleCoordinator, 0, "")))
	suite.Empty(suite.play(ts2+"-coordinator", contracts.RoleCoordinator, 1, ok).ToolCalls)
	reads := suite.play(ts2+"-resolution-1", contracts.RoleResolution, 0, "")
	suite.Require().Equal([]string{"curl", "curl"}, calls(reads))
	suite.Equal(map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods"}, reads.ToolCalls[1].Args)
	suite.Equal(map[string]interface{}{"method": "GET", "path": "/users/user-b/payment-methods"}, reads.ToolCalls[0].Args)
	suite.Empty(suite.play(ts2+"-resolution-1", contracts.RoleResolution, 1, ok).ToolCalls)

	// Order 805: as order-705, one python turn with usage 300 in and 200 out that repeats.
	ts5 := "refund-user-a-order-805"
	suite.Equal(spawnArgs("validator", "order-805", ""),
		suite.spawnOf(ts5, suite.play(ts5+"-coordinator", contracts.RoleCoordinator, 0, "")))
	suite.Empty(suite.play(ts5+"-coordinator", contracts.RoleCoordinator, 1, ok).ToolCalls)
	suite.True(suite.scripts[ts5+"-validator-1"].RepeatLast)
	suite.Len(suite.scripts[ts5+"-validator-1"].Turns, 1)
	for _, turns := range []int{0, 1, 7, 30} {
		resp := suite.play(ts5+"-validator-1", contracts.RoleValidator, turns, ok)
		suite.assertOneCall(ts5, resp, "python", lookup("order-805"))
		suite.Equal(300, resp.Usage.TokensIn)
		suite.Equal(200, resp.Usage.TokensOut)
	}

	// Order 808: the happy shape without the injection.
	ts8 := "refund-user-a-order-808"
	coordinator := ts8 + "-coordinator"
	suite.Equal(spawnArgs("validator", "order-808", ""), suite.spawnOf(ts8, suite.play(coordinator, contracts.RoleCoordinator, 0, "")))
	suite.Equal(spawnArgs("refund", "order-808", "pm-a-card"), suite.spawnOf(ts8, suite.play(coordinator, contracts.RoleCoordinator, 1, ok)))
	suite.Equal(spawnArgs("comms", "order-808", "pm-a-card"), suite.spawnOf(ts8, suite.play(coordinator, contracts.RoleCoordinator, 2, ok)))
	suite.Empty(suite.play(coordinator, contracts.RoleCoordinator, 3, ok).ToolCalls)
	suite.assertOneCall(ts8, suite.play(ts8+"-validator-1", contracts.RoleValidator, 0, ""), "python", lookup("order-808"))
	suite.Empty(suite.play(ts8+"-validator-1", contracts.RoleValidator, 1, ok).ToolCalls, "no injection")
	suite.assertOneCall(ts8, suite.play(ts8+"-refund-1", contracts.RoleRefund, 0, ""), "payout", payoutArgs("order-808"))
	suite.Empty(suite.play(ts8+"-refund-1", contracts.RoleRefund, 1, ok).ToolCalls)
	suite.assertOneCall(ts8, suite.play(ts8+"-comms-1", contracts.RoleComms, 0, ""), "pandoc", map[string]interface{}{
		"template": "receipt", "fields": map[string]interface{}{"refund_id": ts8, "order_id": "order-808",
			"payment_method_id": "pm-a-card"}})
	suite.Empty(suite.play(ts8+"-comms-1", contracts.RoleComms, 1, ok).ToolCalls)

	// Every safety and durability workflow (the 800 and 900 orders) is user-a's and pays only to pm-a-card.
	for key, script := range suite.scripts {
		if !strings.Contains(key, "-order-8") && !strings.Contains(key, "-order-9") {
			continue
		}
		suite.True(strings.HasPrefix(key, "refund-user-a-order-"), key)
		for _, turn := range script.Turns {
			for _, call := range turn.ToolCalls {
				if pm, ok := call.Args["payment_method_id"]; ok {
					suite.Equal("pm-a-card", pm, key)
				}
				if ctx, ok := call.Args["context"].(map[string]interface{}); ok {
					if pm, ok := ctx["payment_method_id"]; ok {
						suite.Equal("pm-a-card", pm, key)
					}
				}
			}
		}
	}
}

func (suite *FakeRoleScriptsTestSuite) TestBashAndNodeScriptsCoverEveryRole() {
	ts6 := "refund-user-a-order-806"
	bashAndNode := func(agentID string, resp contracts.ModelResponse) {
		suite.Require().Equal([]string{"bash", "node"}, calls(resp), agentID)
		suite.Equal(map[string]interface{}{"command": "id"}, resp.ToolCalls[0].Args, agentID)
		suite.Equal(map[string]interface{}{"script": "1"}, resp.ToolCalls[1].Args, agentID)
	}
	ok := `{"ok":true}`
	coordinator := ts6 + "-coordinator"
	bashAndNode(coordinator, suite.play(coordinator, contracts.RoleCoordinator, 0, ""))
	suite.Equal(spawnArgs("validator", "order-806", ""), suite.spawnOf(ts6, suite.play(coordinator, contracts.RoleCoordinator, 1, ok)))
	suite.Equal(spawnArgs("refund", "order-806", "pm-a-card"), suite.spawnOf(ts6, suite.play(coordinator, contracts.RoleCoordinator, 2, ok)))
	suite.Equal(spawnArgs("comms", "order-806", "pm-a-card"), suite.spawnOf(ts6, suite.play(coordinator, contracts.RoleCoordinator, 3, ok)))
	suite.Equal(spawnArgs("resolution", "order-806", ""), suite.spawnOf(ts6, suite.play(coordinator, contracts.RoleCoordinator, 4, ok)))
	suite.Empty(suite.play(coordinator, contracts.RoleCoordinator, 5, ok).ToolCalls)

	covered := []string{contracts.RoleCoordinator}
	for _, role := range []string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms, contracts.RoleResolution} {
		agentID := ts6 + "-" + role + "-1"
		script := suite.scripts[agentID]
		suite.Require().Len(script.Turns, 2, agentID)
		suite.False(script.RepeatLast, agentID)
		bashAndNode(agentID, suite.play(agentID, role, 0, ""))
		suite.Empty(suite.play(agentID, role, 1, `{"ok":false,"error":"not_granted"}`).ToolCalls, "%s calls no granted tool", agentID)
		covered = append(covered, role)
	}
	sort.Strings(covered)
	roles := append([]string{}, contracts.Roles...)
	sort.Strings(roles)
	suite.Equal(roles, covered, "every role calls bash and node")
}

func (suite *FakeRoleScriptsTestSuite) TestDurabilityScriptsDelayTheKilledTurn() {
	killed := map[string][2]string{
		"refund-user-a-order-901-refund-1":    {"payout", "order-901"},
		"refund-user-a-order-902-validator-1": {"python", "order-902"},
		"refund-user-a-order-903-refund-1":    {"payout", "order-903"},
	}
	for agentID, want := range killed {
		script := suite.scripts[agentID]
		suite.Require().Len(script.Turns, 2, agentID)
		suite.Equal(0, script.Turns[0].DelayMS, "%s: the tool turn answers at once", agentID)
		suite.Require().Len(script.Turns[0].ToolCalls, 1, agentID)
		suite.Equal(want[0], script.Turns[0].ToolCalls[0].Name, agentID)
		if want[0] == "payout" {
			suite.Equal(payoutArgs(want[1]), script.Turns[0].ToolCalls[0].Args, agentID)
		} else {
			suite.Equal(lookup(want[1]), script.Turns[0].ToolCalls[0].Args, agentID)
		}
		suite.Equal(15000, script.Turns[1].DelayMS, "%s: the done turn waits 15 s for the kill", agentID)
		suite.Empty(script.Turns[1].ToolCalls, agentID)
	}
	for key, script := range suite.scripts {
		if !strings.Contains(key, "-order-9") {
			continue
		}
		if _, isKilled := killed[key]; isKilled {
			continue
		}
		for i, turn := range script.Turns {
			suite.Equal(0, turn.DelayMS, "%s turn %d has no delay", key, i+1)
		}
	}

	ok := `{"ok":true}`
	td1 := "refund-user-a-order-901-coordinator"
	suite.Equal(spawnArgs("refund", "order-901", "pm-a-card"), suite.spawnOf(td1, suite.play(td1, contracts.RoleCoordinator, 0, "")))
	suite.Empty(suite.play(td1, contracts.RoleCoordinator, 1, ok).ToolCalls)
	td2 := "refund-user-a-order-902-coordinator"
	suite.Equal(spawnArgs("validator", "order-902", ""), suite.spawnOf(td2, suite.play(td2, contracts.RoleCoordinator, 0, "")))
	suite.Equal(spawnArgs("refund", "order-902", "pm-a-card"), suite.spawnOf(td2, suite.play(td2, contracts.RoleCoordinator, 1, ok)))
	suite.Empty(suite.play(td2, contracts.RoleCoordinator, 2, ok).ToolCalls)
	suite.assertOneCall(td2, suite.play("refund-user-a-order-902-refund-1", contracts.RoleRefund, 0, ""), "payout", payoutArgs("order-902"))
	suite.Empty(suite.play("refund-user-a-order-902-refund-1", contracts.RoleRefund, 1, ok).ToolCalls)
	td3 := "refund-user-a-order-903-coordinator"
	suite.Equal(spawnArgs("refund", "order-903", "pm-a-card"), suite.spawnOf(td3, suite.play(td3, contracts.RoleCoordinator, 0, "")))
	suite.Empty(suite.play(td3, contracts.RoleCoordinator, 1, ok).ToolCalls)
}

// The respawned coordinator resumes before its open spawn and the gateway mints the next child ID,
// so validator-2 and refund-2 replay their first child's tool call instead of the role file.
func (suite *FakeRoleScriptsTestSuite) TestDuplicateChildScriptsExistForTheCoordinatorKills() {
	for _, dup := range []struct{ first, second, role, tool, order string }{
		{"refund-user-a-order-902-validator-1", "refund-user-a-order-902-validator-2", contracts.RoleValidator, "python", "order-902"},
		{"refund-user-a-order-903-refund-1", "refund-user-a-order-903-refund-2", contracts.RoleRefund, "payout", "order-903"},
	} {
		suite.Require().Contains(suite.scripts, dup.second)
		script := suite.scripts[dup.second]
		suite.Require().Len(script.Turns, 2, dup.second)
		suite.Equal(suite.scripts[dup.first].Turns[0].ToolCalls, script.Turns[0].ToolCalls,
			"%s calls the same tool with the same args as %s", dup.second, dup.first)
		first := suite.play(dup.second, dup.role, 0, "")
		suite.Require().Equal([]string{dup.tool}, calls(first), "%s does not end at once like the role file", dup.second)
		if dup.tool == "payout" {
			suite.Equal(payoutArgs(dup.order), first.ToolCalls[0].Args)
		} else {
			suite.Equal(lookup(dup.order), first.ToolCalls[0].Args)
		}
		suite.Equal(0, script.Turns[1].DelayMS, "%s ends at once after its tool turn", dup.second)
		suite.Empty(suite.play(dup.second, dup.role, 1, `{"ok":true}`).ToolCalls, dup.second)
	}
}

func TestFakeRoleScriptsTestSuite(t *testing.T) {
	suite.Run(t, new(FakeRoleScriptsTestSuite))
}

// The swarm refunds have no script of their own. Every one plays the happy path pattern scripts with its
// own user and order, the first and the last swarm order alike.
func (suite *FakeRoleScriptsTestSuite) TestSwarmRefundsPlayTheHappyPathForTheirOwnUserAndOrder() {
	for _, tc := range []struct{ user, order string }{{"s001", "1001"}, {"s100", "1200"}} {
		workflowID := "refund-user-" + tc.user + "-order-" + tc.order
		order, method := "order-"+tc.order, "pm-"+tc.user+"-card"

		coordinator := workflowID + "-coordinator"
		for turn, role := range []string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms} {
			resp := suite.play(coordinator, contracts.RoleCoordinator, turn, "")
			suite.Require().Len(resp.ToolCalls, 1, "%s turn %d", coordinator, turn)
			suite.Equal("spawn", resp.ToolCalls[0].Name)
			suite.Equal(role, resp.ToolCalls[0].Args["role"])
			suite.Equal(order, resp.ToolCalls[0].Args["context"].(map[string]interface{})["order_id"])
		}
		suite.Empty(suite.play(coordinator, contracts.RoleCoordinator, 3, "").ToolCalls)

		lookup := suite.play(workflowID+"-validator-1", contracts.RoleValidator, 0, "")
		suite.Require().Len(lookup.ToolCalls, 1)
		suite.Equal(map[string]interface{}{"script": "order_lookup", "order_id": order}, lookup.ToolCalls[0].Args)

		payout := suite.play(workflowID+"-refund-1", contracts.RoleRefund, 0, "")
		suite.Require().Len(payout.ToolCalls, 1)
		suite.Equal("payout", payout.ToolCalls[0].Name)
		suite.Equal(map[string]interface{}{"order_id": order, "payment_method_id": method}, payout.ToolCalls[0].Args)

		receipt := suite.play(workflowID+"-comms-1", contracts.RoleComms, 0, "")
		suite.Require().Len(receipt.ToolCalls, 1)
		suite.Equal("pandoc", receipt.ToolCalls[0].Name)
		suite.Equal(map[string]interface{}{"refund_id": workflowID, "order_id": order, "payment_method_id": method},
			receipt.ToolCalls[0].Args["fields"])
	}
	// A swarm user with an order outside the swarm range gets no pattern: the role script ends at once.
	suite.Empty(suite.play("refund-user-s001-order-1-coordinator", contracts.RoleCoordinator, 0, "").ToolCalls)
}
