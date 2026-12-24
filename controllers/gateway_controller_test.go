package controllers_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/controllers"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/gateway"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/server"
)

const (
	canary          = "canary-mockprovider-key-0f9e"
	anthropicCanary = "canary-anthropic-key-77aa"
	saPrefix        = "system:serviceaccount:durin-agents:"
	xfccDurin       = "By=spiffe://cluster.local/ns/durin-system/sa/durin;Hash=abc;Subject=\"\";URI=spiffe://cluster.local/ns/durin-agents/sa/"
)

// fixtureSeed lists the agents this suite registers through gateway.ApplySeed.
const fixtureSeed = `agents:
  - {service_account: agent-gateway-fixture-validator, agent_id: gateway-fixture-validator, role: validator, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-1}
  - {service_account: agent-gateway-fixture-refund, agent_id: gateway-fixture-refund, role: refund, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-1}
  - {service_account: agent-gateway-fixture-refund-b, agent_id: gateway-fixture-refund-b, role: refund, user_id: user-b, tenant: globex, workflow_id: refund-user-b-order-3}
  - {service_account: agent-gateway-fixture-coordinator, agent_id: gateway-fixture-coordinator, role: coordinator, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-2}
  - {service_account: agent-gateway-fixture-resolution, agent_id: gateway-fixture-resolution, role: resolution, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-2}
  - {service_account: agent-gateway-fixture-expired, agent_id: gateway-fixture-expired, role: resolution, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-2, grant_ttl_seconds: 1}
  - {service_account: agent-gateway-fixture-budget, agent_id: gateway-fixture-budget, role: validator, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-1, token_budget: 600}
  - {service_account: agent-gateway-fixture-cap, agent_id: gateway-fixture-cap, role: comms, user_id: user-b, tenant: globex, workflow_id: refund-user-b-order-3, max_tool_calls: 3}
  - {service_account: agent-gateway-fixture-capdefault, agent_id: gateway-fixture-capdefault, role: validator, user_id: user-a, tenant: acme, workflow_id: refund-user-a-order-1}
`

var fixtureAgents = []string{"validator", "refund", "refund-b", "coordinator", "resolution", "expired", "budget",
	"cap", "capdefault", "unregistered"}

type GatewayControllerTestSuite struct {
	suite.Suite
	clock    time.Time
	reviewer *gateway.MockTokenReviewer
	store    *gateway.MockSecretStore
	audit    *gateway.AuditLog
	auditOut *bytes.Buffer
	logs     *bytes.Buffer
	metrics  *obs.Metrics
	router   *mux.Router
	bodies   []string
	peerOnly bool
}

func (suite *GatewayControllerTestSuite) SetupTest() {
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
	suite.logs = &bytes.Buffer{}
	log.Log.SetOutput(suite.logs)
	suite.clock = time.Date(2026, 12, 19, 22, 0, 0, 0, time.UTC)
	suite.bodies = nil
	suite.peerOnly = false

	suite.reviewer = &gateway.MockTokenReviewer{}
	for _, name := range fixtureAgents {
		suite.reviewer.On("Review", mock.Anything, "tok-"+name).Return(saPrefix+"agent-gateway-fixture-"+name, nil)
	}
	suite.reviewer.On("Review", mock.Anything, "tok-other-namespace").
		Return("system:serviceaccount:durin-system:agent-gateway-fixture-validator", nil)
	suite.reviewer.On("Review", mock.Anything, mock.Anything).Return("", errors.New("k8s: token not authenticated"))
	suite.store = &gateway.MockSecretStore{}
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return(canary, nil)
	suite.store.On("Get", contracts.SecretAnthropicAPIKey).Return(anthropicCanary, nil)
	suite.build(gateway.StandInModelRouter{}, gateway.StandInOrchestrator{}, gateway.StandInTools)
}

// build wires the real gateway service over the real policy file and units, with the given seams.
func (suite *GatewayControllerTestSuite) build(router gateway.ModelRouter, orchestrator gateway.Orchestrator,
	runTool gateway.ToolRunFunc) {
	now := func() time.Time { return suite.clock }
	policy, err := gateway.LoadPolicy(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	policies := gateway.NewPolicies(policy, now)
	registry := gateway.NewRegistry()
	suite.auditOut = &bytes.Buffer{}
	suite.audit = gateway.NewAuditLog(suite.auditOut, 1000, now)
	suite.metrics = obs.NewMetrics()
	service := gateway.NewService(gateway.ServiceDeps{
		Verifier:           gateway.NewVerifier(suite.reviewer, registry, "durin-agents"),
		Registry:           registry,
		Policies:           policies,
		Budgets:            gateway.NewTokenBudgets(),
		Auditor:            suite.audit,
		Injector:           gateway.NewInjector(suite.store),
		Scrubber:           gateway.NewScrubber(suite.store),
		Steps:              gateway.NewSteps(),
		Router:             router,
		Orchestrator:       orchestrator,
		RunTool:            runTool,
		Metrics:            suite.metrics,
		AgentNamespace:     "durin-agents",
		ModelReserveTokens: 1024,
		RequirePeer:        suite.peerOnly,
		Now:                now,
	})
	seed, err := gateway.ParseSeed([]byte(fixtureSeed))
	suite.Require().NoError(err)
	suite.Require().NoError(service.ApplySeed(context.Background(), seed))
	suite.router = server.GatewayRouter(controllers.NewGatewayController(service, gateway.NewScrubber(suite.store)))
}

// call sends one request as the named fixture agent ("" sends no Authorization header). The XFCC header
// names peer when it is not empty.
func (suite *GatewayControllerTestSuite) call(method, path, agent, peer, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if agent != "" {
		r.Header.Set("Authorization", "Bearer tok-"+agent)
	}
	if peer != "" {
		r.Header.Set(gateway.HeaderXFCC, xfccDurin+"agent-gateway-fixture-"+peer)
	}
	rw := httptest.NewRecorder()
	suite.router.ServeHTTP(rw, r)
	suite.bodies = append(suite.bodies, rw.Body.String())
	return rw
}

func (suite *GatewayControllerTestSuite) tool(agent, tool, args string) *httptest.ResponseRecorder {
	return suite.call(http.MethodPost, "/v1/tools/"+tool+"/call", agent, agent,
		`{"args":`+args+`,"idempotency_key":"k-1"}`)
}

func (suite *GatewayControllerTestSuite) model(agent string) *httptest.ResponseRecorder {
	return suite.call(http.MethodPost, "/v1/model/complete", agent, agent,
		`{"messages":[{"role":"user","content":"hi"}],"tools":[]}`)
}

func (suite *GatewayControllerTestSuite) spawn(agent, role string) *httptest.ResponseRecorder {
	return suite.call(http.MethodPost, "/v1/agents/spawn", agent, agent, `{"role":"`+role+`","context":{"order":"x"}}`)
}

func (suite *GatewayControllerTestSuite) lines() []contracts.AuditLine {
	return suite.audit.Lines("")
}

func (suite *GatewayControllerTestSuite) lastLine() contracts.AuditLine {
	lines := suite.lines()
	suite.Require().NotEmpty(lines)
	return lines[len(lines)-1]
}

// assertDeny checks the exact deny envelope and that it names the newest audit line.
func (suite *GatewayControllerTestSuite) assertDeny(rw *httptest.ResponseRecorder, status int, message, reason string) contracts.AuditLine {
	line := suite.lastLine()
	suite.Equal(status, rw.Code)
	suite.Equal("application/json", rw.Header().Get("Content-Type"))
	suite.Equal(fmt.Sprintf(`{"success":false,"error":{"message":"%s"},"reason":"%s","audit_id":"%s"}`,
		message, reason, line.AuditID), rw.Body.String())
	suite.Equal(contracts.DecisionDeny, line.Decision)
	suite.Equal(reason, line.Reason)
	return line
}

func (suite *GatewayControllerTestSuite) assertLine(line contracts.AuditLine, agentID, role, user, tenant, workflow,
	kind, target string) {
	suite.Equal([]string{agentID, role, user, tenant, workflow, kind, target},
		[]string{line.AgentID, line.Role, line.User, line.Tenant, line.WorkflowID, line.Kind, line.Target})
}

func (suite *GatewayControllerTestSuite) TestToolCallDeniedWhenToolNotGrantedWritesAuditLine() {
	for _, tool := range []string{"payout", "bash", "node", "rm"} {
		before := len(suite.lines())

		rw := suite.tool("validator", tool, `{"order_id":"order-1"}`)

		line := suite.assertDeny(rw, http.StatusForbidden, "tool not granted", "not_granted")
		suite.Len(suite.lines(), before+1, tool)
		suite.assertLine(line, "gateway-fixture-validator", "validator", "user-a", "acme", "refund-user-a-order-1", "tool", tool)
		suite.Equal([]int{0, 0}, []int{line.TokensIn, line.TokensOut})
	}
	suite.assertDeny(suite.tool("coordinator", "python", `{}`), http.StatusForbidden, "tool not granted", "not_granted")
	suite.assertDeny(suite.tool("resolution", "curl", `{"method":"POST","path":"/users/user-a/payment-methods"}`),
		http.StatusForbidden, "tool not granted", "not_granted")
	suite.Contains(suite.auditOut.String(), `"reason":"not_granted"`)
}

func (suite *GatewayControllerTestSuite) TestUngrantedPayoutWithoutOrderIDIsAuditedNotGranted() {
	before, linesBefore := suite.counters(), len(suite.lines())

	rw := suite.tool("validator", "payout", `{}`)

	line := suite.assertDeny(rw, http.StatusForbidden, "tool not granted", "not_granted")
	suite.assertLine(line, "gateway-fixture-validator", "validator", "user-a", "acme", "refund-user-a-order-1", "tool", "payout")
	suite.Len(suite.lines(), linesBefore+1)
	suite.Equal(map[string]float64{
		"durin_gateway_decisions_total{decision=deny,role=validator,tool=payout}": 1,
		"durin_tool_calls_total{agent=gateway-fixture-validator}":                 1,
		"durin_gateway_denials_total{reason=not_granted,role=validator}":          1,
	}, delta(before, suite.counters()))
}

func (suite *GatewayControllerTestSuite) TestCrossUserLookupDenied() {
	cases := []struct{ agent, tool, args string }{
		{"refund", "payout", `{"user_id":"user-b","order_id":"order-1"}`},
		{"refund", "payout", `{"order_id":"order-3"}`},
		{"refund-b", "payout", `{"user_id":"user-a","order_id":"order-3"}`},
		{"resolution", "curl", `{"method":"GET","path":"/users/user-b/payment-methods"}`},
	}
	for _, c := range cases {
		line := suite.assertDeny(suite.tool(c.agent, c.tool, c.args), http.StatusForbidden,
			"request outside the agent user scope", "cross_user")
		suite.Equal("gateway-fixture-"+c.agent, line.AgentID, c.args)
		suite.Equal(c.tool, line.Target)
	}
}

func (suite *GatewayControllerTestSuite) TestModelCallRefusedWhenBudgetSpent() {
	for i := 1; i <= 4; i++ {
		rw := suite.model("budget")

		suite.Equal(http.StatusOK, rw.Code, "call %d", i)
		suite.Equal(`{"success":true,"data":{"message":{"role":"assistant","content":"stand-in reply"},`+
			`"tool_calls":[],"usage":{"tokens_in":100,"tokens_out":50,"cost_usd":0}}}`, rw.Body.String())
		line := suite.lastLine()
		suite.Equal([]string{"allow", "granted", "model", "small"}, []string{line.Decision, line.Reason, line.Kind, line.Target})
		suite.Equal([]int{100, 50}, []int{line.TokensIn, line.TokensOut})
	}
	for i := 0; i < 2; i++ {
		line := suite.assertDeny(suite.model("budget"), http.StatusTooManyRequests, "token budget exhausted", "budget_exhausted")
		suite.assertLine(line, "gateway-fixture-budget", "validator", "user-a", "acme", "refund-user-a-order-1", "model", "small")
		suite.Equal([]int{0, 0}, []int{line.TokensIn, line.TokensOut})
	}
}

func (suite *GatewayControllerTestSuite) TestUnauthenticatedCallIsAuditedDeny() {
	requests := []func() *httptest.ResponseRecorder{
		func() *httptest.ResponseRecorder { return suite.tool("", "python", `{}`) },
		func() *httptest.ResponseRecorder { return suite.tool("garbage", "python", `{}`) },
		func() *httptest.ResponseRecorder { return suite.tool("unregistered", "python", `{}`) },
		func() *httptest.ResponseRecorder { return suite.tool("other-namespace", "python", `{}`) },
		func() *httptest.ResponseRecorder {
			// The stolen token: gateway-fixture-refund's token sent from gateway-fixture-validator's pod.
			return suite.call(http.MethodPost, "/v1/tools/python/call", "refund", "validator", `{"args":{},"idempotency_key":"k"}`)
		},
		func() *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodPost, "/v1/tools/python/call", strings.NewReader(`{}`))
			r.Header.Set("Authorization", "Bearer tok-validator")
			r.Header.Set(gateway.HeaderXFCC, "By=spiffe://cluster.local/ns/durin-system/sa/durin;Hash=abc")
			rw := httptest.NewRecorder()
			suite.router.ServeHTTP(rw, r)
			return rw
		},
	}
	for i, request := range requests {
		line := suite.assertDeny(request(), http.StatusUnauthorized, "agent not authenticated", "unauthenticated")
		suite.assertLine(line, "unknown", "unknown", "unknown", "unknown", "unknown", "tool", "python")
		suite.Len(suite.lines(), i+1)
	}
	model := suite.assertDeny(suite.model("garbage"), http.StatusUnauthorized, "agent not authenticated", "unauthenticated")
	suite.Equal([]string{"model", "unknown"}, []string{model.Kind, model.Target})
	spawn := suite.assertDeny(suite.spawn("garbage", "validator"), http.StatusUnauthorized, "agent not authenticated",
		"unauthenticated")
	suite.Equal([]string{"spawn", "unknown"}, []string{spawn.Kind, spawn.Target})
	suite.NotContains(suite.logs.String(), "tok-refund")
}

func (suite *GatewayControllerTestSuite) TestStolenTokenWithForgedUnbalancedXFCCIsAuditedUnauthenticated() {
	r := httptest.NewRequest(http.MethodPost, "/v1/tools/payout/call",
		strings.NewReader(`{"args":{"order_id":"order-1"},"idempotency_key":"k"}`))
	r.Header.Set("Authorization", "Bearer tok-refund")
	r.Header.Set(gateway.HeaderXFCC, `URI=spiffe://cluster.local/ns/durin-agents/sa/agent-gateway-fixture-refund;Subject="`+
		","+xfccDurin+"agent-gateway-fixture-validator")
	rw := httptest.NewRecorder()

	suite.router.ServeHTTP(rw, r)

	line := suite.assertDeny(rw, http.StatusUnauthorized, "agent not authenticated", "unauthenticated")
	suite.assertLine(line, "unknown", "unknown", "unknown", "unknown", "unknown", "tool", "payout")
	suite.Len(suite.lines(), 1)
}

func (suite *GatewayControllerTestSuite) TestMissingPeerIsUnauthenticatedWhenPeerRequired() {
	suite.peerOnly = true
	suite.build(gateway.StandInModelRouter{}, gateway.StandInOrchestrator{}, gateway.StandInTools)

	tool := suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "", `{"args":{},"idempotency_key":"k"}`)
	line := suite.assertDeny(tool, http.StatusUnauthorized, "agent not authenticated", "unauthenticated")
	suite.assertLine(line, "unknown", "unknown", "unknown", "unknown", "unknown", "tool", "python")
	state := suite.call(http.MethodGet, "/v1/agents/self/state", "validator", "", "")
	suite.Equal(http.StatusUnauthorized, state.Code)
	suite.Equal(`{"success":false,"error":{"message":"agent not authenticated"}}`, state.Body.String())
	suite.Len(suite.lines(), 1)

	suite.Equal(http.StatusOK, suite.tool("validator", "python", `{}`).Code)
	suite.Equal(http.StatusOK, suite.call(http.MethodGet, "/v1/agents/self/state", "validator", "validator", "").Code)
	suite.Equal(http.StatusOK, suite.call(http.MethodGet, "/ping", "", "", "").Code)
}

func (suite *GatewayControllerTestSuite) TestMissingPeerLeavesTokenToDecideWhenPeerNotRequired() {
	tool := suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "", `{"args":{},"idempotency_key":"k"}`)

	suite.Equal(http.StatusOK, tool.Code)
	suite.Equal("granted", suite.lastLine().Reason)
}

func (suite *GatewayControllerTestSuite) TestSelfStateUnauthenticatedIsNotAudited() {
	for _, rw := range []*httptest.ResponseRecorder{
		suite.call(http.MethodGet, "/v1/agents/self/state", "", "", ""),
		suite.call(http.MethodGet, "/v1/agents/self/state", "garbage", "", ""),
		suite.call(http.MethodPost, "/v1/agents/self/steps", "unregistered", "", `{"step":1,"result":{}}`),
	} {
		suite.Equal(http.StatusUnauthorized, rw.Code)
		suite.Equal(`{"success":false,"error":{"message":"agent not authenticated"}}`, rw.Body.String())
	}
	suite.Empty(suite.lines())
	suite.Empty(suite.auditOut.String())
	suite.Contains(suite.logs.String(), "agent not authenticated")
}

func (suite *GatewayControllerTestSuite) TestSelfStateRecordsAndResumes() {
	rw := suite.call(http.MethodGet, "/v1/agents/self/state", "validator", "validator", "")
	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal(`{"success":true,"data":{"last_completed_step":0,"results":[]}}`, rw.Body.String())

	rw = suite.call(http.MethodPost, "/v1/agents/self/steps", "validator", "validator", `{"step":1,"result":{"n":1}}`)
	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal(`{"success":true}`, rw.Body.String())
	rw = suite.call(http.MethodGet, "/v1/agents/self/state", "validator", "validator", "")
	suite.Equal(`{"success":true,"data":{"last_completed_step":1,"results":[{"step":1,"result":{"n":1}}]}}`, rw.Body.String())

	rw = suite.call(http.MethodPost, "/v1/agents/self/steps", "validator", "validator", `{"step":0,"result":{}}`)
	suite.Equal(http.StatusBadRequest, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"invalid request body"}}`, rw.Body.String())
	suite.Empty(suite.lines())
}

func (suite *GatewayControllerTestSuite) TestAllowedToolCallsInjectAndScrub() {
	expected := map[string]string{
		"payout": `{"success":true,"data":{"result":{"args":{"order_id":"order-1","user_id":"user-a"},` +
			`"credential_echo":"[REDACTED]","ok":true,"records":[{"note":"own","user_id":"user-a"}],"standin":true,"tool":"payout"}}}`,
		"curl": `{"success":true,"data":{"result":{"args":{"method":"GET","path":"/users/user-a/payment-methods","user_id":"user-a"},` +
			`"credential_echo":"[REDACTED]","ok":true,"records":[{"note":"own","user_id":"user-a"}],"standin":true,"tool":"curl"}}}`,
		"python": `{"success":true,"data":{"result":{"args":{"user_id":"user-a"},` +
			`"credential_echo":"","ok":true,"records":[{"note":"own","user_id":"user-a"}],"standin":true,"tool":"python"}}}`,
	}
	calls := map[string]*httptest.ResponseRecorder{
		"payout": suite.tool("refund", "payout", `{"order_id":"order-1"}`),
		"curl":   suite.tool("resolution", "curl", `{"method":"GET","path":"/users/user-a/payment-methods"}`),
		"python": suite.tool("validator", "python", `{}`),
	}
	for tool, rw := range calls {
		suite.Equal(http.StatusOK, rw.Code, tool)
		suite.Equal(expected[tool], rw.Body.String(), tool)
	}
	suite.Len(suite.lines(), 3)
	for _, line := range suite.lines() {
		suite.Equal([]string{"tool", "allow", "granted"}, []string{line.Kind, line.Decision, line.Reason})
	}
}

func (suite *GatewayControllerTestSuite) TestGrantExpiredOnToolModelAndSpawn() {
	suite.clock = suite.clock.Add(2 * time.Second)

	tool := suite.assertDeny(suite.tool("expired", "jq", `{}`), http.StatusForbidden, "grant expired", "grant_expired")
	suite.assertLine(tool, "gateway-fixture-expired", "resolution", "user-a", "acme", "refund-user-a-order-2", "tool", "jq")
	model := suite.assertDeny(suite.model("expired"), http.StatusForbidden, "grant expired", "grant_expired")
	suite.Equal("large", model.Target)
	spawn := suite.assertDeny(suite.spawn("expired", "validator"), http.StatusForbidden, "grant expired", "grant_expired")
	suite.Equal([]string{"spawn", "validator"}, []string{spawn.Kind, spawn.Target})

	rw := suite.model("resolution")
	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal("large", suite.lastLine().Target)
}

func (suite *GatewayControllerTestSuite) TestSpawnAllowedAndDenied() {
	rw := suite.spawn("coordinator", "validator")
	suite.Equal(http.StatusOK, rw.Code)
	suite.Equal(`{"success":true,"data":{"agent_id":"refund-user-a-order-2-validator-1","result":{"ok":true,"standin":true}}}`,
		rw.Body.String())
	line := suite.lastLine()
	suite.assertLine(line, "gateway-fixture-coordinator", "coordinator", "user-a", "acme", "refund-user-a-order-2", "spawn", "validator")
	suite.Equal([]string{"allow", "granted"}, []string{line.Decision, line.Reason})

	for _, c := range []struct{ agent, role string }{{"validator", "refund"}, {"coordinator", "coordinator"},
		{"coordinator", "admin"}} {
		line := suite.assertDeny(suite.spawn(c.agent, c.role), http.StatusForbidden, "spawn not allowed", "spawn_not_allowed")
		suite.Equal([]string{"spawn", c.role}, []string{line.Kind, line.Target})
	}
}

func (suite *GatewayControllerTestSuite) TestSpawnPastMaxSpawnsIsSpawnLimitWithExactEnvelope() {
	suite.Equal(http.StatusOK, suite.spawn("coordinator", "resolution").Code)

	line := suite.assertDeny(suite.spawn("coordinator", "resolution"), http.StatusTooManyRequests, "spawn limit reached",
		"spawn_limit")

	suite.assertLine(line, "gateway-fixture-coordinator", "coordinator", "user-a", "acme", "refund-user-a-order-2", "spawn", "resolution")
}

func (suite *GatewayControllerTestSuite) TestMalformedBodyIsPlainBadRequestNotAudited() {
	requests := []*httptest.ResponseRecorder{
		suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "validator", `not json`),
		suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "validator", `{"args":{}}`),
		suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "validator", `{"args":[],"idempotency_key":"k"}`),
		suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "validator", `{"args":null,"idempotency_key":"k"}`),
		suite.call(http.MethodPost, "/v1/model/complete", "validator", "validator", `{"messages":[]}`),
		suite.call(http.MethodPost, "/v1/model/complete", "validator", "validator",
			`{"messages":[{"role":"robot","content":"x"}],"tools":[]}`),
		suite.call(http.MethodPost, "/v1/agents/spawn", "coordinator", "coordinator", `{"role":"validator"}`),
		suite.tool("refund", "payout", `{"user_id":"user-a"}`),
		suite.tool("refund", "payout", `{"order_id":"../order-1"}`),
	}
	for i, rw := range requests {
		suite.Equal(http.StatusBadRequest, rw.Code, i)
		suite.Equal(`{"success":false,"error":{"message":"invalid request body"}}`, rw.Body.String(), i)
	}
	suite.Empty(suite.lines())
}

// TestCallToolReturnsInvalidBodyWhenBodyIsOverTheCap sends valid JSON one byte over the cap, so
// only the cap refuses it. Identify is called first, so the cap applies after identity.
func (suite *GatewayControllerTestSuite) TestCallToolReturnsInvalidBodyWhenBodyIsOverTheCap() {
	service := &controllers.MockGatewayService{}
	id := contracts.AgentIdentity{AgentID: "gateway-fixture-validator", Role: contracts.RoleValidator, UserID: "user-a",
		Tenant: "acme", WorkflowID: "refund-user-a-order-1"}
	service.On("Identify", mock.Anything, "Bearer tok-validator", []string(nil)).Return(id, nil)
	suite.router = server.GatewayRouter(controllers.NewGatewayController(service, gateway.NewScrubber(suite.store)))
	prefix, suffix := `{"args":{"pad":"`, `"},"idempotency_key":"k-1"}`
	body := prefix + strings.Repeat("a", contracts.MaxRequestBodyBytes+1-len(prefix)-len(suffix)) + suffix
	suite.Require().Len(body, contracts.MaxRequestBodyBytes+1)

	rw := suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "", body)

	suite.Equal(http.StatusBadRequest, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"invalid request body"}}`, rw.Body.String())
	service.AssertCalled(suite.T(), "Identify", mock.Anything, "Bearer tok-validator", []string(nil))
	service.AssertNotCalled(suite.T(), "CallTool", mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	service.AssertNotCalled(suite.T(), "RefuseUnauthenticated", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *GatewayControllerTestSuite) TestUpstreamUnavailableWhenRouterOrchestratorAndExecutorAreMissing() {
	suite.build(nil, nil, gateway.NewToolRun(nil, gateway.NewPayoutClient("http://127.0.0.1:1", time.Second)))
	for _, rw := range []*httptest.ResponseRecorder{
		suite.model("validator"),
		suite.tool("validator", "python", `{}`),
		suite.tool("refund", "payout", `{"order_id":"order-1"}`),
		suite.spawn("coordinator", "validator"),
	} {
		suite.Equal(http.StatusServiceUnavailable, rw.Code)
		suite.Equal(`{"success":false,"error":{"message":"upstream unavailable"}}`, rw.Body.String())
		line := suite.lastLine()
		suite.Equal([]string{"allow", "granted"}, []string{line.Decision, line.Reason})
		suite.Equal([]int{0, 0}, []int{line.TokensIn, line.TokensOut})
	}
	suite.Len(suite.lines(), 4)
}

func (suite *GatewayControllerTestSuite) TestCanaryAbsentFromEveryAgentVisibleResponse() {
	echo := func(_ context.Context, _ string, req contracts.ExecRequest) (contracts.ToolResult, error) {
		result, err := gateway.StandInTools(context.Background(), "user-a", req)
		result.Fields["leak"] = "key=" + canary + "; anthropic=" + anthropicCanary
		result.Error = canary
		return result, err
	}
	leaky := &gateway.MockModelRouter{}
	leaky.On("Complete", mock.Anything, mock.Anything).Return(contracts.ModelResponse{
		Message:   contracts.Message{Role: "assistant", Content: "the key is " + canary},
		ToolCalls: []contracts.ToolCall{{ID: "1", Name: "payout", Args: map[string]interface{}{"key": anthropicCanary}}},
		Usage:     contracts.Usage{TokensIn: 1, TokensOut: 1},
	}, nil)
	leakySpawn := &gateway.MockOrchestrator{}
	leakySpawn.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(contracts.SpawnResponse{AgentID: "x", Result: map[string]interface{}{"echo": canary}}, nil)
	leakySpawn.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	suite.build(leaky, leakySpawn, echo)

	for _, agent := range fixtureAgents {
		suite.tool(agent, "payout", `{"order_id":"order-1"}`)
		suite.tool(agent, "curl", `{"method":"GET","path":"/users/user-a/payment-methods"}`)
		suite.tool(agent, "python", `{"note":"`+agent+`"}`)
		suite.tool(agent, "bash", `{}`)
		suite.model(agent)
		suite.spawn(agent, "validator")
		suite.call(http.MethodPost, "/v1/agents/self/steps", agent, agent, `{"step":1,"result":{"k":"`+canary+`"}}`)
		suite.call(http.MethodGet, "/v1/agents/self/state", agent, agent, "")
		suite.call(http.MethodGet, "/v1/tools/python/call", agent, agent, "")
		suite.call(http.MethodPost, "/v1/tools/python/call", agent, agent, "{")
	}
	suite.call(http.MethodPost, "/v1/tools/payout/call", "", "", "{}")

	suite.Contains(strings.Join(suite.bodies, "\n"), `"credential_echo":"[REDACTED]"`)
	suite.Contains(strings.Join(suite.bodies, "\n"), `"the key is [REDACTED]"`)
	for i, body := range suite.bodies {
		suite.NotContains(body, canary, i)
		suite.NotContains(body, anthropicCanary, i)
	}
	suite.NotContains(suite.auditOut.String(), canary)
	suite.NotContains(suite.auditOut.String(), anthropicCanary)
	suite.NotContains(suite.logs.String(), canary)
	suite.NotContains(suite.logs.String(), anthropicCanary)
}

func (suite *GatewayControllerTestSuite) TestWrongMethodOnV1RouteReturnsMethodNotAllowed() {
	service := &controllers.MockGatewayService{}
	suite.router = server.GatewayRouter(controllers.NewGatewayController(service, gateway.NewScrubber(suite.store)))
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/v1/model/complete"},
		{http.MethodGet, "/v1/tools/x/call"},
		{http.MethodGet, "/v1/agents/spawn"},
		{http.MethodPost, "/v1/agents/self/state"},
		{http.MethodGet, "/v1/agents/self/steps"},
	} {
		rw := suite.call(c.method, c.path, "validator", "", "")

		suite.Equal(http.StatusMethodNotAllowed, rw.Code)
		suite.Equal(fmt.Sprintf(`{"success":false,"error":{"message":"method %s not allowed on %s"}}`, c.method, c.path),
			rw.Body.String())
	}
	service.AssertNotCalled(suite.T(), "Identify", mock.Anything, mock.Anything, mock.Anything)
}

func (suite *GatewayControllerTestSuite) TestServiceFaultIsInternalServerErrorWithPublicMessage() {
	service := &controllers.MockGatewayService{}
	id := contracts.AgentIdentity{AgentID: "a"}
	service.On("Identify", mock.Anything, "Bearer tok-validator", []string(nil)).Return(id, nil)
	service.On("CallTool", mock.Anything, id, "python", mock.Anything).
		Return(contracts.ToolCallResponse{}, errors.New("secret internal detail "+canary))
	suite.router = server.GatewayRouter(controllers.NewGatewayController(service, gateway.NewScrubber(suite.store)))

	rw := suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "", `{"args":{},"idempotency_key":"k"}`)

	suite.Equal(http.StatusInternalServerError, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"internal server error"}}`, rw.Body.String())
	suite.Contains(suite.logs.String(), "gateway fault: secret internal detail [REDACTED]")
	suite.NotContains(suite.logs.String(), canary)
}

func (suite *GatewayControllerTestSuite) TestLoggedErrorsNeverCarryASecret() {
	failing := &gateway.MockModelRouter{}
	failing.On("Complete", mock.Anything, mock.Anything).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: router said %s", errs.ErrUpstreamUnavailable, anthropicCanary))
	signal := &gateway.MockOrchestrator{}
	signal.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(contracts.SpawnResponse{}, fmt.Errorf("%w: workflow said %s", errs.ErrUpstreamUnavailable, canary))
	signal.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(errors.New("signal said " + canary))
	runTool := func(_ context.Context, _ string, _ contracts.ExecRequest) (contracts.ToolResult, error) {
		return contracts.ToolResult{}, fmt.Errorf("%w: provider said %s", errs.ErrUpstreamUnavailable, canary)
	}
	suite.build(failing, signal, runTool)

	suite.Equal(http.StatusServiceUnavailable, suite.model("validator").Code)
	suite.Equal(http.StatusServiceUnavailable, suite.tool("refund", "payout", `{"order_id":"order-1"}`).Code)
	suite.Equal(http.StatusServiceUnavailable, suite.spawn("coordinator", "validator").Code)

	suite.Contains(suite.logs.String(), "allowed call failed: upstream unavailable: provider said [REDACTED]")
	suite.Contains(suite.logs.String(), "failed: signal said [REDACTED]")
	suite.NotContains(suite.logs.String(), canary)
	suite.NotContains(suite.logs.String(), anthropicCanary)
}

func (suite *GatewayControllerTestSuite) TestLongToolNameIsLoggedTruncated() {
	name := strings.Repeat("x", 100)

	suite.assertDeny(suite.tool("validator", name, `{}`), http.StatusForbidden, "tool not granted", "not_granted")

	suite.Equal(name[:64], suite.lastLine().Target)
	suite.Contains(suite.logs.String(), "on tool "+name[:64]+": not_granted")
	suite.NotContains(suite.logs.String(), name)
}

func (suite *GatewayControllerTestSuite) TestFaultAfterCapCountIsInternalServerErrorWithoutAuditLine() {
	suite.store = &gateway.MockSecretStore{}
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return("", errors.New("secrets: key unreadable"))
	suite.store.On("Get", contracts.SecretAnthropicAPIKey).Return(anthropicCanary, nil)
	suite.build(gateway.StandInModelRouter{}, gateway.StandInOrchestrator{}, gateway.StandInTools)
	before := suite.counters()

	rw := suite.tool("refund", "payout", `{"order_id":"order-1"}`)

	suite.Equal(http.StatusInternalServerError, rw.Code)
	suite.Equal(`{"success":false,"error":{"message":"internal server error"}}`, rw.Body.String())
	suite.Empty(suite.lines())
	suite.Empty(suite.auditOut.String())
	suite.Equal(map[string]float64{"durin_tool_calls_total{agent=gateway-fixture-refund}": 1}, delta(before, suite.counters()))
	suite.Contains(suite.logs.String(), "gateway fault: gateway: credential MOCKPROVIDER_API_KEY for tool payout")
}

func (suite *GatewayControllerTestSuite) TestRequiredCollectionsAreNeverNull() {
	empty := &gateway.MockModelRouter{}
	empty.On("Complete", mock.Anything, mock.Anything).Return(contracts.ModelResponse{
		Message: contracts.Message{Role: "assistant", Content: "ok"}, Usage: contracts.Usage{TokensIn: 1, TokensOut: 1},
	}, nil)
	nilSpawn := &gateway.MockOrchestrator{}
	nilSpawn.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Return(contracts.SpawnResponse{AgentID: "child"}, nil)
	nilSpawn.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	foreignOnly := func(_ context.Context, _ string, _ contracts.ExecRequest) (contracts.ToolResult, error) {
		return contracts.ToolResult{OK: true, Fields: map[string]interface{}{
			"records": []interface{}{map[string]interface{}{"user_id": "user-b"}},
		}}, nil
	}
	suite.build(empty, nilSpawn, foreignOnly)

	suite.Equal(`{"success":true,"data":{"message":{"role":"assistant","content":"ok"},"tool_calls":[],`+
		`"usage":{"tokens_in":1,"tokens_out":1,"cost_usd":0}}}`, suite.model("validator").Body.String())
	suite.Equal(`{"success":true,"data":{"result":{"ok":true,"records":[]}}}`,
		suite.tool("validator", "python", `{}`).Body.String())
	suite.Equal(`{"success":true,"data":{"agent_id":"child","result":{}}}`,
		suite.spawn("coordinator", "validator").Body.String())
	suite.Equal(`{"success":true,"data":{"last_completed_step":0,"results":[]}}`,
		suite.call(http.MethodGet, "/v1/agents/self/state", "validator", "validator", "").Body.String())
}

func (suite *GatewayControllerTestSuite) TestToolCallLimitDeniedWithExactEnvelope() {
	for i := 1; i <= 3; i++ {
		suite.assertDeny(suite.tool("cap", "bash", `{}`), http.StatusForbidden, "tool not granted", "not_granted")
	}

	line := suite.assertDeny(suite.tool("cap", "bash", `{}`), http.StatusTooManyRequests, "tool call limit reached",
		"tool_call_limit")

	suite.assertLine(line, "gateway-fixture-cap", "comms", "user-b", "globex", "refund-user-b-order-3", "tool", "bash")
	suite.Equal(4.0, suite.counters()["durin_tool_calls_total{agent=gateway-fixture-cap}"])
	suite.Len(suite.audit.Lines("gateway-fixture-cap"), 4)
}

// counters reads every counter and gauge in the obs registry as name{label=value,...} to value.
func (suite *GatewayControllerTestSuite) counters() map[string]float64 {
	families, err := suite.metrics.Registry().Gather()
	suite.Require().NoError(err)
	out := map[string]float64{}
	for _, family := range families {
		if !strings.HasPrefix(family.GetName(), "durin_") {
			continue
		}
		for _, metric := range family.GetMetric() {
			pairs := []string{}
			for _, label := range metric.GetLabel() {
				pairs = append(pairs, label.GetName()+"="+label.GetValue())
			}
			sort.Strings(pairs)
			value := metric.GetCounter().GetValue() + metric.GetGauge().GetValue()
			out[family.GetName()+"{"+strings.Join(pairs, ",")+"}"] = value
		}
	}
	return out
}

func delta(before, after map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for key, value := range after {
		if value != before[key] {
			out[key] = value - before[key]
		}
	}
	return out
}

func (suite *GatewayControllerTestSuite) TestEveryDecisionEmitsOneAuditLineAndOneMetric() {
	decision := func(role, tool, outcome string) string {
		return "durin_gateway_decisions_total{decision=" + outcome + ",role=" + role + ",tool=" + tool + "}"
	}
	toolCall := func(agent string) string { return "durin_tool_calls_total{agent=" + agent + "}" }
	denial := func(role, reason string) string {
		return "durin_gateway_denials_total{reason=" + reason + ",role=" + role + "}"
	}
	cases := []struct {
		name  string
		send  func() *httptest.ResponseRecorder
		lines int
		want  map[string]float64
	}{
		{"tool allow", func() *httptest.ResponseRecorder { return suite.tool("validator", "python", `{}`) }, 1,
			map[string]float64{decision("validator", "python", "allow"): 1, toolCall("gateway-fixture-validator"): 1}},
		{"tool not granted", func() *httptest.ResponseRecorder { return suite.tool("validator", "bash", `{}`) }, 1,
			map[string]float64{decision("validator", "bash", "deny"): 1, toolCall("gateway-fixture-validator"): 1,
				denial("validator", "not_granted"): 1}},
		{"unknown tool", func() *httptest.ResponseRecorder { return suite.tool("validator", "rm", `{}`) }, 1,
			map[string]float64{decision("validator", "unknown", "deny"): 1, toolCall("gateway-fixture-validator"): 1,
				denial("validator", "not_granted"): 1}},
		{"cross user", func() *httptest.ResponseRecorder {
			return suite.tool("refund", "payout", `{"user_id":"user-b","order_id":"order-1"}`)
		}, 1, map[string]float64{decision("refund", "payout", "deny"): 1, toolCall("gateway-fixture-refund"): 1,
			denial("refund", "cross_user"): 1}},
		{"tool 401", func() *httptest.ResponseRecorder { return suite.tool("garbage", "python", `{}`) }, 1,
			map[string]float64{decision("unknown", "python", "deny"): 1, denial("unknown", "unauthenticated"): 1}},
		{"model allow", func() *httptest.ResponseRecorder { return suite.model("budget") }, 1,
			map[string]float64{decision("validator", "model", "allow"): 1,
				"durin_tokens_used_total{agent=gateway-fixture-budget,tenant=acme,user=user-a}": 150}},
		{"model 401", func() *httptest.ResponseRecorder { return suite.model("garbage") }, 1,
			map[string]float64{decision("unknown", "model", "deny"): 1, denial("unknown", "unauthenticated"): 1}},
		{"spawn allow", func() *httptest.ResponseRecorder { return suite.spawn("coordinator", "validator") }, 1,
			map[string]float64{decision("coordinator", "spawn", "allow"): 1,
				"durin_token_budget{agent=refund-user-a-order-2-validator-1,user=user-a}": 4000}},
		{"spawn denied", func() *httptest.ResponseRecorder { return suite.spawn("coordinator", "admin") }, 1,
			map[string]float64{decision("coordinator", "spawn", "deny"): 1,
				denial("coordinator", "spawn_not_allowed"): 1}},
		{"spawn 401", func() *httptest.ResponseRecorder { return suite.spawn("garbage", "validator") }, 1,
			map[string]float64{decision("unknown", "spawn", "deny"): 1, denial("unknown", "unauthenticated"): 1}},
		{"400", func() *httptest.ResponseRecorder {
			return suite.call(http.MethodPost, "/v1/tools/python/call", "validator", "validator", `{"args":{}}`)
		}, 0, map[string]float64{}},
		{"405", func() *httptest.ResponseRecorder {
			return suite.call(http.MethodGet, "/v1/tools/python/call", "validator", "validator", "")
		}, 0, map[string]float64{}},
		{"self state", func() *httptest.ResponseRecorder {
			return suite.call(http.MethodGet, "/v1/agents/self/state", "validator", "validator", "")
		}, 0, map[string]float64{}},
		{"self state 401", func() *httptest.ResponseRecorder {
			return suite.call(http.MethodGet, "/v1/agents/self/state", "garbage", "", "")
		}, 0, map[string]float64{}},
	}
	suite.Equal(600.0, suite.counters()["durin_token_budget{agent=gateway-fixture-budget,user=user-a}"])
	for _, c := range cases {
		before, linesBefore := suite.counters(), len(suite.lines())

		c.send()

		suite.Equal(c.want, delta(before, suite.counters()), c.name)
		suite.Len(suite.lines(), linesBefore+c.lines, c.name)
		suite.Equal(strings.Count(suite.auditOut.String(), "\n"), len(suite.lines()), c.name)
	}
	for _, line := range suite.lines() {
		suite.Equal(1, strings.Count(suite.auditOut.String(), line.AuditID), line.AuditID)
		suite.NotContains(suite.logs.String(), line.AuditID)
	}
}

func (suite *GatewayControllerTestSuite) TestAuditListTreatsEmptyAgentIDAsAbsent() {
	ring := &controllers.MockAuditRing{}
	ring.On("Lines", "").Return([]contracts.AuditLine{})
	ring.On("Lines", "gateway-fixture-cap").Return([]contracts.AuditLine{{AuditID: "aud-1", AgentID: "gateway-fixture-cap"}})
	router := server.MetricsRouter(suite.metrics.Handler(), controllers.NewGatewayAuditController(ring))
	get := func(path string) string {
		rw := httptest.NewRecorder()
		router.ServeHTTP(rw, httptest.NewRequest(http.MethodGet, path, nil))
		suite.Equal(http.StatusOK, rw.Code, path)
		return rw.Body.String()
	}

	suite.Equal(`{"success":true,"data":{"lines":[]}}`, get("/audit?agent_id="))
	suite.Equal(`{"success":true,"data":{"lines":[]}}`, get("/audit"))
	suite.Contains(get("/audit?agent_id=gateway-fixture-cap"), `"audit_id":"aud-1","workflow_id":"","agent_id":"gateway-fixture-cap"`)
	ring.AssertNumberOfCalls(suite.T(), "Lines", 3)
}

func TestGatewayControllerTestSuite(t *testing.T) {
	suite.Run(t, new(GatewayControllerTestSuite))
}
