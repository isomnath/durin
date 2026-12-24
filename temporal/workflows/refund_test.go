package workflows

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/activities"
)

const (
	testWorkflowID    = "refund-user-a-order-1"
	testCoordinatorID = "refund-user-a-order-1-coordinator"
	testValidatorID   = "refund-user-a-order-1-validator-1"
	testResolutionID  = "refund-user-a-order-1-resolution-1"
	testRefundID      = "refund-user-a-order-1-refund-1"
	testRefund2ID     = "refund-user-a-order-1-refund-2"
	testPayoutID      = "po-000001"
)

// Activity stubs with the real signatures, registered under the activity names so OnActivity can mock
// them. A stub that runs means a test forgot a mock.
func stubAdmitRoot(context.Context, activities.AdmitRootInput) (contracts.Grant, error) {
	panic("AdmitRoot not mocked")
}

func stubRunAgent(context.Context, activities.RunAgentInput) (map[string]interface{}, error) {
	panic("RunAgent not mocked")
}

func stubFinish(context.Context, activities.FinishInput) error {
	panic("Finish not mocked")
}

// updateResult records the outcome of one Update, written from the test environment's goroutines.
type updateResult struct {
	mu       sync.Mutex
	rejected error
	result   contracts.SpawnResponse
	err      error
	done     bool
}

func (u *updateResult) callbacks() *testsuite.TestUpdateCallback {
	return &testsuite.TestUpdateCallback{
		OnReject: func(err error) {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.rejected = err
		},
		OnComplete: func(result any, err error) {
			u.mu.Lock()
			defer u.mu.Unlock()
			u.done = true
			u.err = err
			if resp, ok := result.(contracts.SpawnResponse); ok {
				u.result = resp
			}
		},
	}
}

func (u *updateResult) snapshot() (rejected error, result contracts.SpawnResponse, err error, done bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.rejected, u.result, u.err, u.done
}

type RefundWorkflowTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env         *testsuite.TestWorkflowEnvironment
	input       RefundInput
	coordinator contracts.Grant
	validator   contracts.Grant
	resolution  contracts.Grant
	refund      contracts.Grant
	result      map[string]interface{}
}

// SetupTest builds a test environment with the workflow and the three activity names registered, the
// workflow ID refund-user-a-order-1, the input of user-a and order-1, and the grants of the coordinator, a
// validator child, a resolution child and a refund child.
func (suite *RefundWorkflowTestSuite) SetupTest() {
	suite.env = suite.NewTestWorkflowEnvironment()
	suite.env.RegisterWorkflowWithOptions(RefundWorkflow, workflow.RegisterOptions{Name: WorkflowRefund})
	suite.env.RegisterActivityWithOptions(stubAdmitRoot, activity.RegisterOptions{Name: activities.ActivityAdmitRoot})
	suite.env.RegisterActivityWithOptions(stubRunAgent, activity.RegisterOptions{Name: activities.ActivityRunAgent})
	suite.env.RegisterActivityWithOptions(stubFinish, activity.RegisterOptions{Name: activities.ActivityFinish})
	suite.env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: testWorkflowID})
	suite.input = RefundInput{UserID: "user-a", OrderID: "order-1", TicketText: "Please refund.", Tenant: "acme"}
	suite.coordinator = suite.grant(testCoordinatorID, contracts.RoleCoordinator, 20000, "")
	suite.validator = suite.grant(testValidatorID, contracts.RoleValidator, 4000, "")
	suite.resolution = suite.grant(testResolutionID, contracts.RoleResolution, 8000, contracts.EndsOnRefundSettled)
	suite.refund = suite.grant(testRefundID, contracts.RoleRefund, 4000, "")
	suite.result = map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "done"}
}

func (suite *RefundWorkflowTestSuite) TearDownTest() {
	suite.env.AssertExpectations(suite.T())
}

func (suite *RefundWorkflowTestSuite) grant(agentID, role string, budget int, endsOn string) contracts.Grant {
	return contracts.Grant{AgentID: agentID, Role: role, UserID: "user-a", Tenant: "acme", WorkflowID: testWorkflowID,
		Tier: contracts.TierSmall, Tools: []string{}, MaySpawn: []string{}, TokenBudget: budget, MaxToolCalls: 25,
		EndsOn: endsOn}
}

func (suite *RefundWorkflowTestSuite) coordinatorInput() activities.RunAgentInput {
	return activities.RunAgentInput{Grant: suite.coordinator, Context: map[string]interface{}{
		"user_id": "user-a", "order_id": "order-1", "ticket_text": "Please refund.",
	}}
}

func runFor(agentID string) interface{} {
	return mock.MatchedBy(func(in activities.RunAgentInput) bool { return in.Grant.AgentID == agentID })
}

// onAdmit mocks AdmitRoot for the coordinator.
func (suite *RefundWorkflowTestSuite) onAdmit() {
	suite.env.OnActivity(activities.ActivityAdmitRoot, mock.Anything,
		activities.AdmitRootInput{WorkflowID: testWorkflowID, UserID: "user-a"}).Return(suite.coordinator, nil).Once()
}

// onCoordinator mocks the coordinator's RunAgent, which takes d of test time.
func (suite *RefundWorkflowTestSuite) onCoordinator(d time.Duration) {
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, suite.coordinatorInput()).
		Return(suite.result, nil).After(d).Once()
}

// finishOf matches a Finish input with exactly these agents and this outcome, and a workflow start
// time that is set. The start time itself is the test environment's clock, so it is not compared.
func finishOf(outcome string, agents ...activities.FinishAgent) interface{} {
	return mock.MatchedBy(func(in activities.FinishInput) bool {
		return in.Outcome == outcome && !in.StartedAt.IsZero() &&
			((len(agents) == 0 && len(in.Agents) == 0) || assert.ObjectsAreEqual(agents, in.Agents))
	})
}

func (suite *RefundWorkflowTestSuite) onFinish(outcome string, agents ...activities.FinishAgent) {
	suite.env.OnActivity(activities.ActivityFinish, mock.Anything, finishOf(outcome, agents...)).Return(nil).Once()
}

func (suite *RefundWorkflowTestSuite) spawnAt(at time.Duration, updateID string, in SpawnInput) *updateResult {
	result := &updateResult{}
	suite.env.RegisterDelayedCallback(func() {
		suite.env.UpdateWorkflow(UpdateSpawn, updateID, result.callbacks(), in)
	}, at)
	return result
}

func (suite *RefundWorkflowTestSuite) signalAt(at time.Duration, steps ...contracts.StepSignal) {
	suite.env.RegisterDelayedCallback(func() {
		for _, step := range steps {
			suite.env.SignalWorkflow(SignalAgentStep, step)
		}
	}, at)
}

func (suite *RefundWorkflowTestSuite) status() contracts.RefundStatusResponse {
	value, err := suite.env.QueryWorkflow(QueryStatus)
	suite.Require().NoError(err)
	var status contracts.RefundStatusResponse
	suite.Require().NoError(value.Get(&status))
	return status
}

func line(auditID, agentID, role, kind, target, decision, reason string, in, out int) contracts.AuditLine {
	return contracts.AuditLine{TS: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC), AuditID: auditID,
		WorkflowID: testWorkflowID, AgentID: agentID, Role: role, Tenant: "acme", User: "user-a", Kind: kind,
		Target: target, Decision: decision, Reason: reason, TokensIn: in, TokensOut: out}
}

// paidResult is a refund agent's final result after its payout went through: the last tool result is the
// gateway's payout result.
func paidResult(method, payoutID string) map[string]interface{} {
	return map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "refund done",
		contracts.StepKeyLastToolResult: map[string]interface{}{"ok": true, "payout_id": payoutID,
			"idempotency_key": testWorkflowID, "payment_method_id": method}}
}

// refusedResult is a refund agent's final result after the provider refused the payment method.
func refusedResult() map[string]interface{} {
	return map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "refund done: not active",
		contracts.StepKeyLastToolResult: map[string]interface{}{"ok": false, "error": "payment_method_inactive"}}
}

// duplicateResult is a refund agent's final result when the provider already paid this refund's key.
func duplicateResult() map[string]interface{} {
	return map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "refund done",
		contracts.StepKeyLastToolResult: map[string]interface{}{"ok": true, "duplicate": true}}
}

// payoutAllow is the gateway's agent-step signal for an allowed payout of the agent.
func payoutAllow(agentID, role string) contracts.StepSignal {
	return contracts.StepSignal{Line: line("p-"+agentID, agentID, role, contracts.KindTool, "payout",
		contracts.DecisionAllow, contracts.ReasonGranted, 0, 0)}
}

// refundChild spawns the grant's agent at at. It runs 10 s of test time and returns result, and its payout
// allow line is signalled 1 s after the spawn when allowed is true.
func (suite *RefundWorkflowTestSuite) refundChild(at time.Duration, grant contracts.Grant,
	result map[string]interface{}, allowed bool) {
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(grant.AgentID)).
		Return(result, nil).After(10 * time.Second).Once()
	suite.spawnAt(at, grant.AgentID, SpawnInput{Grant: grant})
	if allowed {
		suite.signalAt(at+time.Second, payoutAllow(grant.AgentID, grant.Role))
	}
}

// payingRefund is a refund child spawned at at that pays testPayoutID to pm-a-card.
func (suite *RefundWorkflowTestSuite) payingRefund(at time.Duration) {
	suite.refundChild(at, suite.refund, paidResult("pm-a-card", testPayoutID), true)
}

func (suite *RefundWorkflowTestSuite) paidOutcome() *contracts.RefundOutcome {
	return &contracts.RefundOutcome{Paid: true, PaymentMethodID: "pm-a-card", PayoutID: testPayoutID}
}

// assertNotSettled asserts the workflow failed with the non-retryable not-settled error holding detail, and
// that the status is failed.
func (suite *RefundWorkflowTestSuite) assertNotSettled(detail string) contracts.RefundStatusResponse {
	err := suite.env.GetWorkflowError()
	suite.Require().Error(err)
	var appErr *temporal.ApplicationError
	suite.Require().True(errors.As(err, &appErr), "an application error, not %T", err)
	suite.Equal(ErrorTypeRefundNotSettled, appErr.Type())
	suite.True(appErr.NonRetryable(), "a refund that did not settle is not retried")
	suite.Contains(appErr.Error(), detail)
	status := suite.status()
	suite.Equal(contracts.RefundStatusFailed, status.Status)
	return status
}

func (suite *RefundWorkflowTestSuite) run() {
	suite.env.ExecuteWorkflow(WorkflowRefund, suite.input)
	suite.Require().True(suite.env.IsWorkflowCompleted())
}

func (suite *RefundWorkflowTestSuite) TestAdmitsCoordinatorThenRunsIt() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.payingRefund(time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	allow := payoutAllow(testRefundID, contracts.RoleRefund).Line
	suite.Equal(contracts.RefundStatusResponse{
		Status: contracts.RefundStatusCompleted,
		Steps: []contracts.StepRow{{TS: allow.TS, AuditID: allow.AuditID, AgentID: testRefundID,
			Role: contracts.RoleRefund, Kind: contracts.KindTool, Target: "payout", Decision: contracts.DecisionAllow,
			Reason: contracts.ReasonGranted}},
		Agents: []contracts.AgentRow{
			{AgentID: testCoordinatorID, Role: contracts.RoleCoordinator, State: contracts.AgentStateCompleted,
				TokenBudget: 20000},
			{AgentID: testRefundID, Role: contracts.RoleRefund, State: contracts.AgentStateCompleted,
				TokenBudget: 4000},
		},
		Outcome: suite.paidOutcome(),
	}, suite.status())
}

func (suite *RefundWorkflowTestSuite) TestSpawnUpdateRunsTheChildAndReturnsItsResult() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	childResult := map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "order found"}
	childContext := map[string]interface{}{"order_id": "order-1"}
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything,
		activities.RunAgentInput{Grant: suite.validator, Context: childContext}).Return(childResult, nil).Once()
	suite.payingRefund(2 * time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID}, activities.FinishAgent{AgentID: testRefundID})
	update := suite.spawnAt(time.Second, testValidatorID, SpawnInput{Grant: suite.validator, Context: childContext})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	rejected, result, err, done := update.snapshot()
	suite.NoError(rejected)
	suite.True(done)
	suite.NoError(err)
	suite.Equal(contracts.SpawnResponse{AgentID: testValidatorID, Result: childResult}, result)
	agents := suite.status().Agents
	suite.Require().Len(agents, 3)
	suite.Equal(contracts.AgentRow{AgentID: testValidatorID, Role: contracts.RoleValidator,
		State: contracts.AgentStateCompleted, TokenBudget: 4000}, agents[1])
}

func (suite *RefundWorkflowTestSuite) TestSpawnUpdateRejectsAGrantOfAnotherWorkflow() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID})
	foreign := suite.validator
	foreign.WorkflowID = "refund-user-b-order-3"
	foreign.AgentID = "refund-user-b-order-3-validator-1"
	update := suite.spawnAt(time.Second, foreign.AgentID, SpawnInput{Grant: foreign})

	suite.run()

	suite.assertNotSettled("no refund agent payout")
	rejected, _, _, done := update.snapshot()
	suite.Require().Error(rejected)
	suite.Contains(rejected.Error(), "grant belongs to another workflow")
	suite.False(done)
	suite.Len(suite.status().Agents, 1, "a refused spawn adds no agent")
}

func (suite *RefundWorkflowTestSuite) TestSpawnUpdateRejectsACoordinatorGrant() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID})
	second := suite.coordinator
	second.AgentID = "refund-user-a-order-1-coordinator-1"
	update := suite.spawnAt(time.Second, second.AgentID, SpawnInput{Grant: second})

	suite.run()

	suite.assertNotSettled("no refund agent payout")
	rejected, _, _, done := update.snapshot()
	suite.Require().Error(rejected)
	suite.Contains(rejected.Error(), "a coordinator cannot be spawned")
	suite.False(done)
	suite.Len(suite.status().Agents, 1)
}

// assertSpawnRefusedForOtherScope sends a validator grant of this workflow changed by edit, and asserts
// the Update is refused with errSpawnOtherUser before it runs, so it adds no agent and no history.
func (suite *RefundWorkflowTestSuite) assertSpawnRefusedForOtherScope(edit func(*contracts.Grant), detail string) {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID})
	foreign := suite.validator
	edit(&foreign)
	update := suite.spawnAt(time.Second, foreign.AgentID, SpawnInput{Grant: foreign})

	suite.run()

	suite.assertNotSettled("no refund agent payout")
	rejected, _, _, done := update.snapshot()
	suite.Require().Error(rejected)
	suite.ErrorIs(rejected, errSpawnOtherUser)
	suite.Contains(rejected.Error(), "grant belongs to another user or tenant: "+detail)
	suite.False(done, "a refused Update never runs")
	suite.Len(suite.status().Agents, 1, "a refused spawn adds no agent")
}

func (suite *RefundWorkflowTestSuite) TestSpawnUpdateIsRejectedForAGrantOfAnotherUser() {
	suite.assertSpawnRefusedForOtherScope(func(g *contracts.Grant) { g.UserID = "user-b" },
		"user user-b tenant acme")
}

func (suite *RefundWorkflowTestSuite) TestSpawnUpdateIsRejectedForAGrantOfAnotherTenant() {
	suite.assertSpawnRefusedForOtherScope(func(g *contracts.Grant) { g.Tenant = "globex" },
		"user user-a tenant globex")
}

func (suite *RefundWorkflowTestSuite) TestAgentStepSignalsBecomeStepRows() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID})
	model := line("a-1", testCoordinatorID, contracts.RoleCoordinator, contracts.KindModel, "fake-large",
		contracts.DecisionAllow, contracts.ReasonGranted, 120, 130)
	spawn := line("a-2", testCoordinatorID, contracts.RoleCoordinator, contracts.KindSpawn, contracts.RoleValidator,
		contracts.DecisionDeny, contracts.ReasonSpawnNotAllowed, 0, 0)
	suite.signalAt(time.Second, contracts.StepSignal{Line: model, CostUSD: 0}, contracts.StepSignal{Line: spawn})

	suite.run()

	suite.assertNotSettled("no refund agent payout")
	suite.Equal([]contracts.StepRow{
		{TS: model.TS, AuditID: "a-1", AgentID: testCoordinatorID, Role: contracts.RoleCoordinator,
			Kind: contracts.KindModel, Target: "fake-large", Decision: contracts.DecisionAllow,
			Reason: contracts.ReasonGranted, TokensIn: 120, TokensOut: 130},
		{TS: spawn.TS, AuditID: "a-2", AgentID: testCoordinatorID, Role: contracts.RoleCoordinator,
			Kind: contracts.KindSpawn, Target: contracts.RoleValidator, Decision: contracts.DecisionDeny,
			Reason: contracts.ReasonSpawnNotAllowed},
	}, suite.status().Steps)
}

func (suite *RefundWorkflowTestSuite) TestStatusQueryShowsAgentsWithTokensAndCost() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(suite.result, nil).After(10 * time.Second).Once()
	suite.payingRefund(20 * time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID}, activities.FinishAgent{AgentID: testRefundID})
	suite.signalAt(time.Second,
		contracts.StepSignal{Line: line("a-1", testCoordinatorID, contracts.RoleCoordinator, contracts.KindModel,
			"fake-large", contracts.DecisionAllow, contracts.ReasonGranted, 120, 130), CostUSD: 0.25})
	suite.spawnAt(2*time.Second, testValidatorID, SpawnInput{Grant: suite.validator})
	suite.signalAt(3*time.Second,
		contracts.StepSignal{Line: line("a-2", testValidatorID, contracts.RoleValidator, contracts.KindModel,
			"fake-small", contracts.DecisionAllow, contracts.ReasonGranted, 100, 50), CostUSD: 0.5},
		contracts.StepSignal{Line: line("a-3", testValidatorID, contracts.RoleValidator, contracts.KindTool,
			"python", contracts.DecisionAllow, contracts.ReasonGranted, 0, 0)},
		contracts.StepSignal{Line: line("a-4", testValidatorID, contracts.RoleValidator, contracts.KindModel,
			"fake-small", contracts.DecisionAllow, contracts.ReasonGranted, 10, 20), CostUSD: 0.125})
	var running contracts.RefundStatusResponse
	suite.env.RegisterDelayedCallback(func() { running = suite.status() }, 5*time.Second)

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	suite.Equal(contracts.RefundStatusRunning, running.Status)
	suite.Equal([]contracts.AgentRow{
		{AgentID: testCoordinatorID, Role: contracts.RoleCoordinator, State: contracts.AgentStateRunning,
			TokensUsed: 250, TokenBudget: 20000, CostUSD: 0.25},
		{AgentID: testValidatorID, Role: contracts.RoleValidator, State: contracts.AgentStateRunning,
			TokensUsed: 180, TokenBudget: 4000, CostUSD: 0.625},
	}, running.Agents)
	suite.Len(running.Steps, 4)
	suite.Nil(running.Outcome, "no outcome before the refund agent paid")
	final := suite.status()
	suite.Equal(contracts.RefundStatusCompleted, final.Status)
	suite.Equal(contracts.AgentStateCompleted, final.Agents[0].State)
	suite.Equal(contracts.AgentStateCompleted, final.Agents[1].State)
	suite.Equal(180, final.Agents[1].TokensUsed)
}

func (suite *RefundWorkflowTestSuite) TestBudgetExhaustedLineMarksAgentCutOff() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyStopped: contracts.ReasonBudgetExhausted},
			nil).After(10 * time.Second).Once()
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID})
	suite.spawnAt(time.Second, testValidatorID, SpawnInput{Grant: suite.validator})
	suite.signalAt(2*time.Second,
		contracts.StepSignal{Line: line("a-1", testValidatorID, contracts.RoleValidator, contracts.KindModel,
			"fake-small", contracts.DecisionAllow, contracts.ReasonGranted, 300, 200)},
		contracts.StepSignal{Line: line("a-2", testValidatorID, contracts.RoleValidator, contracts.KindModel,
			"fake-small", contracts.DecisionDeny, contracts.ReasonBudgetExhausted, 0, 0)})

	suite.run()

	agents := suite.assertNotSettled("no refund agent payout").Agents
	suite.Require().Len(agents, 2)
	suite.Equal(contracts.AgentRow{AgentID: testValidatorID, Role: contracts.RoleValidator,
		State: contracts.AgentStateCutOff, TokensUsed: 500, TokenBudget: 4000}, agents[1])
	suite.Equal(contracts.AgentStateCompleted, agents[0].State)
}

func (suite *RefundWorkflowTestSuite) TestEndsRefundSettledGrantsBeforeCompleting() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testResolutionID)).
		Return(suite.result, nil).Once()
	suite.payingRefund(2 * time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testResolutionID, EndsOn: contracts.EndsOnRefundSettled},
		activities.FinishAgent{AgentID: testRefundID})
	var before contracts.RefundStatusResponse
	suite.env.RegisterDelayedCallback(func() { before = suite.status() }, 30*time.Second)
	suite.spawnAt(time.Second, testResolutionID, SpawnInput{Grant: suite.resolution})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	suite.Equal(contracts.RefundStatusRunning, before.Status, "still running before Finish")
	suite.Equal(contracts.RefundStatusCompleted, suite.status().Status, "completed only after Finish")
}

func (suite *RefundWorkflowTestSuite) TestWaitsForRunningSpawnsBeforeCompleting() {
	suite.onAdmit()
	suite.onCoordinator(10 * time.Second)
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(suite.result, nil).After(time.Minute).Once()
	var finishedAt time.Time
	start := suite.env.Now()
	suite.env.OnActivity(activities.ActivityFinish, mock.Anything, finishOf(obs.WorkflowCompleted,
		activities.FinishAgent{AgentID: testCoordinatorID}, activities.FinishAgent{AgentID: testValidatorID},
		activities.FinishAgent{AgentID: testRefundID})).Return(func(context.Context, activities.FinishInput) error {
		finishedAt = suite.env.Now()
		return nil
	}).Once()
	child := suite.spawnAt(time.Second, testValidatorID, SpawnInput{Grant: suite.validator})
	suite.payingRefund(2 * time.Second)
	late := suite.validator
	late.AgentID = "refund-user-a-order-1-validator-2"
	lateUpdate := suite.spawnAt(30*time.Second, late.AgentID, SpawnInput{Grant: late})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	_, _, err, done := child.snapshot()
	suite.True(done)
	suite.NoError(err)
	suite.GreaterOrEqual(finishedAt.Sub(start), 61*time.Second, "Finish runs after the running spawn returned")
	rejected, _, _, lateDone := lateUpdate.snapshot()
	suite.Require().Error(rejected, "a spawn after the coordinator returned is refused")
	suite.Contains(rejected.Error(), "refund workflow is finishing")
	suite.False(lateDone)
}

func (suite *RefundWorkflowTestSuite) TestFailsWhenCoordinatorFailsAfterRetries() {
	suite.onAdmit()
	var mu sync.Mutex
	attempts := 0
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, suite.coordinatorInput()).
		Return(func(context.Context, activities.RunAgentInput) (map[string]interface{}, error) {
			mu.Lock()
			defer mu.Unlock()
			attempts++
			return nil, errors.New("agent pod failed")
		})
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID})

	suite.run()

	suite.Require().Error(suite.env.GetWorkflowError())
	suite.Contains(suite.env.GetWorkflowError().Error(), "agent pod failed")
	mu.Lock()
	suite.Equal(activities.RunAgentMaxAttempts, attempts)
	mu.Unlock()
	status := suite.status()
	suite.Equal(contracts.RefundStatusFailed, status.Status)
	suite.Equal(contracts.AgentStateFailed, status.Agents[0].State)
}

func (suite *RefundWorkflowTestSuite) TestFailsWhenTheCoordinatorStoppedOnItsBudgetEvenAfterAPayout() {
	suite.onAdmit()
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, suite.coordinatorInput()).
		Return(map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyStopped: contracts.ReasonBudgetExhausted,
			contracts.StepKeyContent: ""}, nil).After(time.Minute).Once()
	suite.payingRefund(time.Second)
	suite.signalAt(30*time.Second, contracts.StepSignal{Line: line("c-1", testCoordinatorID, contracts.RoleCoordinator,
		contracts.KindModel, "fake-large", contracts.DecisionDeny, contracts.ReasonBudgetExhausted, 0, 0)})
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID})

	suite.run()

	status := suite.assertNotSettled("coordinator " + testCoordinatorID + " stopped: budget_exhausted")
	suite.Equal(contracts.AgentStateCutOff, status.Agents[0].State)
	suite.Equal(suite.paidOutcome(), status.Outcome, "the payout that was made is still shown")
}

func (suite *RefundWorkflowTestSuite) TestFailsWhenTheCoordinatorStoppedWithoutAPayout() {
	suite.onAdmit()
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, suite.coordinatorInput()).
		Return(map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyStopped: contracts.ReasonBudgetExhausted,
			contracts.StepKeyContent: ""}, nil).After(time.Minute).Once()
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID})

	suite.run()

	suite.Nil(suite.assertNotSettled("stopped: budget_exhausted").Outcome)
}

func (suite *RefundWorkflowTestSuite) TestFailsWhenTheCoordinatorEndsWithoutAnyRefundAgent() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID})

	suite.run()

	status := suite.assertNotSettled("refund " + testWorkflowID + " has no refund agent payout")
	suite.Nil(status.Outcome)
	suite.Equal(contracts.AgentStateCompleted, status.Agents[0].State)
}

func (suite *RefundWorkflowTestSuite) TestFailsWhenTheOnlyPayoutWasRefused() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.refundChild(time.Second, suite.refund, refusedResult(), true)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID})

	suite.run()

	suite.Nil(suite.assertNotSettled("no refund agent payout").Outcome)
}

func (suite *RefundWorkflowTestSuite) TestAPaidResultWithoutTheGatewayPayoutAllowDoesNotSettle() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.refundChild(time.Second, suite.refund, paidResult("pm-a-card", testPayoutID), false)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID})

	suite.run()

	suite.Nil(suite.assertNotSettled("no refund agent payout").Outcome, "the agent's own claim is not enough")
}

func (suite *RefundWorkflowTestSuite) TestAPaidResultOfAnotherRoleDoesNotSettle() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.refundChild(time.Second, suite.validator, paidResult("pm-a-card", testPayoutID), true)
	suite.onFinish(obs.WorkflowFailed, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID})

	suite.run()

	suite.Nil(suite.assertNotSettled("no refund agent payout").Outcome)
}

func (suite *RefundWorkflowTestSuite) TestSettlesOnTheSecondRefundAgentAfterTheFirstPayoutWasRefused() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	second := suite.grant(testRefund2ID, contracts.RoleRefund, 4000, "")
	suite.refundChild(time.Second, suite.refund, refusedResult(), true)
	suite.refundChild(20*time.Second, second, paidResult("pm-a-wallet", "po-000002"), true)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID}, activities.FinishAgent{AgentID: testRefund2ID})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	status := suite.status()
	suite.Equal(contracts.RefundStatusCompleted, status.Status)
	suite.Equal(&contracts.RefundOutcome{Paid: true, PaymentMethodID: "pm-a-wallet", PayoutID: "po-000002"},
		status.Outcome)
}

func (suite *RefundWorkflowTestSuite) TestAProviderDuplicateSettlesARerunWithoutAPayoutID() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.refundChild(time.Second, suite.refund, duplicateResult(), true)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	status := suite.status()
	suite.Equal(contracts.RefundStatusCompleted, status.Status)
	suite.Equal(&contracts.RefundOutcome{Paid: true}, status.Outcome)
}

func (suite *RefundWorkflowTestSuite) TestKeepsThePayoutIDWhenALaterRefundAgentGetsADuplicate() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	second := suite.grant(testRefund2ID, contracts.RoleRefund, 4000, "")
	suite.payingRefund(time.Second)
	suite.refundChild(20*time.Second, second, duplicateResult(), true)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID}, activities.FinishAgent{AgentID: testRefund2ID})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	suite.Equal(suite.paidOutcome(), suite.status().Outcome)
}

func (suite *RefundWorkflowTestSuite) TestSettlesOnARefundAgentThatFinishesAfterTheCoordinator() {
	suite.onAdmit()
	suite.onCoordinator(5 * time.Second)
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testRefundID)).
		Return(paidResult("pm-a-card", testPayoutID), nil).After(time.Minute).Once()
	suite.spawnAt(time.Second, testRefundID, SpawnInput{Grant: suite.refund})
	suite.signalAt(2*time.Second, payoutAllow(testRefundID, contracts.RoleRefund))
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	suite.Equal(suite.paidOutcome(), suite.status().Outcome)
}

func (suite *RefundWorkflowTestSuite) TestStatusQueryShowsTheOutcomeOnceTheRefundAgentPaid() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.payingRefund(time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testRefundID})
	var before, after contracts.RefundStatusResponse
	suite.env.RegisterDelayedCallback(func() { before = suite.status() }, 5*time.Second)
	suite.env.RegisterDelayedCallback(func() { after = suite.status() }, 30*time.Second)

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	suite.Nil(before.Outcome, "the payout allow line alone is not an outcome while the agent runs")
	suite.Equal(contracts.RefundStatusRunning, after.Status)
	suite.Equal(suite.paidOutcome(), after.Outcome, "the outcome shows while the coordinator still runs")
}

// A refund input that carries a child run timeout sets the child's start-to-close timeout, and the
// coordinator gets four times that.
func (suite *RefundWorkflowTestSuite) TestRunAgentTimeoutsFollowTheInputsChildRunTimeout() {
	child := runAgentOptions(contracts.RoleValidator, "durin-refunds", 20*time.Minute)
	suite.Equal(20*time.Minute, child.StartToCloseTimeout)
	coordinator := runAgentOptions(contracts.RoleCoordinator, "durin-refunds", 20*time.Minute)
	suite.Equal(80*time.Minute, coordinator.StartToCloseTimeout)
}

// The test environment does not enforce a mocked activity's start-to-close, so the options are asserted
// directly. spawnTimeout is TEMPORAL_SPAWN_TIMEOUT_MS of config.sample.yaml.
func (suite *RefundWorkflowTestSuite) TestCoordinatorRunAgentStartToCloseIsAtLeastFourSpawnTimeouts() {
	spawnTimeout := 900000 * time.Millisecond
	coordinator := runAgentOptions(contracts.RoleCoordinator, "durin-refunds", 0)
	suite.Equal(60*time.Minute, coordinator.StartToCloseTimeout)
	suite.GreaterOrEqual(coordinator.StartToCloseTimeout, 4*spawnTimeout)
	suite.Equal(15*time.Second, coordinator.HeartbeatTimeout, "the coordinator keeps its heartbeat")
	for _, role := range []string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms,
		contracts.RoleResolution} {
		child := runAgentOptions(role, "durin-refunds", 0)
		suite.Equal(spawnTimeout, child.StartToCloseTimeout, role)
		suite.Equal(15*time.Second, child.HeartbeatTimeout, role)
		suite.Equal(coordinator.RetryPolicy, child.RetryPolicy, role)
	}
}

// The coordinator runs on the capped queue, which bounds how many refunds run at once. A child stays on
// the workflow's own queue, so a refund that holds a slot can always run its children.
func (suite *RefundWorkflowTestSuite) TestOnlyTheCoordinatorRunsOnTheCappedQueue() {
	suite.Equal("durin-refunds-coordinators", runAgentOptions(contracts.RoleCoordinator, "durin-refunds", 0).TaskQueue)
	for _, role := range []string{contracts.RoleValidator, contracts.RoleRefund, contracts.RoleComms,
		contracts.RoleResolution} {
		suite.Empty(runAgentOptions(role, "durin-refunds", 0).TaskQueue, role)
	}
}

// The child reuse tests send a second spawn Update with another Update ID for the same agent ID, so the
// workflow's own reuse is tested and not Temporal's Update ID dedup.
func (suite *RefundWorkflowTestSuite) TestRepeatedSpawnOfARunningChildWaitsForItsOneRun() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	childResult := map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "order found"}
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(childResult, nil).After(10 * time.Second).Once()
	suite.payingRefund(30 * time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID}, activities.FinishAgent{AgentID: testRefundID})
	first := suite.spawnAt(time.Second, "spawn-1", SpawnInput{Grant: suite.validator})
	second := suite.spawnAt(3*time.Second, "spawn-2", SpawnInput{Grant: suite.validator})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	for _, update := range []*updateResult{first, second} {
		rejected, result, err, done := update.snapshot()
		suite.NoError(rejected)
		suite.True(done)
		suite.NoError(err)
		suite.Equal(contracts.SpawnResponse{AgentID: testValidatorID, Result: childResult}, result)
	}
	suite.env.AssertActivityNumberOfCalls(suite.T(), activities.ActivityRunAgent, 3)
	suite.Len(suite.status().Agents, 3, "one row for the validator")
}

func (suite *RefundWorkflowTestSuite) TestRepeatedSpawnOfAFinishedChildReturnsItsStoredResult() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	childResult := map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "order found"}
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(childResult, nil).After(10 * time.Second).Once()
	suite.payingRefund(40 * time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID}, activities.FinishAgent{AgentID: testRefundID})
	suite.spawnAt(time.Second, "spawn-1", SpawnInput{Grant: suite.validator})
	second := suite.spawnAt(20*time.Second, "spawn-2", SpawnInput{Grant: suite.validator})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	rejected, result, err, done := second.snapshot()
	suite.NoError(rejected)
	suite.True(done)
	suite.NoError(err)
	suite.Equal(contracts.SpawnResponse{AgentID: testValidatorID, Result: childResult}, result)
	suite.env.AssertActivityNumberOfCalls(suite.T(), activities.ActivityRunAgent, 3)
}

func (suite *RefundWorkflowTestSuite) TestRepeatedSpawnWhileTheChildRunsGetsItsFailure() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(nil, temporal.NewNonRetryableApplicationError("bad pod spec", activities.ErrorTypeInvalidPodSpec, nil)).
		After(10 * time.Second).Once()
	suite.payingRefund(30 * time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID}, activities.FinishAgent{AgentID: testRefundID})
	first := suite.spawnAt(time.Second, "spawn-1", SpawnInput{Grant: suite.validator})
	second := suite.spawnAt(3*time.Second, "spawn-2", SpawnInput{Grant: suite.validator})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	for _, update := range []*updateResult{first, second} {
		_, _, err, done := update.snapshot()
		suite.True(done)
		suite.Require().Error(err)
		suite.Contains(err.Error(), "bad pod spec")
	}
	suite.env.AssertActivityNumberOfCalls(suite.T(), activities.ActivityRunAgent, 3)
}

func (suite *RefundWorkflowTestSuite) TestSpawnOfAFailedChildRunsItAgain() {
	suite.onAdmit()
	suite.onCoordinator(time.Minute)
	childResult := map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "order found"}
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(nil, temporal.NewNonRetryableApplicationError("bad pod spec", activities.ErrorTypeInvalidPodSpec, nil)).
		After(10 * time.Second).Once()
	suite.env.OnActivity(activities.ActivityRunAgent, mock.Anything, runFor(testValidatorID)).
		Return(childResult, nil).After(10 * time.Second).Once()
	suite.payingRefund(40 * time.Second)
	suite.onFinish(obs.WorkflowCompleted, activities.FinishAgent{AgentID: testCoordinatorID},
		activities.FinishAgent{AgentID: testValidatorID}, activities.FinishAgent{AgentID: testRefundID})
	suite.spawnAt(time.Second, "spawn-1", SpawnInput{Grant: suite.validator})
	second := suite.spawnAt(20*time.Second, "spawn-2", SpawnInput{Grant: suite.validator})

	suite.run()

	suite.NoError(suite.env.GetWorkflowError())
	_, result, err, done := second.snapshot()
	suite.True(done)
	suite.NoError(err)
	suite.Equal(contracts.SpawnResponse{AgentID: testValidatorID, Result: childResult}, result)
	suite.env.AssertActivityNumberOfCalls(suite.T(), activities.ActivityRunAgent, 4)
	suite.Equal(contracts.AgentStateCompleted, suite.status().Agents[1].State)
}

func TestRefundWorkflowTestSuite(t *testing.T) {
	suite.Run(t, new(RefundWorkflowTestSuite))
}
