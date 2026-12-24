package workflows

import (
	"bytes"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/activities"
)

// RefundWorkflowRespawnTestSuite runs the workflow with the real activities over the two contract mocks,
// so Temporal's own retry drives RunAgent's attempts.
type RefundWorkflowRespawnTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite
	env      *testsuite.TestWorkflowEnvironment
	launcher *activities.MockPodLauncher
	gateway  *activities.MockAgentGateway
	metrics  *obs.Metrics
	grant    contracts.Grant
}

// SetupTest loads the base config for the activity log lines, then builds the environment with the
// workflow and the real activities, the workflow ID refund-user-a-order-1 and the coordinator grant.
func (suite *RefundWorkflowRespawnTestSuite) SetupTest() {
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
	suite.launcher = &activities.MockPodLauncher{}
	suite.gateway = &activities.MockAgentGateway{}
	suite.metrics = obs.NewMetrics()
	suite.env = suite.NewTestWorkflowEnvironment()
	suite.env.RegisterWorkflowWithOptions(RefundWorkflow, workflow.RegisterOptions{Name: WorkflowRefund})
	suite.env.RegisterActivity(activities.NewActivities(suite.launcher, suite.gateway, suite.metrics))
	suite.env.SetStartWorkflowOptions(client.StartWorkflowOptions{ID: testWorkflowID})
	suite.grant = contracts.Grant{AgentID: testCoordinatorID, Role: contracts.RoleCoordinator, UserID: "user-a",
		Tenant: "acme", WorkflowID: testWorkflowID, TokenBudget: 20000}
}

func (suite *RefundWorkflowRespawnTestSuite) TearDownTest() {
	suite.launcher.AssertExpectations(suite.T())
	suite.gateway.AssertExpectations(suite.T())
	viper.Reset()
}

func (suite *RefundWorkflowRespawnTestSuite) spec(attempt int) contracts.AgentPodSpec {
	return contracts.AgentPodSpec{WorkflowID: testWorkflowID, AgentID: testCoordinatorID, Role: contracts.RoleCoordinator,
		UserID: "user-a", Tenant: "acme", Attempt: attempt, Context: map[string]interface{}{
			"user_id": "user-a", "order_id": "order-1", "ticket_text": "Please refund."}}
}

// payingRefund spawns a refund child on the first attempt that pays, with its payout allow line, so the
// refund settles.
func (suite *RefundWorkflowRespawnTestSuite) payingRefund() {
	refund := contracts.Grant{AgentID: testRefundID, Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme",
		WorkflowID: testWorkflowID, TokenBudget: 4000}
	pod := contracts.AgentPodName(testRefundID, 1)
	suite.launcher.On("Launch", mock.Anything, contracts.AgentPodSpec{WorkflowID: testWorkflowID,
		AgentID: testRefundID, Role: contracts.RoleRefund, UserID: "user-a", Tenant: "acme", Attempt: 1,
		Context: map[string]interface{}{}}).Return(pod, nil).Once()
	suite.launcher.On("Status", mock.Anything, pod).Return(contracts.PodSucceeded, nil).Once()
	suite.gateway.On("FinalResult", mock.Anything, testRefundID).
		Return(paidResult("pm-a-card", testPayoutID), true, nil).Once()
	suite.launcher.On("Release", mock.Anything, testRefundID).Return(nil).Once()
	suite.env.RegisterDelayedCallback(func() {
		suite.env.SignalWorkflow(SignalAgentStep, payoutAllow(testRefundID, contracts.RoleRefund))
		suite.env.UpdateWorkflow(UpdateSpawn, testRefundID, &testsuite.TestUpdateCallback{
			OnReject:   func(err error) { suite.Fail("refund spawn rejected", err.Error()) },
			OnComplete: func(_ any, err error) { suite.NoError(err, "refund spawn") },
		}, SpawnInput{Grant: refund, Context: map[string]interface{}{}})
	}, 0)
}

func (suite *RefundWorkflowRespawnTestSuite) TestRespawnsALostAgentWithTheNextAttemptAndCompletes() {
	pod1 := contracts.AgentPodName(testCoordinatorID, 1)
	pod2 := contracts.AgentPodName(testCoordinatorID, 2)
	suite.gateway.On("AdmitRoot", mock.Anything, testWorkflowID, "user-a").Return(suite.grant, nil).Once()
	suite.launcher.On("Launch", mock.Anything, suite.spec(1)).Return(pod1, nil).Once()
	suite.launcher.On("Status", mock.Anything, pod1).Return(contracts.PodGone, nil).Once()
	suite.gateway.On("FinalResult", mock.Anything, testCoordinatorID).Return(nil, false, nil).Once()
	suite.launcher.On("Delete", mock.Anything, pod1).Return(nil).Once()
	suite.launcher.On("Launch", mock.Anything, suite.spec(2)).Return(pod2, nil).Once()
	suite.launcher.On("Status", mock.Anything, pod2).Return(contracts.PodSucceeded, nil).Once()
	suite.gateway.On("FinalResult", mock.Anything, testCoordinatorID).
		Return(map[string]interface{}{contracts.StepKeyDone: true, contracts.StepKeyContent: "refunded"}, true, nil).Once()
	suite.launcher.On("Release", mock.Anything, testCoordinatorID).Return(nil).Once()
	suite.payingRefund()

	suite.env.ExecuteWorkflow(WorkflowRefund, RefundInput{UserID: "user-a", OrderID: "order-1",
		TicketText: "Please refund.", Tenant: "acme"})

	suite.Require().True(suite.env.IsWorkflowCompleted())
	suite.Require().NoError(suite.env.GetWorkflowError())
	value, err := suite.env.QueryWorkflow(QueryStatus)
	suite.Require().NoError(err)
	var status contracts.RefundStatusResponse
	suite.Require().NoError(value.Get(&status))
	suite.Equal(contracts.RefundStatusCompleted, status.Status)
	suite.Equal(contracts.AgentStateCompleted, status.Agents[0].State, "same agent ID, completed on attempt 2")
	families, err := suite.metrics.Registry().Gather()
	suite.Require().NoError(err)
	values := map[string]float64{}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			if len(metric.GetLabel()) == 1 {
				values[family.GetName()+"/"+metric.GetLabel()[0].GetValue()] = metric.GetCounter().GetValue()
			}
		}
	}
	suite.Equal(1.0, values[obs.AgentRespawnsTotal+"/coordinator"])
	suite.Equal(1.0, values[obs.WorkflowsTotal+"/completed"])
}

func TestRefundWorkflowRespawnTestSuite(t *testing.T) {
	suite.Run(t, new(RefundWorkflowRespawnTestSuite))
}
