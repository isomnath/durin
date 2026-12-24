package contracts

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type TypesContractTestSuite struct {
	suite.Suite
	ts time.Time
}

func (suite *TypesContractTestSuite) SetupTest() {
	suite.ts = time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
}

func (suite *TypesContractTestSuite) marshal(value interface{}) string {
	out, err := json.Marshal(value)
	suite.Require().NoError(err)
	return string(out)
}

func (suite *TypesContractTestSuite) TestCreateRefundRequestUsesSnakeCaseAndOmitsEmptyTicketText() {
	suite.Equal(`{"user_id":"user-a","order_id":"order-1"}`,
		suite.marshal(CreateRefundRequest{UserID: "user-a", OrderID: "order-1"}))
	suite.Equal(`{"user_id":"user-a","order_id":"order-1","ticket_text":"refund please"}`,
		suite.marshal(CreateRefundRequest{UserID: "user-a", OrderID: "order-1", TicketText: "refund please"}))
}

func (suite *TypesContractTestSuite) TestCreateRefundResponseKeepsJoinedFalseOnTheWire() {
	suite.Equal(`{"refund_id":"refund-user-a-order-1","status":"running","joined":false}`,
		suite.marshal(CreateRefundResponse{RefundID: "refund-user-a-order-1", Status: RefundStatusRunning}))
}

func (suite *TypesContractTestSuite) TestRefundStatusResponseWritesStepAndAgentRows() {
	response := RefundStatusResponse{
		Status: RefundStatusRunning,
		Steps: []StepRow{{TS: suite.ts, AuditID: "aud-1", AgentID: "agent-1", Role: RoleValidator, Kind: KindTool,
			Target: "python", Decision: DecisionAllow, Reason: ReasonGranted}},
		Agents: []AgentRow{{AgentID: "agent-1", Role: RoleValidator, State: AgentStateRunning, TokensUsed: 120,
			TokenBudget: 4000, CostUSD: 0.5}},
	}

	suite.Equal(`{"status":"running","steps":[{"ts":"2026-12-19T21:00:00Z","audit_id":"aud-1","agent_id":"agent-1",`+
		`"role":"validator","kind":"tool","target":"python","decision":"allow","reason":"granted","tokens_in":0,"tokens_out":0}],`+
		`"agents":[{"agent_id":"agent-1","role":"validator","state":"running","tokens_used":120,"token_budget":4000,"cost_usd":0.5}]}`,
		suite.marshal(response))
}

func (suite *TypesContractTestSuite) TestAuditLineWritesAllThirteenFieldsEvenWhenZero() {
	line := AuditLine{TS: suite.ts, AuditID: "aud-1", WorkflowID: Unknown, AgentID: Unknown, Role: Unknown,
		Tenant: Unknown, User: Unknown, Kind: KindModel, Target: "complete", Decision: DecisionDeny,
		Reason: ReasonUnauthenticated}

	suite.Equal(`{"ts":"2026-12-19T21:00:00Z","audit_id":"aud-1","workflow_id":"unknown","agent_id":"unknown",`+
		`"role":"unknown","tenant":"unknown","user":"unknown","kind":"model","target":"complete","decision":"deny",`+
		`"reason":"unauthenticated","tokens_in":0,"tokens_out":0}`, suite.marshal(line))
}

func (suite *TypesContractTestSuite) TestModelCompleteTypesUseThePinnedFieldNames() {
	request := ModelCompleteRequest{
		Messages: []Message{{Role: MessageRoleUser, Content: "check order-1"}},
		Tools:    []ToolSpec{{Name: "python", Description: "run a script", InputSchema: map[string]interface{}{"type": "object"}}},
	}
	call := ToolCall{ID: "call-1", Name: "python", Args: map[string]interface{}{"script": "check.py"}}
	response := ModelCompleteResponse{
		Message:   Message{Role: MessageRoleAssistant, Content: ""},
		ToolCalls: []ToolCall{call},
		Usage:     Usage{TokensIn: 10, TokensOut: 5, CostUSD: 0.25},
	}

	suite.Equal(`{"messages":[{"role":"user","content":"check order-1"}],`+
		`"tools":[{"name":"python","description":"run a script","input_schema":{"type":"object"}}]}`, suite.marshal(request))
	suite.Equal(`{"message":{"role":"assistant","content":""},`+
		`"tool_calls":[{"id":"call-1","name":"python","args":{"script":"check.py"}}],`+
		`"usage":{"tokens_in":10,"tokens_out":5,"cost_usd":0.25}}`, suite.marshal(response))
}

func (suite *TypesContractTestSuite) TestToolCallTypesUseThePinnedFieldNames() {
	request := ToolCallRequest{Args: map[string]interface{}{"order_id": "order-1"}, IdempotencyKey: "refund-user-a-order-1"}

	suite.Equal(`{"args":{"order_id":"order-1"},"idempotency_key":"refund-user-a-order-1"}`, suite.marshal(request))
}

func (suite *TypesContractTestSuite) TestToolResultFlattensOkErrorAndFreeFormFields() {
	failed := ToolCallResponse{Result: ToolResult{OK: false, Error: "payment_method_inactive"}}
	succeeded := ToolCallResponse{Result: ToolResult{OK: true, Fields: map[string]interface{}{"payout_id": "p-1", "ok": "ignored"}}}

	suite.Equal(`{"result":{"error":"payment_method_inactive","ok":false}}`, suite.marshal(failed))
	suite.Equal(`{"result":{"ok":true,"payout_id":"p-1"}}`, suite.marshal(succeeded))
}

func (suite *TypesContractTestSuite) TestToolResultRoundTripsThroughJSON() {
	var result ToolResult

	suite.NoError(json.Unmarshal([]byte(`{"ok":false,"error":"exit 1","stdout":"x"}`), &result))
	suite.Equal(ToolResult{OK: false, Error: "exit 1", Fields: map[string]interface{}{"stdout": "x"}}, result)

	suite.NoError(json.Unmarshal([]byte(`{"ok":true}`), &result))
	suite.Equal(ToolResult{OK: true}, result)
}

func (suite *TypesContractTestSuite) TestToolResultRejectsMalformedJSON() {
	var result ToolResult

	suite.Error(json.Unmarshal([]byte(`[1]`), &result))
	suite.Error(json.Unmarshal([]byte(`{"ok":"yes"}`), &result))
	suite.Error(json.Unmarshal([]byte(`{"ok":true,"error":5}`), &result))
}

func (suite *TypesContractTestSuite) TestSpawnAndSelfTypesUseThePinnedFieldNames() {
	suite.Equal(`{"role":"validator","context":{"order_id":"order-1"}}`,
		suite.marshal(SpawnRequest{Role: RoleValidator, Context: map[string]interface{}{"order_id": "order-1"}}))
	suite.Equal(`{"agent_id":"agent-2","result":{"valid":true}}`,
		suite.marshal(SpawnResponse{AgentID: "agent-2", Result: map[string]interface{}{"valid": true}}))
	suite.Equal(`{"last_completed_step":1,"results":[{"step":1,"result":{"valid":true}}]}`,
		suite.marshal(SelfStateResponse{LastCompletedStep: 1,
			Results: []StepResult{{Step: 1, Result: map[string]interface{}{"valid": true}}}}))
	suite.Equal(`{"step":2,"result":{"done":true}}`,
		suite.marshal(RecordStepRequest{Step: 2, Result: map[string]interface{}{"done": true}}))
}

func (suite *TypesContractTestSuite) TestModelRequestCarriesAgentRoleAndMaxTokens() {
	request := ModelRequest{AgentID: "gateway-fixture-budget", Role: RoleValidator, Tier: TierSmall, MaxTokens: 600,
		Messages: []Message{{Role: MessageRoleUser, Content: "hi"}}, Tools: []ToolSpec{}}

	suite.Equal(`{"agent_id":"gateway-fixture-budget","role":"validator","workflow_id":"","user_id":"","tenant":"",`+
		`"tier":"small","max_tokens":600,"messages":[{"role":"user","content":"hi"}],"tools":[]}`,
		suite.marshal(request))
}

// The request carries the verified workflow, user and tenant for the router's log fields.
func (suite *TypesContractTestSuite) TestModelRequestCarriesWorkflowUserAndTenant() {
	request := ModelRequest{AgentID: "refund-user-a-order-1-coordinator", Role: RoleCoordinator,
		WorkflowID: "refund-user-a-order-1", UserID: "user-a", Tenant: "acme", Tier: TierLarge, MaxTokens: 1}

	suite.Equal(`{"agent_id":"refund-user-a-order-1-coordinator","role":"coordinator",`+
		`"workflow_id":"refund-user-a-order-1","user_id":"user-a","tenant":"acme","tier":"large","max_tokens":1,`+
		`"messages":null,"tools":null}`, suite.marshal(request))
}

// The pod spec carries the untrusted context for AGENT_CONTEXT.
func (suite *TypesContractTestSuite) TestAgentPodSpecCarriesTheContext() {
	spec := AgentPodSpec{WorkflowID: "refund-user-a-order-1", AgentID: "refund-user-a-order-1-coordinator",
		Role: RoleCoordinator, UserID: "user-a", Tenant: "acme", Attempt: 1, Image: "agent-coordinator:dev",
		Context: map[string]interface{}{"user_id": "user-a", "order_id": "order-1", "ticket_text": "refund"}}

	suite.Equal(`{"workflow_id":"refund-user-a-order-1","agent_id":"refund-user-a-order-1-coordinator",`+
		`"role":"coordinator","user_id":"user-a","tenant":"acme","attempt":1,"image":"agent-coordinator:dev",`+
		`"context":{"order_id":"order-1","ticket_text":"refund","user_id":"user-a"}}`, suite.marshal(spec))
}

// A step signal is the 13-field audit line plus the model cost next to it.
func (suite *TypesContractTestSuite) TestStepSignalCarriesTheLineAndTheCost() {
	signal := StepSignal{Line: AuditLine{TS: suite.ts, AuditID: "aud-000001", Kind: KindModel}, CostUSD: 0.25}

	out := suite.marshal(signal)

	suite.Equal(`{"line":{"ts":"2026-12-19T21:00:00Z","audit_id":"aud-000001","workflow_id":"","agent_id":"",`+
		`"role":"","tenant":"","user":"","kind":"model","target":"","decision":"","reason":"","tokens_in":0,`+
		`"tokens_out":0},"cost_usd":0.25}`, out)
	var back StepSignal
	suite.Require().NoError(json.Unmarshal([]byte(out), &back))
	suite.Equal(signal, back)
}

// The secret keys are the names in secrets.example.yaml.
func (suite *TypesContractTestSuite) TestSecretKeysEqualTheSecretsFileNames() {
	suite.Equal("ANTHROPIC_API_KEY", SecretAnthropicAPIKey)
	suite.Equal("MOCKPROVIDER_API_KEY", SecretMockProviderAPIKey)
}

func (suite *TypesContractTestSuite) TestExecRequestNeverMarshalsCredentials() {
	request := ExecRequest{AgentID: "gateway-fixture-refund", WorkflowID: "refund-user-a-order-1", Tool: "payout",
		Args: map[string]interface{}{"order_id": "order-1"}, IdempotencyKey: "refund-user-a-order-1",
		Credentials: map[string]string{"X-API-Key": "canary-value-123"}}

	out := suite.marshal(request)

	suite.Equal(`{"agent_id":"gateway-fixture-refund","workflow_id":"refund-user-a-order-1","tool":"payout",`+
		`"args":{"order_id":"order-1"},"idempotency_key":"refund-user-a-order-1"}`, out)
	suite.NotContains(out, "canary-value-123")
	suite.NotContains(out, "credentials")
}

func (suite *TypesContractTestSuite) TestAuditListResponseUsesThePinnedFieldName() {
	suite.Equal(`{"lines":[]}`, suite.marshal(AuditListResponse{Lines: []AuditLine{}}))
}

func (suite *TypesContractTestSuite) TestErrAlwaysWritesMessage() {
	suite.Equal(`{"message":""}`, suite.marshal(Err{}))
}

func (suite *TypesContractTestSuite) TestDomainTypesUseSnakeCaseFieldNames() {
	suite.Equal(`{"agent_id":"a","role":"refund","user_id":"user-a","tenant":"t1","workflow_id":"refund-user-a-order-1"}`,
		suite.marshal(AgentIdentity{AgentID: "a", Role: RoleRefund, UserID: "user-a", Tenant: "t1", WorkflowID: "refund-user-a-order-1"}))
	suite.Equal(`{"allow":false,"reason":"not_granted"}`, suite.marshal(Decision{Reason: ReasonNotGranted}))
	suite.Equal(PodState("gone"), PodGone)
}

func TestTypesContractTestSuite(t *testing.T) {
	suite.Run(t, new(TypesContractTestSuite))
}
