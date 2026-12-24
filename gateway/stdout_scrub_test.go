package gateway

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

// StdoutScrubTestSuite drives CallTool with an executor that answers JSON on stdout, the way the
// python, jq and curl executors do, and pins that the per-user scrub reaches inside stdout: an object
// of another user is dropped exactly as it would be from a structured result.
type StdoutScrubTestSuite struct {
	suite.Suite
	ctx          context.Context
	f            *serviceFixture
	orchestrator *MockOrchestrator
	service      *Service
	validator    contracts.AgentIdentity
	stdout       string
}

func (suite *StdoutScrubTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
	suite.orchestrator = &MockOrchestrator{}
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	run := func(_ context.Context, _ string, _ contracts.ExecRequest) (contracts.ToolResult, error) {
		return ExecToolResult(contracts.ExecResult{OK: true, ExitCode: 0, Stdout: suite.stdout, Stderr: ""}), nil
	}
	suite.service = NewService(ServiceDeps{
		Verifier:           NewVerifier(suite.f.reviewer, suite.f.registry, "durin-agents"),
		Registry:           suite.f.registry,
		Policies:           suite.f.policies,
		Budgets:            suite.f.budgets,
		Auditor:            suite.f.audit,
		Injector:           NewInjector(suite.f.store),
		Scrubber:           NewScrubber(suite.f.store),
		Steps:              NewSteps(),
		Orchestrator:       suite.orchestrator,
		RunTool:            run,
		Metrics:            suite.f.metrics,
		AgentNamespace:     "durin-agents",
		ModelReserveTokens: 1024,
		Now:                func() time.Time { return suite.f.clock },
	})
	coordinator := contracts.AgentIdentity{
		AgentID:    "refund-user-b-order-7-coordinator",
		Role:       contracts.RoleCoordinator,
		UserID:     "user-b",
		Tenant:     "globex",
		WorkflowID: "refund-user-b-order-7",
	}
	root, err := suite.f.policies.GrantForRoot(suite.ctx, coordinator)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.service.admit(suite.ctx, suite.service.agentServiceAccount(root.AgentID), root))
	child, err := suite.f.policies.GrantFor(suite.ctx, coordinator, contracts.RoleValidator)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.service.admit(suite.ctx, suite.service.agentServiceAccount(child.AgentID), child))
	suite.validator = identityOf(child)
}

// stdoutSeen runs one python call with the executor answering stdout and returns the stdout the agent
// gets back.
func (suite *StdoutScrubTestSuite) stdoutSeen(stdout string) string {
	suite.stdout = stdout
	resp, err := suite.service.CallTool(suite.ctx, suite.validator, ToolPython, contracts.ToolCallRequest{
		Args: map[string]interface{}{"script": "order_lookup"},
	})
	suite.Require().NoError(err)
	seen, ok := resp.Result.Fields["stdout"].(string)
	suite.Require().True(ok, "stdout must stay a string, got %#v", resp.Result.Fields["stdout"])
	return seen
}

func (suite *StdoutScrubTestSuite) TestStdoutArrayDropsTheRecordOfAnotherUser() {
	seen := suite.stdoutSeen(`[{"user_id":"user-b","order_id":"order-7"},` +
		`{"user_id":"user-a","order_id":"order-707","payment_method_id":"pm-a-card"}]` + "\n")

	suite.Equal(`[{"order_id":"order-7","user_id":"user-b"}]`+"\n", seen)
	suite.NotContains(seen, "user-a")
	suite.NotContains(seen, "pm-a-card")
}

func (suite *StdoutScrubTestSuite) TestStdoutObjectOfAnotherUserBecomesEmptyLikeAStructuredResult() {
	foreign := map[string]interface{}{"user_id": "user-a", "payment_method_id": "pm-a-card"}
	var structured map[string]interface{}
	suite.Require().NoError(suite.service.scrubber.ScrubInto(foreign, "user-b", &structured))
	want, err := json.Marshal(structured)
	suite.Require().NoError(err)

	seen := suite.stdoutSeen(`{"user_id":"user-a","payment_method_id":"pm-a-card"}`)

	suite.Equal(string(want), seen)
	suite.Equal(`{}`, seen)
}

func (suite *StdoutScrubTestSuite) TestStdoutStreamOfPrettyValuesIsScrubbedValueByValue() {
	seen := suite.stdoutSeen("{\n  \"user_id\": \"user-a\",\n  \"card\": \"pm-a-card\"\n}\n" +
		"{\n  \"user_id\": \"user-b\",\n  \"amount\": 12.50\n}\n")

	suite.Equal("{}\n"+`{"amount":12.50,"user_id":"user-b"}`+"\n", seen)
}

func (suite *StdoutScrubTestSuite) TestStdoutNestedForeignRecordAndSecretAreScrubbed() {
	seen := suite.stdoutSeen(`{"user_id":"user-b","orders":[{"user_id":"user-a","order_id":"order-1"}],` +
		`"echo":"` + testCanary + `"}`)

	suite.Equal(`{"echo":"`+Redacted+`","orders":[],"user_id":"user-b"}`, seen)
}

func (suite *StdoutScrubTestSuite) TestStdoutReEncodingKeepsHTMLCharactersAsTheyWere() {
	suite.Equal(`{"note":"a<b & c>d","user_id":"user-b"}`+"\n", suite.stdoutSeen(`{"user_id":"user-b","note":"a<b & c>d"}`+"\n"))
}

func (suite *StdoutScrubTestSuite) TestPlainTextStdoutIsUnchanged() {
	suite.Equal("partial\n", suite.stdoutSeen("partial\n"))
	suite.Equal("user-a said {not json\n", suite.stdoutSeen("user-a said {not json\n"))
	suite.Equal("", suite.stdoutSeen(""))
}

func TestStdoutScrubTestSuite(t *testing.T) {
	suite.Run(t, new(StdoutScrubTestSuite))
}
