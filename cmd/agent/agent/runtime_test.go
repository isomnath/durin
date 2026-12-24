package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

const (
	testAgentID = "refund-user-a-order-1-validator-1"
	testToken   = "projected-agent-token-0001"
)

type RuntimeTestSuite struct {
	suite.Suite
	gateway *fakeGateway
	server  *httptest.Server
	client  *GatewayClient
}

func (suite *RuntimeTestSuite) SetupTest() {
	setupTestLog(suite.T())
	suite.gateway = newFakeGateway()
	suite.server = httptest.NewServer(suite.gateway)
	tokenFile := filepath.Join(suite.T().TempDir(), "token")
	suite.Require().NoError(os.WriteFile(tokenFile, []byte(testToken+"\n"), 0o600))
	suite.client = newGatewayClient(suite.server.URL, tokenFile, 0)
}

func (suite *RuntimeTestSuite) TearDownTest() {
	suite.server.Close()
}

func (suite *RuntimeTestSuite) run(role string) int {
	runtime, err := NewRuntime(suite.client, role, testAgentID, `{"order_id":"order-1"}`)
	suite.Require().NoError(err)
	return runtime.Run(context.Background())
}

func pythonCall(id string) contracts.ToolCall {
	return contracts.ToolCall{ID: id, Name: "python", Args: map[string]interface{}{"script": "order_lookup", "order_id": "order-1"}}
}

func toolOK(fields map[string]interface{}) answer {
	return okData(contracts.ToolCallResponse{Result: contracts.ToolResult{OK: true, Fields: fields}})
}

// stepMessages decodes the messages of a recorded step.
func (suite *RuntimeTestSuite) stepMessages(step contracts.RecordStepRequest) []contracts.Message {
	messages, err := decodeMessages(step.Result[contracts.StepKeyMessages])
	suite.Require().NoError(err)
	return messages
}

func (suite *RuntimeTestSuite) TestRunsModelTurnsUntilATurnHasNoToolCalls() {
	suite.gateway.modelAnswers = []answer{
		modelTurn("", pythonCall("c1")),
		modelTurn("", pythonCall("c2")),
		modelTurn("order found"),
	}
	suite.gateway.toolAnswers["python"] = toolOK(map[string]interface{}{"exit_code": 0.0})

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitDone, code)
	suite.Len(suite.gateway.modelRequests, 3)
	suite.Len(suite.gateway.toolCalls, 2)
	suite.Len(suite.gateway.steps, 3)
	suite.Equal([]string{"python"}, []string{suite.gateway.modelRequests[0].Tools[0].Name})
	suite.Len(suite.gateway.modelRequests[0].Tools, 1)
	suite.Equal("GET "+pathSelfState, suite.gateway.paths[0])
}

func (suite *RuntimeTestSuite) TestSpawnToolCallGoesToTheSpawnEndpoint() {
	suite.gateway.modelAnswers = []answer{
		modelTurn("", contracts.ToolCall{ID: "s1", Name: contracts.SpawnToolName, Args: map[string]interface{}{
			"role": "validator", "context": map[string]interface{}{"order_id": "order-1"},
		}}),
		modelTurn("done"),
	}
	suite.gateway.spawnAnswer = okData(contracts.SpawnResponse{
		AgentID: "refund-user-a-order-1-validator-1", Result: map[string]interface{}{"content": "order found"},
	})

	code := suite.run(contracts.RoleCoordinator)

	suite.Equal(ExitDone, code)
	suite.Empty(suite.gateway.toolCalls)
	suite.Equal([]contracts.SpawnRequest{{Role: "validator", Context: map[string]interface{}{"order_id": "order-1"}}},
		suite.gateway.spawns)
	suite.Require().Len(suite.gateway.modelRequests[0].Tools, 1)
	suite.Equal(contracts.SpawnToolName, suite.gateway.modelRequests[0].Tools[0].Name)
	messages := suite.stepMessages(suite.gateway.steps[0])
	suite.Require().Len(messages, 2)
	suite.JSONEq(`{"agent_id":"refund-user-a-order-1-validator-1","result":{"content":"order found"}}`, messages[1].Content)
	suite.Equal("s1", messages[1].ToolCallID)
}

func (suite *RuntimeTestSuite) TestToolDenyIsFedBackAsAToolResult() {
	suite.gateway.modelAnswers = []answer{
		modelTurn("", contracts.ToolCall{ID: "p1", Name: "payout", Args: map[string]interface{}{"order_id": "order-1"}}),
		modelTurn("could not pay"),
	}
	suite.gateway.toolAnswers["payout"] = denyAnswer(http.StatusForbidden, contracts.ReasonNotGranted)

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitDone, code)
	messages := suite.stepMessages(suite.gateway.steps[0])
	suite.Require().Len(messages, 2)
	suite.Equal(contracts.MessageRoleTool, messages[1].Role)
	suite.JSONEq(`{"ok":false,"error":"not_granted"}`, messages[1].Content)
	last := suite.gateway.modelRequests[1].Messages
	suite.JSONEq(`{"ok":false,"error":"not_granted"}`, last[len(last)-1].Content)
}

func (suite *RuntimeTestSuite) TestToolCallLimitIsFedBackAsAToolResult() {
	suite.gateway.modelAnswers = []answer{modelTurn("", pythonCall("c1")), modelTurn("stopped")}
	suite.gateway.toolAnswers["python"] = denyAnswer(http.StatusTooManyRequests, contracts.ReasonToolCallLimit)

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitDone, code)
	suite.Len(suite.gateway.modelRequests, 2)
	messages := suite.stepMessages(suite.gateway.steps[0])
	suite.JSONEq(`{"ok":false,"error":"tool_call_limit"}`, messages[1].Content)
}

func (suite *RuntimeTestSuite) TestBudgetExhaustedEndsTheRunAsStopped() {
	suite.gateway.modelAnswers = []answer{
		modelTurn("", pythonCall("c1")),
		denyAnswer(http.StatusTooManyRequests, contracts.ReasonBudgetExhausted),
	}
	suite.gateway.toolAnswers["python"] = toolOK(map[string]interface{}{"exit_code": 0.0})

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitDone, code)
	suite.Require().Len(suite.gateway.steps, 2)
	final := suite.gateway.steps[1]
	suite.Equal(2, final.Step)
	raw, _ := json.Marshal(final.Result)
	suite.JSONEq(`{"messages":[],"done":true,"stopped":"budget_exhausted","content":"",`+
		`"last_tool_result":{"ok":true,"exit_code":0}}`, string(raw))
	suite.Len(suite.gateway.modelRequests, 2)
}

func (suite *RuntimeTestSuite) TestRecordsEveryCompletedStepWithItsMessages() {
	suite.gateway.modelAnswers = []answer{
		modelTurn("looking up", pythonCall("c1"), pythonCall("c2")),
		modelTurn("done"),
	}
	suite.gateway.toolAnswers["python"] = toolOK(map[string]interface{}{"stdout": "found"})

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitDone, code)
	suite.Require().Len(suite.gateway.steps, 2)
	suite.Equal(1, suite.gateway.steps[0].Step)
	messages := suite.stepMessages(suite.gateway.steps[0])
	suite.Require().Len(messages, 3)
	suite.Equal(contracts.MessageRoleAssistant, messages[0].Role)
	suite.Equal("looking up", messages[0].Content)
	suite.Equal([]contracts.ToolCall{pythonCall("c1"), pythonCall("c2")}, messages[0].ToolCalls)
	suite.Equal("c1", messages[1].ToolCallID)
	suite.Equal("c2", messages[2].ToolCallID)
	suite.Equal([]string{testAgentID + "-1-0", testAgentID + "-1-1"},
		[]string{suite.gateway.toolCalls[0].req.IdempotencyKey, suite.gateway.toolCalls[1].req.IdempotencyKey})
	suite.Equal(pythonCall("c1").Args, suite.gateway.toolCalls[0].req.Args)
}

func (suite *RuntimeTestSuite) TestFinalStepCarriesDoneContentAndLastToolResult() {
	suite.gateway.modelAnswers = []answer{modelTurn("", pythonCall("c1")), modelTurn("order-1 is valid")}
	suite.gateway.toolAnswers["python"] = toolOK(map[string]interface{}{"stdout": "found"})

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitDone, code)
	final := suite.gateway.steps[1]
	suite.Equal(2, final.Step)
	suite.Equal(true, final.Result[contracts.StepKeyDone])
	suite.Equal("order-1 is valid", final.Result[contracts.StepKeyContent])
	suite.Equal(map[string]interface{}{"ok": true, "stdout": "found"}, final.Result[contracts.StepKeyLastToolResult])
	suite.NotContains(final.Result, contracts.StepKeyStopped)
	messages := suite.stepMessages(final)
	suite.Require().Len(messages, 1)
	suite.Equal("order-1 is valid", messages[0].Content)
}

func (suite *RuntimeTestSuite) TestResumesFromLastCompletedStepAfterRespawn() {
	recorded := []contracts.Message{
		{Role: contracts.MessageRoleAssistant, ToolCalls: []contracts.ToolCall{pythonCall("c1")}},
		{Role: contracts.MessageRoleTool, ToolCallID: "c1", Content: `{"ok":true,"payout_id":"po-1"}`},
	}
	raw, _ := json.Marshal(recorded)
	var asRecorded interface{}
	_ = json.Unmarshal(raw, &asRecorded)
	suite.gateway.state = contracts.SelfStateResponse{
		LastCompletedStep: 1,
		Results:           []contracts.StepResult{{Step: 1, Result: map[string]interface{}{"messages": asRecorded}}},
	}
	suite.gateway.modelAnswers = []answer{modelTurn("paid")}

	code := suite.run(contracts.RoleRefund)

	suite.Equal(ExitDone, code)
	suite.Empty(suite.gateway.toolCalls)
	suite.Require().Len(suite.gateway.modelRequests, 1)
	history := suite.gateway.modelRequests[0].Messages
	suite.Require().Len(history, 4)
	suite.Equal(contracts.MessageRoleSystem, history[0].Role)
	suite.Equal(contracts.MessageRoleUser, history[1].Role)
	suite.JSONEq(`{"order_id":"order-1"}`, history[1].Content)
	suite.Equal(recorded, history[2:])
	suite.Require().Len(suite.gateway.steps, 1)
	suite.Equal(2, suite.gateway.steps[0].Step)
	suite.Equal(map[string]interface{}{"ok": true, "payout_id": "po-1"},
		suite.gateway.steps[0].Result[contracts.StepKeyLastToolResult])
}

func (suite *RuntimeTestSuite) TestUnauthenticatedExitsNonZero() {
	suite.gateway.stateAnswer = &answer{status: http.StatusUnauthorized,
		body: `{"success":false,"error":{"message":"agent not authenticated"},"reason":"unauthenticated","audit_id":"aud-1"}`}

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitFailed, code)
	suite.Empty(suite.gateway.modelRequests)
	suite.Empty(suite.gateway.steps)
}

func (suite *RuntimeTestSuite) TestUpstreamUnavailableExitsNonZero() {
	suite.gateway.modelAnswers = []answer{errorAnswer(http.StatusServiceUnavailable)}

	code := suite.run(contracts.RoleValidator)

	suite.Equal(ExitFailed, code)
	suite.Len(suite.gateway.modelRequests, 1)
	suite.Empty(suite.gateway.steps)
}

func (suite *RuntimeTestSuite) TestInvalidToolNameIsNeverSent() {
	gateway := &MockGatewayAPI{}
	bad := contracts.ToolCall{ID: "x1", Name: "../../exec", Args: map[string]interface{}{}}
	gateway.On("SelfState", mock.Anything).Return(contracts.SelfStateResponse{}, nil)
	gateway.On("CompleteModel", mock.Anything, mock.Anything).Return(contracts.ModelCompleteResponse{ToolCalls: []contracts.ToolCall{bad}}, nil).Once()
	gateway.On("CompleteModel", mock.Anything, mock.Anything).Return(contracts.ModelCompleteResponse{Message: contracts.Message{Content: "done"}}, nil).Once()
	var recorded []contracts.RecordStepRequest
	gateway.On("RecordStep", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		recorded = append(recorded, args.Get(1).(contracts.RecordStepRequest))
	}).Return(nil)
	runtime, err := NewRuntime(gateway, contracts.RoleValidator, testAgentID, `{}`)
	suite.Require().NoError(err)

	code := runtime.Run(context.Background())

	suite.Equal(ExitDone, code)
	gateway.AssertNotCalled(suite.T(), "CallTool", mock.Anything, mock.Anything, mock.Anything)
	gateway.AssertNotCalled(suite.T(), "Spawn", mock.Anything, mock.Anything)
	suite.Require().Len(recorded, 2)
	messages := suite.stepMessages(recorded[0])
	suite.Require().Len(messages, 2)
	suite.JSONEq(`{"ok":false,"error":"invalid_tool_name"}`, messages[1].Content)
}

func TestRuntimeTestSuite(t *testing.T) {
	suite.Run(t, new(RuntimeTestSuite))
}
