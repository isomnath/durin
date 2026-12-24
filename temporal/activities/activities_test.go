package activities

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
)

const (
	testAgentID = "refund-user-a-order-1-refund-1"
	testPod1    = "agent-refund-user-a-order-1-refund-1-1"
	testPod2    = "agent-refund-user-a-order-1-refund-1-2"
	testPod3    = "agent-refund-user-a-order-1-refund-1-3"
)

// setupTestLog loads the base config from env and points log.Log at a buffer.
func setupTestLog(t *testing.T) *bytes.Buffer {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT": "9090",
	} {
		t.Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	logs := &bytes.Buffer{}
	log.Log.SetOutput(logs)
	return logs
}

// counter returns the value of one counter series, by metric name and, for a vector, its one label value.
func counter(metrics *obs.Metrics, name, labelValue string) float64 {
	families, err := metrics.Registry().Gather()
	if err != nil {
		return -1
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if len(metric.GetLabel()) == 1 && metric.GetLabel()[0].GetValue() == labelValue {
				return metric.GetCounter().GetValue()
			}
		}
	}
	return 0
}

// histogramCount and histogramSum add up every series of one histogram family.
func histogramCount(metrics *obs.Metrics, name string) uint64 {
	var count uint64
	families, _ := metrics.Registry().Gather()
	for _, family := range families {
		if family.GetName() == name {
			for _, metric := range family.GetMetric() {
				count += metric.GetHistogram().GetSampleCount()
			}
		}
	}
	return count
}

func histogramSum(metrics *obs.Metrics, name string) float64 {
	var sum float64
	families, _ := metrics.Registry().Gather()
	for _, family := range families {
		if family.GetName() == name {
			for _, metric := range family.GetMetric() {
				sum += metric.GetHistogram().GetSampleSum()
			}
		}
	}
	return sum
}

// fixture is the shared unit under test: the activities over the two contract mocks, run in a Temporal
// test activity environment with a fixed attempt and a 1 ms poll.
type fixture struct {
	testsuite.WorkflowTestSuite
	launcher   *MockPodLauncher
	gateway    *MockAgentGateway
	metrics    *obs.Metrics
	activities *Activities
	env        *testsuite.TestActivityEnvironment
	attempt    int
	heartbeats int
	mu         sync.Mutex
}

func (f *fixture) setup() {
	f.launcher = &MockPodLauncher{}
	f.gateway = &MockAgentGateway{}
	f.metrics = obs.NewMetrics()
	f.activities = NewActivities(f.launcher, f.gateway, f.metrics)
	f.activities.pollInterval = time.Millisecond
	f.attempt = 1
	f.activities.attemptOf = func(context.Context) int { return f.attempt }
	f.activities.runIDOf = func(context.Context) string { return "run-1" }
	f.heartbeats = 0
	// The SDK batches heartbeats before they reach a listener, so the suite counts the calls themselves
	// and still sends each one to the SDK.
	f.activities.heartbeat = func(ctx context.Context, details ...interface{}) {
		f.mu.Lock()
		f.heartbeats++
		f.mu.Unlock()
		activity.RecordHeartbeat(ctx, details...)
	}
	f.env = f.NewTestActivityEnvironment()
	f.env.RegisterActivity(f.activities)
}

type RunAgentTestSuite struct {
	suite.Suite
	fixture
	input  RunAgentInput
	result map[string]interface{}
}

// SetupTest builds the activities over mock launcher and gateway, attempt 1, and the input of the first
// refund child of refund-user-a-order-1 with its spawn context.
func (suite *RunAgentTestSuite) SetupTest() {
	setupTestLog(suite.T())
	suite.setup()
	suite.input = RunAgentInput{
		Grant: contracts.Grant{AgentID: testAgentID, Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme",
			WorkflowID: "refund-user-a-order-1", TokenBudget: 4000},
		Context: map[string]interface{}{"order_id": "order-1", "payment_method_id": "pm-a-card"},
	}
	suite.result = map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "paid"}
}

func (suite *RunAgentTestSuite) TearDownTest() {
	suite.launcher.AssertExpectations(suite.T())
	suite.gateway.AssertExpectations(suite.T())
}

func (suite *RunAgentTestSuite) spec(attempt int) contracts.AgentPodSpec {
	return contracts.AgentPodSpec{WorkflowID: "refund-user-a-order-1", AgentID: testAgentID, Role: contracts.RoleRefund,
		UserID: "user-a", Tenant: "acme", Attempt: attempt,
		Context: map[string]interface{}{"order_id": "order-1", "payment_method_id": "pm-a-card"}}
}

func (suite *RunAgentTestSuite) onLaunch(attempt int, pod string) {
	suite.launcher.On("Launch", mock.Anything, suite.spec(attempt)).Return(pod, nil).Once()
}

func (suite *RunAgentTestSuite) onStatus(pod string, states ...contracts.PodState) {
	for _, state := range states {
		suite.launcher.On("Status", mock.Anything, pod).Return(state, nil).Once()
	}
}

func (suite *RunAgentTestSuite) onFinal(done bool) {
	result := suite.result
	if !done {
		result = nil
	}
	suite.gateway.On("FinalResult", mock.Anything, testAgentID).Return(result, done, nil).Once()
}

func (suite *RunAgentTestSuite) onRelease() {
	suite.launcher.On("Release", mock.Anything, testAgentID).Return(nil).Once()
}

func (suite *RunAgentTestSuite) run() (map[string]interface{}, error) {
	value, err := suite.env.ExecuteActivity(suite.activities.RunAgent, suite.input)
	if err != nil {
		return nil, err
	}
	var result map[string]interface{}
	suite.Require().NoError(value.Get(&result))
	return result, nil
}

// requireRetryable asserts a failed attempt that Temporal retries, with the sentinel's text.
func (suite *RunAgentTestSuite) requireRetryable(err error, text string) {
	suite.Require().Error(err)
	var appErr *temporal.ApplicationError
	suite.Require().True(errors.As(err, &appErr), err.Error())
	suite.False(appErr.NonRetryable())
	suite.Contains(err.Error(), text)
}

func (suite *RunAgentTestSuite) TestLaunchesPodWithAttemptInName() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodSucceeded)
	suite.onFinal(true)
	suite.onRelease()

	result, err := suite.run()

	suite.Require().NoError(err)
	suite.Equal(suite.result, result)
	suite.launcher.AssertCalled(suite.T(), "Status", mock.Anything, testPod1)
}

func (suite *RunAgentTestSuite) TestHeartbeatsWhilePodRuns() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodPending, contracts.PodRunning, contracts.PodRunning, contracts.PodRunning,
		contracts.PodSucceeded)
	suite.onFinal(true)
	suite.onRelease()

	_, err := suite.run()

	suite.Require().NoError(err)
	suite.mu.Lock()
	defer suite.mu.Unlock()
	suite.GreaterOrEqual(suite.heartbeats, 5, "one heartbeat per status poll")
}

func (suite *RunAgentTestSuite) TestPodGoneWithoutFinalStepIsRetryable() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodRunning, contracts.PodGone)
	suite.onFinal(false)

	_, err := suite.run()

	suite.requireRetryable(err, "agent pod gone")
	suite.launcher.AssertNotCalled(suite.T(), "Release", mock.Anything, mock.Anything)
}

func (suite *RunAgentTestSuite) TestPodFailedIsRetryable() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodFailed)
	suite.onFinal(false)

	_, err := suite.run()

	suite.requireRetryable(err, "agent pod failed")
}

func (suite *RunAgentTestSuite) TestSucceededWithoutFinalStepIsRetryable() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodSucceeded)
	suite.onFinal(false)

	_, err := suite.run()

	suite.requireRetryable(err, "agent pod failed")
	suite.Contains(err.Error(), "ended succeeded without a final step")
}

func (suite *RunAgentTestSuite) TestPodGoneAfterFinalStepReturnsTheResult() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodRunning, contracts.PodGone)
	suite.onFinal(true)
	suite.onRelease()

	result, err := suite.run()

	suite.Require().NoError(err, "a pod killed after its final step is not respawned")
	suite.Equal(suite.result, result)
}

func (suite *RunAgentTestSuite) TestDeletesEarlierAttemptPodsBeforeLaunch() {
	suite.attempt = 3
	var mu sync.Mutex
	var order []string
	record := func(name string) func(mock.Arguments) {
		return func(mock.Arguments) {
			mu.Lock()
			defer mu.Unlock()
			order = append(order, name)
		}
	}
	suite.launcher.On("Delete", mock.Anything, testPod1).Run(record("delete-1")).Return(nil).Once()
	suite.launcher.On("Delete", mock.Anything, testPod2).Run(record("delete-2")).Return(nil).Once()
	suite.launcher.On("Launch", mock.Anything, suite.spec(3)).Run(record("launch-3")).Return(testPod3, nil).Once()
	suite.onStatus(testPod3, contracts.PodSucceeded)
	suite.onFinal(true)
	suite.onRelease()

	_, err := suite.run()

	suite.Require().NoError(err)
	mu.Lock()
	defer mu.Unlock()
	suite.Equal([]string{"delete-1", "delete-2", "launch-3"}, order)
}

func (suite *RunAgentTestSuite) TestCountsARespawnOnAttemptTwo() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodGone)
	suite.onFinal(false)
	_, err := suite.run()
	suite.Require().Error(err)
	suite.Equal(0.0, counter(suite.metrics, obs.AgentRespawnsTotal, contracts.RoleRefund), "attempt 1 is no respawn")

	suite.attempt = 2
	suite.launcher.On("Delete", mock.Anything, testPod1).Return(nil).Once()
	suite.onLaunch(2, testPod2)
	suite.onStatus(testPod2, contracts.PodSucceeded)
	suite.onFinal(true)
	suite.onRelease()

	_, err = suite.run()

	suite.Require().NoError(err)
	suite.Equal(1.0, counter(suite.metrics, obs.AgentRespawnsTotal, contracts.RoleRefund))
}

func (suite *RunAgentTestSuite) TestReleasesPodAndServiceAccountWhenDone() {
	suite.onLaunch(1, testPod1)
	suite.onStatus(testPod1, contracts.PodSucceeded)
	suite.onFinal(true)
	suite.onRelease()

	_, err := suite.run()

	suite.Require().NoError(err)
	suite.launcher.AssertCalled(suite.T(), "Release", mock.Anything, testAgentID)
}

func (suite *RunAgentTestSuite) TestReleasesOnTheLastFailedAttempt() {
	suite.attempt = 2
	suite.launcher.On("Delete", mock.Anything, testPod1).Return(nil).Once()
	suite.onLaunch(2, testPod2)
	suite.onStatus(testPod2, contracts.PodFailed)
	suite.onFinal(false)
	_, err := suite.run()
	suite.Require().Error(err)
	suite.launcher.AssertNotCalled(suite.T(), "Release", mock.Anything, mock.Anything)

	suite.attempt = RunAgentMaxAttempts
	suite.launcher.On("Delete", mock.Anything, testPod1).Return(nil).Once()
	suite.launcher.On("Delete", mock.Anything, testPod2).Return(nil).Once()
	suite.onLaunch(3, testPod3)
	suite.onStatus(testPod3, contracts.PodFailed)
	suite.onFinal(false)
	suite.onRelease()

	_, err = suite.run()

	suite.requireRetryable(err, "agent pod failed")
	suite.launcher.AssertCalled(suite.T(), "Release", mock.Anything, testAgentID)
}

func (suite *RunAgentTestSuite) TestInvalidPodSpecIsNotRetried() {
	suite.launcher.On("Launch", mock.Anything, suite.spec(1)).
		Return("", fmt.Errorf("%w: agent ID outside the pattern", errs.ErrInvalidPodSpec)).Once()
	suite.onRelease()

	_, err := suite.run()

	suite.Require().Error(err)
	var appErr *temporal.ApplicationError
	suite.Require().True(errors.As(err, &appErr))
	suite.True(appErr.NonRetryable())
	suite.Equal(ErrorTypeInvalidPodSpec, appErr.Type())
}

func (suite *RunAgentTestSuite) TestStatusReadErrorKeepsPolling() {
	suite.onLaunch(1, testPod1)
	suite.launcher.On("Status", mock.Anything, testPod1).Return(contracts.PodState(""), errors.New("k8s: API server answered 500")).Once()
	suite.onStatus(testPod1, contracts.PodSucceeded)
	suite.onFinal(true)
	suite.onRelease()

	_, err := suite.run()

	suite.Require().NoError(err, "a failed status read does not fail the attempt")
}

func TestRunAgentTestSuite(t *testing.T) {
	suite.Run(t, new(RunAgentTestSuite))
}

type ActivitiesTestSuite struct {
	suite.Suite
	fixture
	logs        *bytes.Buffer
	coordinator contracts.Grant
}

// SetupTest builds the activities over mock launcher and gateway and the coordinator grant of
// refund-user-a-order-1.
func (suite *ActivitiesTestSuite) SetupTest() {
	suite.logs = setupTestLog(suite.T())
	suite.setup()
	suite.coordinator = contracts.Grant{AgentID: "refund-user-a-order-1-coordinator", Role: contracts.RoleCoordinator,
		UserID: "user-a", Tenant: "acme", WorkflowID: "refund-user-a-order-1", TokenBudget: 20000,
		Tools: []string{}, MaySpawn: []string{"validator", "refund", "comms", "resolution"}}
}

func (suite *ActivitiesTestSuite) TearDownTest() {
	suite.gateway.AssertExpectations(suite.T())
}

func (suite *ActivitiesTestSuite) finishInput(outcome string) FinishInput {
	return FinishInput{Outcome: outcome, Agents: []FinishAgent{
		{AgentID: "refund-user-a-order-2-coordinator"},
		{AgentID: "refund-user-a-order-2-refund-1"},
		{AgentID: "refund-user-a-order-2-resolution-1", EndsOn: contracts.EndsOnRefundSettled},
		{AgentID: "refund-user-a-order-2-resolution-2", EndsOn: contracts.EndsOnRefundSettled},
	}}
}

func (suite *ActivitiesTestSuite) TestAdmitRootReturnsTheCoordinatorGrant() {
	suite.gateway.On("AdmitRoot", mock.Anything, "refund-user-a-order-1", "user-a").Return(suite.coordinator, nil).Once()

	value, err := suite.env.ExecuteActivity(suite.activities.AdmitRoot,
		AdmitRootInput{WorkflowID: "refund-user-a-order-1", UserID: "user-a"})

	suite.Require().NoError(err)
	var grant contracts.Grant
	suite.Require().NoError(value.Get(&grant))
	suite.Equal(suite.coordinator, grant)

	// A user in no tenant is not retried. Any other error is.
	suite.gateway.On("AdmitRoot", mock.Anything, "refund-user-zz-order-1", "user-zz").
		Return(contracts.Grant{}, fmt.Errorf("%w: user user-zz", errs.ErrUserNotInTenant)).Once()
	_, err = suite.env.ExecuteActivity(suite.activities.AdmitRoot,
		AdmitRootInput{WorkflowID: "refund-user-zz-order-1", UserID: "user-zz"})
	var appErr *temporal.ApplicationError
	suite.Require().True(errors.As(err, &appErr))
	suite.True(appErr.NonRetryable())
	suite.Equal(ErrorTypeUserNotInTenant, appErr.Type())

	suite.gateway.On("AdmitRoot", mock.Anything, "refund-user-a-order-1", "user-a").
		Return(contracts.Grant{}, errors.New("gateway: registry busy")).Once()
	_, err = suite.env.ExecuteActivity(suite.activities.AdmitRoot,
		AdmitRootInput{WorkflowID: "refund-user-a-order-1", UserID: "user-a"})
	suite.Require().True(errors.As(err, &appErr))
	suite.False(appErr.NonRetryable())
}

func (suite *ActivitiesTestSuite) TestAdmitRootHandsTheGatewayTheRunIDOfThisWorkflowRun() {
	var seen string
	suite.gateway.On("AdmitRoot", mock.Anything, "refund-user-a-order-1", "user-a").Run(func(args mock.Arguments) {
		seen = contracts.RunIDFrom(args.Get(0).(context.Context))
	}).Return(suite.coordinator, nil).Once()

	_, err := suite.env.ExecuteActivity(suite.activities.AdmitRoot,
		AdmitRootInput{WorkflowID: "refund-user-a-order-1", UserID: "user-a"})

	suite.Require().NoError(err)
	suite.Equal("run-1", seen, "a rerun is told from a retry by the RunID")
}

func (suite *ActivitiesTestSuite) TestFinishEndsRefundSettledGrantsAndCountsTheOutcome() {
	suite.gateway.On("EndGrant", mock.Anything, "refund-user-a-order-2-resolution-1").Return(nil).Once()
	suite.gateway.On("EndGrant", mock.Anything, "refund-user-a-order-2-resolution-2").Return(nil).Once()

	_, err := suite.env.ExecuteActivity(suite.activities.Finish, suite.finishInput(obs.WorkflowCompleted))

	suite.Require().NoError(err)
	suite.gateway.AssertNumberOfCalls(suite.T(), "EndGrant", 2)
	suite.Equal(1.0, counter(suite.metrics, obs.WorkflowsTotal, obs.WorkflowCompleted))
	suite.Equal(0.0, counter(suite.metrics, obs.WorkflowsTotal, obs.WorkflowFailed))

	_, err = suite.env.ExecuteActivity(suite.activities.Finish, FinishInput{Outcome: obs.WorkflowFailed,
		Agents: []FinishAgent{{AgentID: "refund-user-a-order-3-coordinator"}}})
	suite.Require().NoError(err)
	suite.Equal(1.0, counter(suite.metrics, obs.WorkflowsTotal, obs.WorkflowFailed))
}

func (suite *ActivitiesTestSuite) TestFinishRecordsTheWorkflowDurationOnlyWithAStartTime() {
	_, err := suite.env.ExecuteActivity(suite.activities.Finish, FinishInput{Outcome: obs.WorkflowCompleted})
	suite.Require().NoError(err)
	suite.Equal(uint64(0), histogramCount(suite.metrics, obs.WorkflowDurationSeconds))

	_, err = suite.env.ExecuteActivity(suite.activities.Finish,
		FinishInput{Outcome: obs.WorkflowCompleted, StartedAt: time.Now().Add(-30 * time.Second)})
	suite.Require().NoError(err)
	suite.Equal(uint64(1), histogramCount(suite.metrics, obs.WorkflowDurationSeconds))
	suite.GreaterOrEqual(histogramSum(suite.metrics, obs.WorkflowDurationSeconds), 30.0)
}

func (suite *ActivitiesTestSuite) TestFinishTreatsAnUnknownAgentAsAlreadyEnded() {
	suite.gateway.On("EndGrant", mock.Anything, "refund-user-a-order-2-resolution-1").
		Return(fmt.Errorf("gateway: %w refund-user-a-order-2-resolution-1", errs.ErrGrantNotFound)).Once()
	suite.gateway.On("EndGrant", mock.Anything, "refund-user-a-order-2-resolution-2").Return(nil).Once()

	_, err := suite.env.ExecuteActivity(suite.activities.Finish, suite.finishInput(obs.WorkflowCompleted))

	suite.Require().NoError(err, "after a durin restart the grant is gone, which is ended")
	suite.Equal(1.0, counter(suite.metrics, obs.WorkflowsTotal, obs.WorkflowCompleted))
	suite.Contains(suite.logs.String(), "grant of refund-user-a-order-2-resolution-1 already gone, counted as ended")
}

func (suite *ActivitiesTestSuite) TestFinishRetriesAnyOtherEndGrantErrorBeforeCounting() {
	suite.gateway.On("EndGrant", mock.Anything, "refund-user-a-order-2-resolution-1").
		Return(errors.New("gateway: grant store unavailable")).Once()

	_, err := suite.env.ExecuteActivity(suite.activities.Finish, suite.finishInput(obs.WorkflowCompleted))

	suite.Require().Error(err)
	var appErr *temporal.ApplicationError
	suite.Require().True(errors.As(err, &appErr))
	suite.False(appErr.NonRetryable())
	suite.Equal(0.0, counter(suite.metrics, obs.WorkflowsTotal, obs.WorkflowCompleted), "not counted before it succeeds")
}

func TestActivitiesTestSuite(t *testing.T) {
	suite.Run(t, new(ActivitiesTestSuite))
}
