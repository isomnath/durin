package contracts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/suite"
	"go.yaml.in/yaml/v3"
)

// The specs are registered under these URLs. The audit URL is the $id of api/audit.schema.json, so the
// gateway spec's AuditLine $ref ('./audit.schema.json') resolves to it without any network or file load.
const (
	specBaseURL = "https://github.com/isomnath/durin/api/"
	auditURL    = specBaseURL + "audit.schema.json"
	refundURL   = specBaseURL + "refund-api.yaml"
	gatewayURL  = specBaseURL + "gateway-api.yaml"
	opsURL      = specBaseURL + "ops-api.yaml"
	execdURL    = specBaseURL + "execd-api.yaml"
	policyURL   = specBaseURL + "policy.schema.json"
)

// refusingLoader fails every load, so a $ref that does not resolve to a registered spec is a test failure.
type refusingLoader struct{}

func (refusingLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("schema drift suite loads nothing from %s, register it instead", url)
}

// driftCase pairs one Go value with the component schema of the same name.
// AllowedMissing lists schema properties the populated value may leave out of the wire.
type driftCase struct {
	spec           string
	name           string
	value          interface{}
	allowedMissing []string
}

type SchemaDriftTestSuite struct {
	suite.Suite
	compiler *jsonschema.Compiler
	docs     map[string]map[string]interface{}
	ts       time.Time
}

func (suite *SchemaDriftTestSuite) SetupTest() {
	suite.ts = time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	suite.docs = map[string]map[string]interface{}{
		auditURL:   suite.loadDoc("audit.schema.json"),
		refundURL:  suite.loadDoc("refund-api.yaml"),
		gatewayURL: suite.loadDoc("gateway-api.yaml"),
		opsURL:     suite.loadDoc("ops-api.yaml"),
		execdURL:   suite.loadDoc("execd-api.yaml"),
		policyURL:  suite.loadDoc("policy.schema.json"),
	}
	suite.compiler = jsonschema.NewCompiler()
	suite.compiler.DefaultDraft(jsonschema.Draft2020)
	suite.compiler.AssertFormat()
	suite.compiler.UseLoader(refusingLoader{})
	for url, doc := range suite.docs {
		suite.Require().NoError(suite.compiler.AddResource(url, suite.toInstance(doc)))
	}
}

// loadDoc reads one file under api/. YAML goes through JSON, so the validator sees JSON numbers only.
func (suite *SchemaDriftTestSuite) loadDoc(file string) map[string]interface{} {
	raw, err := os.ReadFile(filepath.Join("..", "api", file))
	suite.Require().NoError(err)
	var doc map[string]interface{}
	suite.Require().NoError(yaml.Unmarshal(raw, &doc))
	return doc
}

// toInstance marshals a Go value and decodes it the way the validator expects.
func (suite *SchemaDriftTestSuite) toInstance(value interface{}) interface{} {
	out, err := json.Marshal(value)
	suite.Require().NoError(err)
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(out))
	suite.Require().NoError(err)
	return instance
}

func (suite *SchemaDriftTestSuite) component(spec, name string) (*jsonschema.Schema, error) {
	return suite.compiler.Compile(spec + "#/components/schemas/" + name)
}

func (suite *SchemaDriftTestSuite) validate(spec, name string, value interface{}) error {
	schema, err := suite.component(spec, name)
	suite.Require().NoError(err, "compile %s", name)
	return schema.Validate(suite.toInstance(value))
}

func (suite *SchemaDriftTestSuite) validateAudit(value interface{}) error {
	schema, err := suite.compiler.Compile(auditURL)
	suite.Require().NoError(err)
	return schema.Validate(suite.toInstance(value))
}

// asMap marshals a Go value into a plain JSON object, so a test can break it on purpose.
func (suite *SchemaDriftTestSuite) asMap(value interface{}) map[string]interface{} {
	out, err := json.Marshal(value)
	suite.Require().NoError(err)
	var doc map[string]interface{}
	suite.Require().NoError(json.Unmarshal(out, &doc))
	return doc
}

// declaredProperties returns the property names of one component, following local allOf refs.
// The second result is true when the component admits undeclared properties.
func (suite *SchemaDriftTestSuite) declaredProperties(spec, name string) (map[string]bool, bool) {
	schemas := suite.docs[spec]["components"].(map[string]interface{})["schemas"].(map[string]interface{})
	schema, ok := schemas[name].(map[string]interface{})
	suite.Require().True(ok, "component %s missing", name)
	props := map[string]bool{}
	open := schema["additionalProperties"] == true
	if own, ok := schema["properties"].(map[string]interface{}); ok {
		for key := range own {
			props[key] = true
		}
	}
	if parts, ok := schema["allOf"].([]interface{}); ok {
		for _, part := range parts {
			ref, _ := part.(map[string]interface{})["$ref"].(string)
			if ref == "" {
				continue
			}
			inner, innerOpen := suite.declaredProperties(spec, filepath.Base(ref))
			for key := range inner {
				props[key] = true
			}
			open = open || innerOpen
		}
	}
	return props, open
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// assertNoDrift validates the value and checks both directions of the field set: every key Go writes is
// declared in the spec, and every property the spec declares is written by the populated value.
func (suite *SchemaDriftTestSuite) assertNoDrift(tc driftCase) {
	suite.NoError(suite.validate(tc.spec, tc.name, tc.value), "%s does not validate", tc.name)

	declared, open := suite.declaredProperties(tc.spec, tc.name)
	written := map[string]bool{}
	for key := range suite.asMap(tc.value) {
		written[key] = true
	}
	if !open {
		for _, key := range sortedKeys(written) {
			suite.True(declared[key], "%s: Go writes %q, the spec does not declare it", tc.name, key)
		}
	}
	allowed := map[string]bool{}
	for _, key := range tc.allowedMissing {
		allowed[key] = true
	}
	for _, key := range sortedKeys(declared) {
		if !allowed[key] {
			suite.True(written[key], "%s: the spec declares %q, the Go value does not write it", tc.name, key)
		}
	}
}

func (suite *SchemaDriftTestSuite) message() Message {
	return Message{Role: MessageRoleAssistant, Content: "checking the order", ToolCallID: "call-0",
		ToolCalls: []ToolCall{suite.toolCall()}}
}

// responseMessage is the message of a ModelCompleteResponse: the top-level tool_calls is authoritative and
// message.tool_calls is never set.
func (suite *SchemaDriftTestSuite) responseMessage() Message {
	return Message{Role: MessageRoleAssistant, Content: "checking the order"}
}

// enumAt reads the enum list at a path of object keys inside one loaded document.
func (suite *SchemaDriftTestSuite) enumAt(doc string, path ...string) []string {
	node := interface{}(suite.docs[doc])
	for _, key := range path {
		object, ok := node.(map[string]interface{})
		suite.Require().True(ok, "%s: %v is not an object at %q", doc, path, key)
		node = object[key]
	}
	values, ok := node.(map[string]interface{})["enum"].([]interface{})
	suite.Require().True(ok, "%s: no enum at %v", doc, path)
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, value.(string))
	}
	return out
}

// recorded writes one response through a contracts helper and returns the decoded body bytes.
func (suite *SchemaDriftTestSuite) recorded(write func(rw *httptest.ResponseRecorder)) interface{} {
	rw := httptest.NewRecorder()
	write(rw)
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(rw.Body.Bytes()))
	suite.Require().NoError(err)
	return instance
}

func (suite *SchemaDriftTestSuite) toolCall() ToolCall {
	return ToolCall{ID: "call-1", Name: "python", Args: map[string]interface{}{"code": "print(1)"}}
}

func (suite *SchemaDriftTestSuite) toolSpec() ToolSpec {
	return ToolSpec{Name: "python", Description: "Run Python in the sandbox.",
		InputSchema: map[string]interface{}{"type": "object"}}
}

func (suite *SchemaDriftTestSuite) usage() Usage {
	return Usage{TokensIn: 120, TokensOut: 40, CostUSD: 0.0012}
}

func (suite *SchemaDriftTestSuite) auditLine(decision, reason string) AuditLine {
	return AuditLine{TS: suite.ts, AuditID: "aud-000001", WorkflowID: "refund-user-a-order-1", AgentID: "agent-1",
		Role: RoleRefund, Tenant: "tenant-a", User: "user-a", Kind: KindTool, Target: "payout",
		Decision: decision, Reason: reason, TokensIn: 0, TokensOut: 0}
}

func (suite *SchemaDriftTestSuite) unauthenticatedLine() AuditLine {
	return AuditLine{TS: suite.ts, AuditID: "aud-000027", WorkflowID: Unknown, AgentID: Unknown, Role: Unknown,
		Tenant: Unknown, User: Unknown, Kind: KindModel, Target: Unknown, Decision: DecisionDeny,
		Reason: ReasonUnauthenticated}
}

func (suite *SchemaDriftTestSuite) stepRow() StepRow {
	return StepRow{TS: suite.ts, AuditID: "aud-000001", AgentID: "agent-1", Role: RoleValidator, Kind: KindTool,
		Target: "python", Decision: DecisionAllow, Reason: ReasonGranted, TokensIn: 0, TokensOut: 0}
}

func (suite *SchemaDriftTestSuite) agentRow() AgentRow {
	return AgentRow{AgentID: "agent-1", Role: RoleValidator, State: AgentStateRunning, TokensUsed: 120,
		TokenBudget: 4000, CostUSD: 0.5}
}

func (suite *SchemaDriftTestSuite) outcome() *RefundOutcome {
	return &RefundOutcome{Paid: true, PaymentMethodID: "pm-a-card", PayoutID: "po-000001"}
}

func (suite *SchemaDriftTestSuite) stepResult() StepResult {
	return StepResult{Step: 1, Result: map[string]interface{}{"valid": true}}
}

func (suite *SchemaDriftTestSuite) populatedCases() []driftCase {
	return []driftCase{
		{spec: refundURL, name: "CreateRefundRequest",
			value: CreateRefundRequest{UserID: "user-a", OrderID: "order-1", TicketText: "please refund"}},
		{spec: refundURL, name: "CreateRefundResponse",
			value: CreateRefundResponse{RefundID: "refund-user-a-order-1", Status: RefundStatusRunning, Joined: true}},
		{spec: refundURL, name: "RefundStatusResponse", value: RefundStatusResponse{Status: RefundStatusCompleted,
			Steps: []StepRow{suite.stepRow()}, Agents: []AgentRow{suite.agentRow()}, Outcome: suite.outcome()}},
		{spec: refundURL, name: "RefundStatusResponse", value: RefundStatusResponse{Status: RefundStatusRunning,
			Steps: []StepRow{suite.stepRow()}, Agents: []AgentRow{suite.agentRow()}},
			allowedMissing: []string{"outcome"}},
		{spec: refundURL, name: "RefundOutcome", value: *suite.outcome()},
		{spec: refundURL, name: "RefundOutcome", value: RefundOutcome{Paid: true}},
		{spec: refundURL, name: "StepRow", value: suite.stepRow()},
		{spec: refundURL, name: "AgentRow", value: suite.agentRow()},
		{spec: gatewayURL, name: "Message", value: suite.message()},
		{spec: gatewayURL, name: "ToolSpec", value: suite.toolSpec()},
		{spec: gatewayURL, name: "ToolCall", value: suite.toolCall()},
		{spec: gatewayURL, name: "Usage", value: suite.usage()},
		{spec: gatewayURL, name: "ModelCompleteRequest", value: ModelCompleteRequest{
			Messages: []Message{{Role: MessageRoleUser, Content: "refund order-1"}}, Tools: []ToolSpec{suite.toolSpec()}}},
		{spec: gatewayURL, name: "ModelCompleteResponse", value: ModelCompleteResponse{Message: suite.responseMessage(),
			ToolCalls: []ToolCall{suite.toolCall()}, Usage: suite.usage()}},
		{spec: gatewayURL, name: "ToolCallRequest", value: ToolCallRequest{
			Args: map[string]interface{}{"amount": 42.5}, IdempotencyKey: "refund-user-a-order-1"}},
		{spec: gatewayURL, name: "ToolCallResponse", value: ToolCallResponse{Result: ToolResult{OK: false,
			Error: "payment_method_inactive", Fields: map[string]interface{}{"status": 422}}}},
		{spec: gatewayURL, name: "ToolResult", value: ToolResult{OK: false, Error: "payment_method_inactive",
			Fields: map[string]interface{}{"status": 422}}},
		{spec: gatewayURL, name: "SpawnRequest", value: SpawnRequest{Role: RoleValidator,
			Context: map[string]interface{}{"order_id": "order-1"}}},
		{spec: gatewayURL, name: "SpawnResponse", value: SpawnResponse{AgentID: "agent-2",
			Result: map[string]interface{}{"valid": true}}},
		{spec: gatewayURL, name: "SelfStateResponse", value: SelfStateResponse{LastCompletedStep: 1,
			Results: []StepResult{suite.stepResult()}}},
		{spec: gatewayURL, name: "StepResult", value: suite.stepResult()},
		{spec: gatewayURL, name: "RecordStepRequest", value: RecordStepRequest{Step: 2,
			Result: map[string]interface{}{"payout_id": "po-1"}}},
		{spec: gatewayURL, name: "DenyResponse", value: DenyResponse{Success: false,
			Error: &Err{Message: "tool not granted"}, Reason: ReasonNotGranted, AuditID: "aud-000002"},
			allowedMissing: []string{"data"}},
		{spec: gatewayURL, name: "Err", value: Err{Message: "invalid request body"}},
		{spec: gatewayURL, name: "PingResponse", value: PingResponse{Message: "pong"}},
		{spec: opsURL, name: "AuditListResponse", value: AuditListResponse{
			Lines: []AuditLine{suite.auditLine(DecisionAllow, ReasonGranted), suite.unauthenticatedLine()}}},
		{spec: opsURL, name: "PingResponse", value: PingResponse{Message: "pong"}},
		{spec: execdURL, name: "ExecRequest", value: suite.execRequest()},
		{spec: execdURL, name: "ExecResult", value: ExecResult{OK: false, Error: ExecErrorExitNonzero, ExitCode: 2,
			Stdout: "", Stderr: "missing key order_id\n"}},
		{spec: execdURL, name: "ExecResult", value: suite.execResultOK(), allowedMissing: []string{"error"}},
		{spec: execdURL, name: "PingResponse", value: PingResponse{Message: "pong"}},
		{spec: execdURL, name: "Err", value: Err{Message: "invalid agent_id"}},
	}
}

func (suite *SchemaDriftTestSuite) execRequest() ExecRequest {
	return ExecRequest{AgentID: "tools-fixture-validator", WorkflowID: "refund-user-a-order-1", Tool: "python",
		Args:           map[string]interface{}{"script": "order_lookup", "user_id": "user-a", "order_id": "order-1"},
		IdempotencyKey: "refund-user-a-order-1"}
}

func (suite *SchemaDriftTestSuite) execResultOK() ExecResult {
	return ExecResult{OK: true, ExitCode: 0, Stdout: "{\"found\":false}\n", Stderr: ""}
}

func (suite *SchemaDriftTestSuite) TestAllowDenyAndUnauthenticatedAuditLinesMatchTheAuditSchema() {
	suite.NoError(suite.validateAudit(suite.auditLine(DecisionAllow, ReasonGranted)))
	suite.NoError(suite.validateAudit(suite.auditLine(DecisionDeny, ReasonCrossUser)))
	suite.NoError(suite.validateAudit(suite.unauthenticatedLine()))
}

func (suite *SchemaDriftTestSuite) TestAuditLineResolvesThroughTheGatewaySpecRef() {
	suite.NoError(suite.validate(gatewayURL, "AuditLine", suite.auditLine(DecisionAllow, ReasonGranted)))
	suite.Error(suite.validate(gatewayURL, "AuditLine", suite.auditLine(DecisionAllow, ReasonNotGranted)))
}

func (suite *SchemaDriftTestSuite) TestAuditLineWritesExactlyTheAuditSchemaProperties() {
	properties := suite.docs[auditURL]["properties"].(map[string]interface{})
	declared := map[string]bool{}
	for key := range properties {
		declared[key] = true
	}
	written := map[string]bool{}
	for key := range suite.asMap(suite.auditLine(DecisionAllow, ReasonGranted)) {
		written[key] = true
	}
	suite.Equal(sortedKeys(declared), sortedKeys(written))
}

func (suite *SchemaDriftTestSuite) TestAuditLineMissingAFieldFails() {
	for _, field := range []string{"ts", "audit_id", "reason", "tokens_out"} {
		line := suite.asMap(suite.auditLine(DecisionAllow, ReasonGranted))
		delete(line, field)
		suite.Error(suite.validateAudit(line), "missing %s must fail", field)
	}
}

func (suite *SchemaDriftTestSuite) TestAuditLineNegativeControlsFail() {
	extra := suite.asMap(suite.auditLine(DecisionAllow, ReasonGranted))
	extra["model"] = "claude"
	suite.Error(suite.validateAudit(extra), "an undeclared key must fail")

	suite.Error(suite.validateAudit(suite.auditLine(DecisionAllow, ReasonNotGranted)), "allow needs granted")
	suite.Error(suite.validateAudit(suite.auditLine(DecisionDeny, ReasonGranted)), "deny never has granted")

	unknownRole := suite.auditLine(DecisionDeny, ReasonNotGranted)
	unknownRole.Role = Unknown
	suite.Error(suite.validateAudit(unknownRole), "role unknown needs unauthenticated")

	badTime := suite.asMap(suite.auditLine(DecisionAllow, ReasonGranted))
	badTime["ts"] = "yesterday"
	suite.Error(suite.validateAudit(badTime), "ts must be a date-time")

	negative := suite.auditLine(DecisionAllow, ReasonGranted)
	negative.TokensIn = -1
	suite.Error(suite.validateAudit(negative), "tokens_in has minimum 0")
}

func (suite *SchemaDriftTestSuite) TestEveryRequestAndResponseStructMatchesItsComponentSchema() {
	for _, tc := range suite.populatedCases() {
		suite.assertNoDrift(tc)
	}
}

func (suite *SchemaDriftTestSuite) TestDenyResponseFromDenyErrorResponseFieldsMatchesTheGatewaySpec() {
	for _, reason := range DenyReasons {
		deny := DenyResponse{Error: &Err{Message: "denied"}, Reason: reason, AuditID: "aud-000003"}
		suite.NoError(suite.validate(gatewayURL, "DenyResponse", deny), "reason %s", reason)
	}
}

func (suite *SchemaDriftTestSuite) TestDenyResponseNegativeControlsFail() {
	suite.Error(suite.validate(gatewayURL, "DenyResponse",
		DenyResponse{Error: &Err{Message: "denied"}, Reason: ReasonGranted, AuditID: "aud-000004"}),
		"a deny never carries granted")
	suite.Error(suite.validate(gatewayURL, "DenyResponse",
		DenyResponse{Error: &Err{Message: "denied"}, Reason: ReasonNotGranted}), "audit_id has minLength 1")

	missingReason := suite.asMap(DenyResponse{Error: &Err{Message: "denied"}, Reason: ReasonNotGranted,
		AuditID: "aud-000005"})
	delete(missingReason, "reason")
	suite.Error(suite.validate(gatewayURL, "DenyResponse", missingReason), "reason is required")
}

func (suite *SchemaDriftTestSuite) TestWrongTypedDocumentsFailInEachSpec() {
	refund := suite.asMap(CreateRefundRequest{UserID: "user-a", OrderID: "order-1"})
	refund["user_id"] = 7
	suite.Error(suite.validate(refundURL, "CreateRefundRequest", refund), "user_id must be a string")

	badID := CreateRefundResponse{RefundID: "order-1", Status: RefundStatusRunning}
	suite.Error(suite.validate(refundURL, "CreateRefundResponse", badID), "refund_id must match refund-{user}-{order}")

	agent := suite.agentRow()
	agent.State = "sleeping"
	suite.Error(suite.validate(refundURL, "AgentRow", agent), "state is a closed enum")

	usage := suite.asMap(suite.usage())
	usage["tokens_in"] = "ten"
	suite.Error(suite.validate(gatewayURL, "Usage", usage), "tokens_in must be an integer")

	spawn := suite.asMap(SpawnRequest{Role: RoleComms, Context: map[string]interface{}{}})
	spawn["role"] = 3
	suite.Error(suite.validate(gatewayURL, "SpawnRequest", spawn), "role must be a string")

	result := suite.asMap(ToolResult{OK: true})
	result["ok"] = "yes"
	suite.Error(suite.validate(gatewayURL, "ToolResult", result), "ok must be a boolean")

	suite.Error(suite.validate(refundURL, "RefundOutcome", RefundOutcome{PaymentMethodID: "pm-a-card",
		PayoutID: "po-000001"}), "paid is always true")
	outcome := suite.asMap(suite.outcome())
	delete(outcome, "payout_id")
	suite.Error(suite.validate(refundURL, "RefundOutcome", outcome), "payout_id is required")
	status := suite.asMap(RefundStatusResponse{Status: RefundStatusCompleted, Steps: []StepRow{}, Agents: []AgentRow{}})
	status["outcome"] = nil
	suite.Error(suite.validate(refundURL, "RefundStatusResponse", status), "outcome is absent, never null")
}

// The spec accepts any role string, a role outside the catalog and coordinator included. The gateway
// answers 403 spawn_not_allowed, so the request must reach it and be audited.
func (suite *SchemaDriftTestSuite) TestSpawnRequestAcceptsAnyRoleSoTheGatewayDecides() {
	for _, role := range []string{RoleCoordinator, "admin", RoleValidator} {
		spawn := SpawnRequest{Role: role, Context: map[string]interface{}{}}
		suite.NoError(suite.validate(gatewayURL, "SpawnRequest", spawn), "role %s", role)
	}
}

func (suite *SchemaDriftTestSuite) TestToolPathParameterHasNoEnum() {
	parameters := suite.docs[gatewayURL]["paths"].(map[string]interface{})["/v1/tools/{tool}/call"].(map[string]interface{})["post"].(map[string]interface{})["parameters"].([]interface{})
	suite.Require().Len(parameters, 1)
	schema := parameters[0].(map[string]interface{})["schema"].(map[string]interface{})
	suite.Equal("string", schema["type"])
	suite.NotContains(schema, "enum", "an unknown tool is a 403 not_granted, not a schema 400")
}

// The IDs keep refund-{user_id}-{order_id} unambiguous.
func (suite *SchemaDriftTestSuite) TestCreateRefundRequestIDPatterns() {
	suite.NoError(suite.validate(refundURL, "CreateRefundRequest", CreateRefundRequest{UserID: "user-a1", OrderID: "order-42"}))
	for _, bad := range []CreateRefundRequest{
		{UserID: "user-a-b", OrderID: "order-1"},
		{UserID: "a", OrderID: "order-1"},
		{UserID: "user-A", OrderID: "order-1"},
		{UserID: "user-a", OrderID: "order_1"},
		{UserID: "user-a", OrderID: "order-1-2"},
		{UserID: "user-a", OrderID: "1"},
	} {
		suite.Error(suite.validate(refundURL, "CreateRefundRequest", bad), "%+v must fail", bad)
	}
}

// The spec's refund ID rules equal the Go constants, so the controller and the spec cannot drift.
func (suite *SchemaDriftTestSuite) TestRefundIDRulesEqualTheGoConstants() {
	schemas := suite.docs[refundURL]["components"].(map[string]interface{})["schemas"].(map[string]interface{})
	request := schemas["CreateRefundRequest"].(map[string]interface{})["properties"].(map[string]interface{})
	response := schemas["CreateRefundResponse"].(map[string]interface{})["properties"].(map[string]interface{})
	get := suite.docs[refundURL]["paths"].(map[string]interface{})["/refunds/{id}"].(map[string]interface{})["get"]
	param := get.(map[string]interface{})["parameters"].([]interface{})[0].(map[string]interface{})
	cases := []struct {
		name      string
		schema    interface{}
		pattern   interface{}
		maxLength int
	}{
		{"user_id", request["user_id"], UserIDPattern, UserIDMaxLength},
		{"order_id", request["order_id"], OrderIDPattern, OrderIDMaxLength},
		{"ticket_text", request["ticket_text"], nil, TicketTextMaxLength},
		{"refund_id", response["refund_id"], RefundIDPattern, RefundIDMaxLength},
		{"GET path id", param["schema"], RefundIDPattern, RefundIDMaxLength},
	}
	for _, tc := range cases {
		schema := tc.schema.(map[string]interface{})
		suite.Equal(tc.pattern, schema["pattern"], tc.name)
		suite.Equal(tc.maxLength, schema["maxLength"], tc.name)
	}
	suite.Equal("id", param["name"])
	suite.Equal("path", param["in"])
}

// Each length limit holds at its boundary.
func (suite *SchemaDriftTestSuite) TestRefundIDLengthLimitsHoldAtTheBoundary() {
	ten := "abcdefgh12"
	suite.NoError(suite.validate(refundURL, "CreateRefundRequest", CreateRefundRequest{UserID: "user-" + ten,
		OrderID: "order-" + ten, TicketText: strings.Repeat("x", TicketTextMaxLength)}))
	suite.NoError(suite.validate(refundURL, "CreateRefundRequest", CreateRefundRequest{UserID: "user-a",
		OrderID: "order-1", TicketText: strings.Repeat("é", TicketTextMaxLength)}), "maxLength counts characters")
	for _, bad := range []CreateRefundRequest{
		{UserID: "user-" + ten + "x", OrderID: "order-1"},
		{UserID: "user-a", OrderID: "order-" + ten + "x"},
		{UserID: "user-", OrderID: "order-1"},
		{UserID: "user-a", OrderID: "order-"},
		{UserID: "user-a", OrderID: "order-1", TicketText: strings.Repeat("x", TicketTextMaxLength+1)},
	} {
		suite.Error(suite.validate(refundURL, "CreateRefundRequest", bad), "%+v must fail", bad)
	}
	longest := "refund-user-" + ten + "-order-" + ten
	suite.Len(longest, RefundIDMaxLength)
	suite.NoError(suite.validate(refundURL, "CreateRefundResponse",
		CreateRefundResponse{RefundID: longest, Status: RefundStatusRunning}))
	for _, bad := range []string{"refund-user--order-1", "refund-user-a-order-", "refund-user-a-order-1-2",
		"refund-user-" + ten + "x-order-1", "refund-a-b"} {
		suite.Error(suite.validate(refundURL, "CreateRefundResponse",
			CreateRefundResponse{RefundID: bad, Status: RefundStatusRunning}), bad)
	}
}

// The GET path parameter compiles and holds the same rule as refund_id.
func (suite *SchemaDriftTestSuite) TestRefundPathParameterHoldsTheRefundIDRule() {
	schema, err := suite.compiler.Compile(refundURL + "#/paths/~1refunds~1{id}/get/parameters/0/schema")
	suite.Require().NoError(err)

	suite.NoError(schema.Validate("refund-user-a-order-1"))
	suite.Error(schema.Validate("refund-user--order-1"))
	suite.Error(schema.Validate("refund-user-a-order-12345678901"))
	suite.Error(schema.Validate("refund-x"))
}

// EndsOnRefundSettled is the one ends_on value of the policy schema.
func (suite *SchemaDriftTestSuite) TestEndsOnRefundSettledEqualsThePolicySchemaEnum() {
	suite.Equal([]string{EndsOnRefundSettled}, suite.enumAt(policyURL, "$defs", "role", "properties", "ends_on"))
}

// Every refund spec example validates against its own schema.
func (suite *SchemaDriftTestSuite) TestEveryRefundExampleValidates() {
	count := 0
	for _, media := range mediaObjects(suite.docs[refundURL]) {
		schema, err := suite.compiler.Compile(refundURL + "#" + media.pointer + "/schema")
		suite.Require().NoError(err, media.pointer)
		for name, example := range media.examples {
			count++
			suite.NoError(schema.Validate(suite.toInstance(example)), "%s example %s", media.pointer, name)
		}
	}
	suite.Greater(count, 15, "the examples were found")
}

// The refund API's exact 400, 404 and 503 messages, with an example each.
func (suite *SchemaDriftTestSuite) TestRefundErrorExamplesCarryThePinnedMessages() {
	doc := suite.docs[refundURL]
	object := func(node interface{}, keys ...string) map[string]interface{} {
		for _, key := range keys {
			node = node.(map[string]interface{})[key]
		}
		return node.(map[string]interface{})
	}
	messages := func(media map[string]interface{}) []string {
		var out []string
		if example, ok := media["example"]; ok {
			out = append(out, object(example, "error")["message"].(string))
		}
		named, _ := media["examples"].(map[string]interface{})
		for _, value := range named {
			out = append(out, object(value, "value", "error")["message"].(string))
		}
		sort.Strings(out)
		return out
	}
	responses := object(doc, "components", "responses")
	badRequest := object(responses, "BadRequest", "content", "application/json")
	suite.Equal([]string{"invalid request body", "order_id is invalid", "order_id is required",
		"ticket_text is longer than 2000 characters", "user_id is invalid", "user_id is required",
		"user_id user-zz is in no tenant"}, messages(badRequest))
	unavailable := object(responses, "WorkflowUnavailable")
	suite.Equal([]interface{}{ErrorUpstreamUnavailable}, unavailable["x-durin-status"])
	suite.Equal([]string{"workflow service unavailable"}, messages(object(unavailable, "content", "application/json")))
	paths := object(doc, "paths")
	for _, op := range []map[string]interface{}{object(paths, "/refunds", "post"), object(paths, "/refunds/{id}", "get")} {
		suite.Equal("#/components/responses/WorkflowUnavailable", object(op, "responses", "503")["$ref"])
	}
	notFound := object(paths, "/refunds/{id}", "get", "responses", "404")
	suite.Equal([]interface{}{ErrorNotFound}, notFound["x-durin-status"])
	suite.Equal([]string{"refund refund-user-a-order-12345678901 not found", "refund refund-user-a-order-9 not found"},
		messages(object(notFound, "content", "application/json")))
}

// An unauthenticated line has unknown in all five identity fields.
func (suite *SchemaDriftTestSuite) TestUnauthenticatedLineNeedsUnknownInEveryIdentityField() {
	suite.NoError(suite.validateAudit(suite.unauthenticatedLine()))
	known := map[string]string{"agent_id": "agent-1", "role": RoleRefund, "tenant": "acme", "user": "user-a",
		"workflow_id": "refund-user-a-order-1"}
	for field, value := range known {
		line := suite.asMap(suite.unauthenticatedLine())
		line[field] = value
		suite.Error(suite.validateAudit(line), "unauthenticated with %s %s must fail", field, value)
	}
}

// Target holds the tool name, the tier or the role, at most 64 bytes.
func (suite *SchemaDriftTestSuite) TestAuditTargetIsAtMost64Bytes() {
	line := suite.auditLine(DecisionDeny, ReasonNotGranted)
	line.Target = string(bytes.Repeat([]byte("t"), 64))
	suite.NoError(suite.validateAudit(line))
	line.Target = string(bytes.Repeat([]byte("t"), 65))
	suite.Error(suite.validateAudit(line), "a 65 byte target must fail")
}

// Message.tool_calls is never set in a model response.
func (suite *SchemaDriftTestSuite) TestModelCompleteResponseRejectsMessageToolCalls() {
	response := ModelCompleteResponse{Message: suite.message(), ToolCalls: []ToolCall{suite.toolCall()},
		Usage: suite.usage()}
	suite.Error(suite.validate(gatewayURL, "ModelCompleteResponse", response))
}

// Every Go enum constant set equals its schema enum, both ways.
func (suite *SchemaDriftTestSuite) TestGoEnumSetsEqualEverySchemaEnum() {
	rolesAndUnknown := append(append([]string{}, Roles...), Unknown)
	cases := []struct {
		name string
		goes []string
		spec []string
	}{
		{"audit reason", AuditReasons, suite.enumAt(auditURL, "properties", "reason")},
		{"audit kind", Kinds, suite.enumAt(auditURL, "properties", "kind")},
		{"audit decision", Decisions, suite.enumAt(auditURL, "properties", "decision")},
		{"audit role", rolesAndUnknown, suite.enumAt(auditURL, "properties", "role")},
		{"gateway DenyResponse reason", DenyReasons,
			suite.enumAt(gatewayURL, "components", "schemas", "DenyResponse", "properties", "reason")},
		{"gateway Message role", MessageRoles,
			suite.enumAt(gatewayURL, "components", "schemas", "Message", "properties", "role")},
		{"refund RefundState", RefundStatuses, suite.enumAt(refundURL, "components", "schemas", "RefundState")},
		{"refund AgentState", AgentStates, suite.enumAt(refundURL, "components", "schemas", "AgentState")},
		{"refund StepRow role", Roles, suite.enumAt(refundURL, "components", "schemas", "StepRow", "properties", "role")},
		{"refund StepRow kind", Kinds, suite.enumAt(refundURL, "components", "schemas", "StepRow", "properties", "kind")},
		{"refund StepRow decision", Decisions,
			suite.enumAt(refundURL, "components", "schemas", "StepRow", "properties", "decision")},
		{"refund StepRow reason", AuditReasons,
			suite.enumAt(refundURL, "components", "schemas", "StepRow", "properties", "reason")},
		{"refund AgentRow role", Roles, suite.enumAt(refundURL, "components", "schemas", "AgentRow", "properties", "role")},
		{"policy roleName", Roles, suite.enumAt(policyURL, "$defs", "roleName")},
		{"policy tier", Tiers, suite.enumAt(policyURL, "$defs", "role", "properties", "tier")},
		{"execd ExecErrorCode", ExecErrorCodes, suite.enumAt(execdURL, "components", "schemas", "ExecErrorCode")},
	}
	for _, tc := range cases {
		suite.ElementsMatch(tc.goes, tc.spec, tc.name)
		suite.Len(tc.spec, len(tc.goes), "%s has duplicates", tc.name)
	}
}

func (suite *SchemaDriftTestSuite) TestGoEnumSetsHoldTheirConstants() {
	suite.Equal([]string{"model", "tool", "spawn"}, Kinds)
	suite.Equal([]string{"allow", "deny"}, Decisions)
	suite.Equal([]string{"coordinator", "validator", "refund", "comms", "resolution"}, Roles)
	suite.Equal([]string{"system", "user", "assistant", "tool"}, MessageRoles)
	suite.Equal([]string{"running", "completed", "failed"}, RefundStatuses)
	suite.Equal([]string{"starting", "running", "completed", "failed", "cut_off"}, AgentStates)
	suite.Equal([]string{"large", "small"}, Tiers)
}

// The bytes DenyErrorResponse writes validate against DenyResponse, for every deny reason.
func (suite *SchemaDriftTestSuite) TestDenyErrorResponseBytesMatchTheDenyResponseSchema() {
	schema, err := suite.component(gatewayURL, "DenyResponse")
	suite.Require().NoError(err)
	for _, reason := range DenyReasons {
		status, ok := ReasonStatus(reason)
		suite.Require().True(ok, reason)
		body := suite.recorded(func(rw *httptest.ResponseRecorder) {
			DenyErrorResponse(rw, errors.New("tool not granted"), status, reason, "aud-000009")
		})
		suite.NoError(schema.Validate(body), "reason %s", reason)
		suite.NotContains(body.(map[string]interface{}), "data", "a deny carries no data")
	}
	granted := suite.recorded(func(rw *httptest.ResponseRecorder) {
		DenyErrorResponse(rw, errors.New("tool not granted"), ErrorGrantDenied, ReasonGranted, "aud-000010")
	})
	suite.Error(schema.Validate(granted), "a deny never carries granted")
}

// An error envelope always writes error.message, and the bytes validate against BaseResponse.
func (suite *SchemaDriftTestSuite) TestErrorResponseBytesAlwaysCarryTheMessage() {
	schema, err := suite.component(gatewayURL, "BaseResponse")
	suite.Require().NoError(err)
	body := suite.recorded(func(rw *httptest.ResponseRecorder) {
		ErrorResponse(rw, errors.New(""), ErrorInternalServer)
	})
	suite.NoError(schema.Validate(body))
	suite.Equal(map[string]interface{}{"message": ""}, body.(map[string]interface{})["error"])
}

// SuccessResponse writes nil required collections as [] and {}, at any depth, and the bytes validate
// against each envelope.
func (suite *SchemaDriftTestSuite) TestSuccessResponseWritesNilCollectionsAsEmpty() {
	cases := []struct {
		spec     string
		envelope string
		data     interface{}
		want     string
	}{
		{gatewayURL, "ModelCompleteEnvelope",
			ModelCompleteResponse{Message: Message{Role: MessageRoleAssistant, Content: "done"}},
			`{"success":true,"data":{"message":{"role":"assistant","content":"done"},"tool_calls":[],` +
				`"usage":{"tokens_in":0,"tokens_out":0,"cost_usd":0}}}`},
		{gatewayURL, "ModelCompleteEnvelope",
			ModelCompleteResponse{Message: Message{Role: MessageRoleAssistant, Content: ""},
				ToolCalls: []ToolCall{{ID: "call-1", Name: "python"}}},
			`{"success":true,"data":{"message":{"role":"assistant","content":""},` +
				`"tool_calls":[{"id":"call-1","name":"python","args":{}}],"usage":{"tokens_in":0,"tokens_out":0,"cost_usd":0}}}`},
		{gatewayURL, "ToolCallEnvelope", ToolCallResponse{Result: ToolResult{OK: true}},
			`{"success":true,"data":{"result":{"ok":true}}}`},
		{gatewayURL, "SpawnEnvelope", SpawnResponse{AgentID: "refund-user-a-order-2-validator-1"},
			`{"success":true,"data":{"agent_id":"refund-user-a-order-2-validator-1","result":{}}}`},
		{gatewayURL, "SelfStateEnvelope", SelfStateResponse{},
			`{"success":true,"data":{"last_completed_step":0,"results":[]}}`},
		{gatewayURL, "SelfStateEnvelope", SelfStateResponse{LastCompletedStep: 1, Results: []StepResult{{Step: 1}}},
			`{"success":true,"data":{"last_completed_step":1,"results":[{"step":1,"result":{}}]}}`},
		{opsURL, "AuditListEnvelope", AuditListResponse{}, `{"success":true,"data":{"lines":[]}}`},
		{opsURL, "AuditListEnvelope", &AuditListResponse{}, `{"success":true,"data":{"lines":[]}}`},
		{refundURL, "RefundStatusEnvelope", RefundStatusResponse{Status: RefundStatusRunning},
			`{"success":true,"data":{"status":"running","steps":[],"agents":[]}}`},
	}
	for _, tc := range cases {
		rw := httptest.NewRecorder()
		SuccessResponse(rw, tc.data, SuccessOK)

		suite.Equal(tc.want, rw.Body.String(), tc.envelope)
		schema, err := suite.component(tc.spec, tc.envelope)
		suite.Require().NoError(err, tc.envelope)
		instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(rw.Body.Bytes()))
		suite.Require().NoError(err)
		suite.NoError(schema.Validate(instance), tc.envelope)
	}
}

func (suite *SchemaDriftTestSuite) TestSuccessResponseLeavesNilDataOutAndKeepsFilledValues() {
	rw := httptest.NewRecorder()
	SuccessResponse(rw, nil, SuccessOK)
	suite.Equal(`{"success":true}`, rw.Body.String())

	rw = httptest.NewRecorder()
	line := suite.auditLine(DecisionAllow, ReasonGranted)
	SuccessResponse(rw, AuditListResponse{Lines: []AuditLine{line}}, SuccessOK)
	suite.Equal(`{"success":true,"data":{"lines":[{"ts":"2026-12-19T21:00:00Z","audit_id":"aud-000001",`+
		`"workflow_id":"refund-user-a-order-1","agent_id":"agent-1","role":"refund","tenant":"tenant-a",`+
		`"user":"user-a","kind":"tool","target":"payout","decision":"allow","reason":"granted","tokens_in":0,`+
		`"tokens_out":0}]}}`, rw.Body.String())

	rw = httptest.NewRecorder()
	SuccessResponse(rw, ToolCallResponse{Result: ToolResult{OK: true, Fields: map[string]interface{}{
		"records": []interface{}{map[string]interface{}{"user_id": "user-a"}}, "note": nil}}}, SuccessOK)
	suite.Equal(`{"success":true,"data":{"result":{"note":null,"ok":true,"records":[{"user_id":"user-a"}]}}}`,
		rw.Body.String(), "free-form tool fields are written as given")
}

func (suite *SchemaDriftTestSuite) TestOpsSpecAuditLineResolvesToTheAuditSchema() {
	suite.NoError(suite.validate(opsURL, "AuditLine", suite.unauthenticatedLine()))
	bad := AuditListResponse{Lines: []AuditLine{suite.auditLine(DecisionAllow, ReasonNotGranted)}}
	suite.Error(suite.validate(opsURL, "AuditListResponse", bad), "every line must validate")
	nilLines := suite.asMap(AuditListResponse{})
	suite.Error(suite.validate(opsURL, "AuditListResponse", nilLines), "raw nil lines is null and must fail")
}

func (suite *SchemaDriftTestSuite) TestUnknownComponentNameDoesNotCompile() {
	_, err := suite.component(gatewayURL, "ModelCompleteRequests")
	suite.Error(err)
	_, err = suite.component(refundURL, "Message")
	suite.Error(err, "Message lives in the gateway spec only")
}

// Zero values: nil slices and maps marshal to null and the specs are non-nullable, and empty strings miss
// enums and minLength. So a zero-value struct is not a valid wire value for most types. The contract is that
// implementers fill required fields and send [] and {} for empty collections. The two tests below pin it.
func (suite *SchemaDriftTestSuite) TestZeroValueStructsFailWhereTheSpecRequiresValues() {
	failing := []driftCase{
		{spec: refundURL, name: "CreateRefundRequest", value: CreateRefundRequest{}},
		{spec: refundURL, name: "CreateRefundResponse", value: CreateRefundResponse{}},
		{spec: refundURL, name: "RefundStatusResponse", value: RefundStatusResponse{}},
		{spec: refundURL, name: "RefundOutcome", value: RefundOutcome{}},
		{spec: refundURL, name: "StepRow", value: StepRow{}},
		{spec: refundURL, name: "AgentRow", value: AgentRow{}},
		{spec: gatewayURL, name: "Message", value: Message{}},
		{spec: gatewayURL, name: "ToolSpec", value: ToolSpec{}},
		{spec: gatewayURL, name: "ToolCall", value: ToolCall{}},
		{spec: gatewayURL, name: "ModelCompleteRequest", value: ModelCompleteRequest{}},
		{spec: gatewayURL, name: "ModelCompleteResponse", value: ModelCompleteResponse{}},
		{spec: gatewayURL, name: "ToolCallRequest", value: ToolCallRequest{}},
		{spec: gatewayURL, name: "SpawnRequest", value: SpawnRequest{}},
		{spec: gatewayURL, name: "SpawnResponse", value: SpawnResponse{}},
		{spec: gatewayURL, name: "SelfStateResponse", value: SelfStateResponse{}},
		{spec: gatewayURL, name: "StepResult", value: StepResult{}},
		{spec: gatewayURL, name: "RecordStepRequest", value: RecordStepRequest{}},
		{spec: gatewayURL, name: "DenyResponse", value: DenyResponse{}},
	}
	for _, tc := range failing {
		suite.Error(suite.validate(tc.spec, tc.name, tc.value), "zero %s must fail", tc.name)
	}

	passing := []driftCase{
		{spec: gatewayURL, name: "Usage", value: Usage{}},
		{spec: gatewayURL, name: "ToolResult", value: ToolResult{}},
		{spec: gatewayURL, name: "ToolCallResponse", value: ToolCallResponse{}},
	}
	for _, tc := range passing {
		suite.NoError(suite.validate(tc.spec, tc.name, tc.value), "zero %s is a valid wire value", tc.name)
	}
}

func (suite *SchemaDriftTestSuite) TestNilCollectionsFailAndEmptyCollectionsPass() {
	cases := []struct {
		spec  string
		name  string
		nils  interface{}
		empty interface{}
	}{
		{refundURL, "RefundStatusResponse", RefundStatusResponse{Status: RefundStatusRunning},
			RefundStatusResponse{Status: RefundStatusRunning, Steps: []StepRow{}, Agents: []AgentRow{}}},
		{gatewayURL, "ToolSpec", ToolSpec{Name: "python", Description: "Run Python."},
			ToolSpec{Name: "python", Description: "Run Python.", InputSchema: map[string]interface{}{}}},
		{gatewayURL, "ToolCall", ToolCall{ID: "call-1", Name: "python"},
			ToolCall{ID: "call-1", Name: "python", Args: map[string]interface{}{}}},
		{gatewayURL, "ModelCompleteRequest", ModelCompleteRequest{},
			ModelCompleteRequest{Messages: []Message{}, Tools: []ToolSpec{}}},
		{gatewayURL, "ModelCompleteResponse",
			ModelCompleteResponse{Message: Message{Role: MessageRoleAssistant, Content: "done"}},
			ModelCompleteResponse{Message: Message{Role: MessageRoleAssistant, Content: "done"}, ToolCalls: []ToolCall{}}},
		{gatewayURL, "ToolCallRequest", ToolCallRequest{IdempotencyKey: "refund-user-a-order-1"},
			ToolCallRequest{Args: map[string]interface{}{}, IdempotencyKey: "refund-user-a-order-1"}},
		{gatewayURL, "SpawnRequest", SpawnRequest{Role: RoleComms},
			SpawnRequest{Role: RoleComms, Context: map[string]interface{}{}}},
		{gatewayURL, "SpawnResponse", SpawnResponse{AgentID: "agent-2"},
			SpawnResponse{AgentID: "agent-2", Result: map[string]interface{}{}}},
		{gatewayURL, "SelfStateResponse", SelfStateResponse{}, SelfStateResponse{Results: []StepResult{}}},
		{gatewayURL, "StepResult", StepResult{Step: 1}, StepResult{Step: 1, Result: map[string]interface{}{}}},
		{gatewayURL, "RecordStepRequest", RecordStepRequest{Step: 1},
			RecordStepRequest{Step: 1, Result: map[string]interface{}{}}},
	}
	for _, tc := range cases {
		suite.Error(suite.validate(tc.spec, tc.name, tc.nils), "%s with nil collections must fail", tc.name)
		suite.NoError(suite.validate(tc.spec, tc.name, tc.empty), "%s with empty collections must pass", tc.name)
	}
}

// The execd request has no credentials property and no room for one, so a credential can only
// travel as a header. Credentials is json:"-", so the marshalled request validates and holds no key.
func (suite *SchemaDriftTestSuite) TestExecRequestCannotCarryACredential() {
	req := suite.execRequest()
	req.Credentials = map[string]string{"X-API-Key": "canary-mockprovider-key-0001"}
	suite.NoError(suite.validate(execdURL, "ExecRequest", req))
	suite.NotContains(suite.asMap(req), "credentials")

	smuggled := suite.asMap(suite.execRequest())
	smuggled["credentials"] = map[string]interface{}{"X-API-Key": "canary-mockprovider-key-0001"}
	suite.Error(suite.validate(execdURL, "ExecRequest", smuggled), "a credentials field must fail")
}

// The 400 rules of POST /v1/run are in the request schema.
func (suite *SchemaDriftTestSuite) TestExecRequestNegativeControlsFail() {
	for _, bad := range []string{"", "-lead", "Upper", "a/b", "../x", "a_b", strings.Repeat("a", 64)} {
		req := suite.execRequest()
		req.AgentID = bad
		suite.Error(suite.validate(execdURL, "ExecRequest", req), "agent_id %q must fail", bad)
	}
	longest := suite.execRequest()
	longest.AgentID = strings.Repeat("a", 63)
	suite.NoError(suite.validate(execdURL, "ExecRequest", longest), "a 63 byte agent_id passes")

	emptyTool := suite.execRequest()
	emptyTool.Tool = ""
	suite.Error(suite.validate(execdURL, "ExecRequest", emptyTool), "an empty tool must fail")

	for _, field := range []string{"agent_id", "tool"} {
		missing := suite.asMap(suite.execRequest())
		delete(missing, field)
		suite.Error(suite.validate(execdURL, "ExecRequest", missing), "missing %s must fail", field)
	}

	extra := suite.asMap(suite.execRequest())
	extra["cmd"] = "sh -c id"
	suite.Error(suite.validate(execdURL, "ExecRequest", extra), "an unknown top-level field must fail")
}

// Ok true never carries error, ok false always carries one of the five codes.
func (suite *SchemaDriftTestSuite) TestExecResultErrorRulesHold() {
	for _, code := range ExecErrorCodes {
		failed := ExecResult{OK: false, Error: code, ExitCode: ExecExitNotRun}
		suite.NoError(suite.validate(execdURL, "ExecResult", failed), "code %s", code)
	}

	okWithError := suite.execResultOK()
	okWithError.Error = ExecErrorTimeout
	suite.Error(suite.validate(execdURL, "ExecResult", okWithError), "ok true with an error must fail")

	failedWithoutError := ExecResult{OK: false, ExitCode: 1}
	suite.Error(suite.validate(execdURL, "ExecResult", failedWithoutError), "ok false without an error must fail")

	gatewayCode := ExecResult{OK: false, Error: ExecErrorExecFailed, ExitCode: ExecExitNotRun}
	suite.Error(suite.validate(execdURL, "ExecResult", gatewayCode), "exec_failed is the gateway's code, not execd's")

	belowMinusOne := ExecResult{OK: false, Error: ExecErrorTimeout, ExitCode: -2}
	suite.Error(suite.validate(execdURL, "ExecResult", belowMinusOne), "exit_code has minimum -1")

	extra := suite.asMap(suite.execResultOK())
	extra["credentials"] = "x"
	suite.Error(suite.validate(execdURL, "ExecResult", extra), "an unknown field must fail")
}

func (suite *SchemaDriftTestSuite) TestExecResultEnvelopeBytesMatchTheExecdSpec() {
	schema, err := suite.component(execdURL, "ExecResultEnvelope")
	suite.Require().NoError(err)
	cases := []struct {
		result ExecResult
		want   string
	}{
		{suite.execResultOK(), `{"success":true,"data":{"ok":true,"exit_code":0,"stdout":"{\"found\":false}\n","stderr":""}}`},
		{ExecResult{OK: false, Error: ExecErrorCommandNotAllowed, ExitCode: ExecExitNotRun},
			`{"success":true,"data":{"ok":false,"error":"command_not_allowed","exit_code":-1,"stdout":"","stderr":""}}`},
	}
	for _, tc := range cases {
		rw := httptest.NewRecorder()
		SuccessResponse(rw, tc.result, SuccessOK)

		suite.Equal(tc.want, rw.Body.String())
		instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(rw.Body.Bytes()))
		suite.Require().NoError(err)
		suite.NoError(schema.Validate(instance))
	}
}

// Every example in the execd, gateway and mock provider specs validates against its own schema, so an
// example cannot drift from the shape it documents.
func (suite *SchemaDriftTestSuite) TestEveryExecdGatewayAndMockProviderExampleValidates() {
	mockURL := specBaseURL + "mockprovider-api.yaml"
	mockDoc := suite.loadDoc("mockprovider-api.yaml")
	suite.Require().NoError(suite.compiler.AddResource(mockURL, suite.toInstance(mockDoc)))
	docs := map[string]map[string]interface{}{execdURL: suite.docs[execdURL], gatewayURL: suite.docs[gatewayURL],
		mockURL: mockDoc}
	count := 0
	for spec, doc := range docs {
		for _, media := range mediaObjects(doc) {
			schema, err := suite.compiler.Compile(spec + "#" + media.pointer + "/schema")
			suite.Require().NoError(err, media.pointer)
			for name, example := range media.examples {
				count++
				suite.NoError(schema.Validate(suite.toInstance(example)), "%s %s example %s", spec, media.pointer, name)
			}
		}
	}
	suite.Greater(count, 30, "the examples were found")
}

// The mock provider examples use the seed IDs, so a reader sees the same methods the provider seeds.
func (suite *SchemaDriftTestSuite) TestMockProviderExamplesUseTheSeedIDs() {
	doc := suite.loadDoc("mockprovider-api.yaml")
	exampleAt := func(path, method, code string) interface{} {
		media := doc["paths"].(map[string]interface{})[path].(map[string]interface{})[method].(map[string]interface{})["responses"].(map[string]interface{})[code].(map[string]interface{})["content"].(map[string]interface{})["application/json"].(map[string]interface{})
		return media["example"]
	}
	methods, err := json.Marshal(exampleAt("/users/{id}/payment-methods", "get", "200"))
	suite.Require().NoError(err)
	suite.JSONEq(`{"success":true,"data":{"user_id":"user-a","payment_methods":[`+
		`{"id":"pm-a-card","type":"card","status":"active"},`+
		`{"id":"pm-a-card-expired","type":"card","status":"expired"},`+
		`{"id":"pm-a-wallet","type":"wallet","status":"active"}]}}`, string(methods))

	inactive := doc["paths"].(map[string]interface{})["/payouts"].(map[string]interface{})["post"].(map[string]interface{})["responses"].(map[string]interface{})["422"].(map[string]interface{})["content"].(map[string]interface{})["application/json"].(map[string]interface{})["examples"].(map[string]interface{})["inactive"].(map[string]interface{})["value"]
	inactiveJSON, err := json.Marshal(inactive)
	suite.Require().NoError(err)
	suite.JSONEq(`{"success":false,"error":{"message":"payment method pm-a-card-expired is not active"}}`,
		string(inactiveJSON))

	countBadRequest := doc["paths"].(map[string]interface{})["/payouts"].(map[string]interface{})["get"].(map[string]interface{})["responses"].(map[string]interface{})["400"].(map[string]interface{})
	suite.Equal([]interface{}{"ERROR_BAD_REQUEST"}, countBadRequest["x-durin-status"])
	missingKey := countBadRequest["content"].(map[string]interface{})["application/json"].(map[string]interface{})["examples"].(map[string]interface{})["missing_idempotency_key"].(map[string]interface{})["value"]
	missingKeyJSON, err := json.Marshal(missingKey)
	suite.Require().NoError(err)
	suite.JSONEq(`{"success":false,"error":{"message":"idempotency_key is required"}}`, string(missingKeyJSON))
}

// mediaObject is one application/json media object of a spec: its JSON pointer and its examples by name.
type mediaObject struct {
	pointer  string
	examples map[string]interface{}
}

// mediaObjects lists every application/json media object with a schema in one spec, in request bodies,
// path responses and components.responses, with its single example and its named examples.
func mediaObjects(doc map[string]interface{}) []mediaObject {
	escape := func(key string) string {
		return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
	}
	var out []mediaObject
	collect := func(pointer string, holder interface{}) {
		object, _ := holder.(map[string]interface{})
		content, _ := object["content"].(map[string]interface{})
		media, _ := content["application/json"].(map[string]interface{})
		if media == nil || media["schema"] == nil {
			return
		}
		examples := map[string]interface{}{}
		if example, ok := media["example"]; ok {
			examples["example"] = example
		}
		if named, ok := media["examples"].(map[string]interface{}); ok {
			for name, value := range named {
				examples[name] = value.(map[string]interface{})["value"]
			}
		}
		out = append(out, mediaObject{pointer: pointer + "/content/application~1json", examples: examples})
	}
	paths, _ := doc["paths"].(map[string]interface{})
	for path, item := range paths {
		methods, _ := item.(map[string]interface{})
		for method, op := range methods {
			operation, ok := op.(map[string]interface{})
			if !ok {
				continue
			}
			opPointer := "/paths/" + escape(path) + "/" + method
			collect(opPointer+"/requestBody", operation["requestBody"])
			responses, _ := operation["responses"].(map[string]interface{})
			for code, response := range responses {
				collect(opPointer+"/responses/"+code, response)
			}
		}
	}
	components, _ := doc["components"].(map[string]interface{})
	responses, _ := components["responses"].(map[string]interface{})
	for name, response := range responses {
		collect("/components/responses/"+name, response)
	}
	return out
}

func TestSchemaDriftTestSuite(t *testing.T) {
	suite.Run(t, new(SchemaDriftTestSuite))
}
