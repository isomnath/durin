package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.yaml.in/yaml/v3"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// SpawnLimitTestSuite pins the two limits on how far one workflow can grow: max_spawns caps how many
// children of a role one workflow may spawn, and every child's model reserve also draws from one token
// pool per workflow, so spawning more children does not multiply the budget.
type SpawnLimitTestSuite struct {
	suite.Suite
	ctx          context.Context
	f            *serviceFixture
	router       *MockModelRouter
	orchestrator *MockOrchestrator
	service      *Service
	coordinator  contracts.AgentIdentity
	mu           sync.Mutex
	spawned      []string
}

func (suite *SpawnLimitTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.f = newServiceFixture(suite.T())
	suite.spawned = nil
	suite.router = &MockModelRouter{}
	suite.orchestrator = &MockOrchestrator{}
	suite.orchestrator.On("SignalStep", mock.Anything, mock.Anything, mock.Anything).Return(nil)
	suite.orchestrator.On("Spawn", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		suite.mu.Lock()
		defer suite.mu.Unlock()
		suite.spawned = append(suite.spawned, args.Get(2).(contracts.Grant).AgentID)
	}).Return(contracts.SpawnResponse{Result: map[string]interface{}{"ok": true}}, nil)
	suite.service = NewService(ServiceDeps{
		Verifier:           NewVerifier(suite.f.reviewer, suite.f.registry, "durin-agents"),
		Registry:           suite.f.registry,
		Policies:           suite.f.policies,
		Budgets:            suite.f.budgets,
		Auditor:            suite.f.audit,
		Injector:           NewInjector(suite.f.store),
		Scrubber:           NewScrubber(suite.f.store),
		Steps:              NewSteps(),
		Router:             suite.router,
		Orchestrator:       suite.orchestrator,
		RunTool:            StandInTools,
		Metrics:            suite.f.metrics,
		AgentNamespace:     "durin-agents",
		ModelReserveTokens: 1024,
		Now:                func() time.Time { return suite.f.clock },
	})
	suite.coordinator = suite.admitRoot("refund-user-a-order-2", "user-a", "acme")
}

func (suite *SpawnLimitTestSuite) admitRoot(workflowID, userID, tenant string) contracts.AgentIdentity {
	grant, err := suite.service.AdmitRoot(suite.ctx, workflowID, userID)
	suite.Require().NoError(err)
	suite.Require().Equal(tenant, grant.Tenant)
	return identityOf(grant)
}

func (suite *SpawnLimitTestSuite) spawn(parent contracts.AgentIdentity, role string) (contracts.SpawnResponse, error) {
	return suite.service.Spawn(suite.ctx, parent, contracts.SpawnRequest{Role: role, Context: map[string]interface{}{}})
}

func (suite *SpawnLimitTestSuite) spawnLines() []contracts.AuditLine {
	var lines []contracts.AuditLine
	for _, raw := range strings.Split(strings.TrimSpace(suite.f.auditOut.String()), "\n") {
		if raw == "" {
			continue
		}
		var line contracts.AuditLine
		suite.Require().NoError(json.Unmarshal([]byte(raw), &line))
		if line.Kind == contracts.KindSpawn {
			lines = append(lines, line)
		}
	}
	return lines
}

// spend settles tokens on an agent's account outside any model call.
func (suite *SpawnLimitTestSuite) spend(agentID string, tokens int) {
	reservationID, err := suite.f.budgets.Reserve(suite.ctx, agentID, 1)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.f.budgets.Settle(suite.ctx, reservationID, contracts.Usage{TokensIn: tokens}))
}

func (suite *SpawnLimitTestSuite) small() contracts.ModelCompleteRequest {
	return contracts.ModelCompleteRequest{Messages: []contracts.Message{{Role: contracts.MessageRoleUser, Content: "hi"}}}
}

func (suite *SpawnLimitTestSuite) TestPolicyFileSetsMaxSpawnsOnEverySpawnableRoleAndOneResolution() {
	raw, err := os.ReadFile(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	var doc struct {
		Roles map[string]map[string]interface{} `yaml:"roles"`
	}
	suite.Require().NoError(yaml.Unmarshal(raw, &doc))
	spawnable := map[string]bool{}
	for _, role := range doc.Roles {
		children, _ := role["may_spawn"].([]interface{})
		for _, child := range children {
			spawnable[child.(string)] = true
		}
	}
	suite.Require().NotEmpty(spawnable)
	for role := range spawnable {
		suite.Contains(doc.Roles[role], "max_spawns", "spawnable role %s must set max_spawns", role)
	}
	suite.Equal(1, doc.Roles[contracts.RoleResolution]["max_spawns"])
}

func (suite *SpawnLimitTestSuite) TestSecondResolutionInOneWorkflowIsAnAuditedDeny() {
	_, err := suite.spawn(suite.coordinator, contracts.RoleResolution)
	suite.Require().NoError(err)
	suite.Equal([]string{"refund-user-a-order-2-resolution-1"}, suite.spawned)

	_, err = suite.spawn(suite.coordinator, contracts.RoleResolution)

	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "a spawn past max_spawns must be a decided deny, got %v", err)
	suite.Equal(contracts.ReasonSpawnLimit, denial.Reason)
	suite.True(errors.Is(err, errs.ErrSpawnLimit))
	status, reason, ok := errs.Classify(err)
	suite.True(ok)
	suite.Equal(contracts.ErrorSpawnLimit, status)
	suite.Equal(contracts.ReasonSpawnLimit, reason)
	suite.Equal(errs.PublicSpawnLimit, errs.Public(err))
	lines := suite.spawnLines()
	suite.Require().Len(lines, 2)
	suite.Equal(contracts.DecisionAllow, lines[0].Decision)
	suite.Equal(contracts.DecisionDeny, lines[1].Decision)
	suite.Equal(contracts.ReasonSpawnLimit, lines[1].Reason)
	suite.Equal(contracts.RoleResolution, lines[1].Target)
	suite.Equal(denial.AuditID, lines[1].AuditID)
	suite.orchestrator.AssertNumberOfCalls(suite.T(), "Spawn", 1)
	_, err = suite.f.policies.Grant(suite.ctx, "refund-user-a-order-2-resolution-2")
	suite.Error(err, "a denied spawn stores no grant")
}

func (suite *SpawnLimitTestSuite) TestSpawnLimitCountsPerWorkflowAndPerRole() {
	_, err := suite.spawn(suite.coordinator, contracts.RoleResolution)
	suite.Require().NoError(err)
	other := suite.admitRoot("refund-user-a-order-9", "user-a", "acme")
	_, err = suite.spawn(other, contracts.RoleResolution)
	suite.NoError(err, "another workflow has its own count")
	for i := 1; i <= 2; i++ {
		_, err = suite.spawn(suite.coordinator, contracts.RoleRefund)
		suite.Require().NoError(err, "refund %d: the expired-card path spawns two refund agents", i)
	}
	_, err = suite.spawn(suite.coordinator, contracts.RoleRefund)
	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "the third refund must be denied, got %v", err)
	suite.Equal(contracts.ReasonSpawnLimit, denial.Reason)
}

func (suite *SpawnLimitTestSuite) TestChildReserveIsBoundByTheWorkflowPool() {
	_, err := suite.spawn(suite.coordinator, contracts.RoleValidator)
	suite.Require().NoError(err)
	suite.Require().Len(suite.spawned, 1)
	validator, err := suite.f.policies.Grant(suite.ctx, suite.spawned[0])
	suite.Require().NoError(err)
	_, rootBudget, err := suite.f.budgets.Remaining(suite.ctx, suite.coordinator.AgentID)
	suite.Require().NoError(err)
	suite.spend(suite.coordinator.AgentID, rootBudget-500)
	var sent contracts.ModelRequest
	suite.router.On("Complete", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		sent = args.Get(1).(contracts.ModelRequest)
	}).Return(contracts.ModelResponse{Message: contracts.Message{Role: contracts.MessageRoleAssistant, Content: "ok"},
		ToolCalls: []contracts.ToolCall{}, Usage: contracts.Usage{TokensIn: 10, TokensOut: 5}}, nil).Once()

	_, err = suite.service.CompleteModel(suite.ctx, identityOf(validator), suite.small())

	suite.Require().NoError(err)
	suite.Less(sent.MaxTokens, 500, "the child's hold is clipped to what the workflow pool has left")
}

func (suite *SpawnLimitTestSuite) TestChildModelCallIsDeniedWhenThePoolIsSpent() {
	_, err := suite.spawn(suite.coordinator, contracts.RoleValidator)
	suite.Require().NoError(err)
	suite.Require().Len(suite.spawned, 1)
	validator, err := suite.f.policies.Grant(suite.ctx, suite.spawned[0])
	suite.Require().NoError(err)
	_, rootBudget, err := suite.f.budgets.Remaining(suite.ctx, suite.coordinator.AgentID)
	suite.Require().NoError(err)
	suite.spend(suite.coordinator.AgentID, rootBudget)

	_, err = suite.service.CompleteModel(suite.ctx, identityOf(validator), suite.small())

	var denial *Denial
	suite.Require().True(errors.As(err, &denial), "a child of a spent workflow must be denied, got %v", err)
	suite.Equal(contracts.ReasonBudgetExhausted, denial.Reason)
	suite.router.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
}

// TestSpawnsThatBothPassedTheCheckAreDecidedWhenTheCountIsTaken: two spawns that both passed CheckSpawn
// before either took a count. The second GrantFor must refuse with the spawn_limit sentinel, so the
// service can audit it as a decided deny, not answer an unaudited 500.
func (suite *SpawnLimitTestSuite) TestSpawnsThatBothPassedTheCheckAreDecidedWhenTheCountIsTaken() {
	for i := 0; i < 2; i++ {
		decision, err := suite.f.policies.CheckSpawn(suite.ctx, suite.coordinator, contracts.RoleResolution)
		suite.Require().NoError(err)
		suite.Require().True(decision.Allow)
	}
	_, err := suite.f.policies.GrantFor(suite.ctx, suite.coordinator, contracts.RoleResolution)
	suite.Require().NoError(err)

	_, err = suite.f.policies.GrantFor(suite.ctx, suite.coordinator, contracts.RoleResolution)

	suite.Require().Error(err)
	suite.True(errors.Is(err, errs.ErrSpawnLimit), "the race loser must carry the spawn_limit sentinel, got %v", err)
}

func (suite *SpawnLimitTestSuite) TestConcurrentSpawnsPastTheLimitAreAllAuditedSpawnLimitDenies() {
	const callers = 40
	var wg sync.WaitGroup
	start := make(chan struct{})
	errsOut := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, errsOut[i] = suite.spawn(suite.coordinator, contracts.RoleResolution)
		}(i)
	}
	close(start)
	wg.Wait()

	allowed := 0
	for _, err := range errsOut {
		if err == nil {
			allowed++
			continue
		}
		var denial *Denial
		suite.Require().True(errors.As(err, &denial), "every refused spawn must be a decided deny, got %v", err)
		suite.Equal(contracts.ReasonSpawnLimit, denial.Reason)
	}
	suite.Equal(1, allowed)
	suite.Equal([]string{"refund-user-a-order-2-resolution-1"}, suite.spawned)
	lines := suite.spawnLines()
	suite.Len(lines, callers, "one audit line per decision")
	denies := 0
	for _, line := range lines {
		if line.Decision == contracts.DecisionDeny {
			suite.Equal(contracts.ReasonSpawnLimit, line.Reason)
			denies++
		}
	}
	suite.Equal(callers-1, denies)
}

func TestSpawnLimitTestSuite(t *testing.T) {
	suite.Run(t, new(SpawnLimitTestSuite))
}
