package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/converter"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/workflows"
)

type RefundServiceTestSuite struct {
	suite.Suite
	ctx      context.Context
	temporal *MockTemporalClient
	tenants  *MockTenantResolver
	metrics  *obs.Metrics
	service  *RefundService
	request  contracts.CreateRefundRequest
}

// SetupTest builds the refund service over a mock Temporal client and a mock tenant resolver that puts
// user-a in acme, with fresh metrics, namespace durin and task queue durin-refunds.
func (suite *RefundServiceTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.temporal = &MockTemporalClient{}
	suite.tenants = &MockTenantResolver{}
	suite.tenants.On("TenantOf", "user-a").Return("acme", nil).Maybe()
	suite.metrics = obs.NewMetrics()
	suite.service = NewRefundService(suite.temporal, suite.tenants, suite.metrics,
		RefundServiceConfig{Namespace: "durin", TaskQueue: "durin-refunds", ChildRunTimeout: 20 * time.Minute})
	suite.request = contracts.CreateRefundRequest{UserID: "user-a", OrderID: "order-1", TicketText: "Please refund."}
}

func (suite *RefundServiceTestSuite) TearDownTest() {
	suite.temporal.AssertExpectations(suite.T())
}

// counter returns the value of one counter series, by metric name and, for a vector, its one label value.
func (suite *RefundServiceTestSuite) counter(name, labelValue string) float64 {
	families, err := suite.metrics.Registry().Gather()
	suite.Require().NoError(err)
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if labelValue == "" || (len(metric.GetLabel()) == 1 && metric.GetLabel()[0].GetValue() == labelValue) {
				return metric.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func (suite *RefundServiceTestSuite) onStart(started bool) {
	suite.temporal.On("StartWorkflow", mock.Anything, mock.Anything).
		Return(&workflowservice.StartWorkflowExecutionResponse{RunId: "run-1", Started: started}, nil).Once()
}

func (suite *RefundServiceTestSuite) TestSubmitStartsWithUseExistingAndAllowDuplicateFailedOnly() {
	var sent *workflowservice.StartWorkflowExecutionRequest
	suite.temporal.On("StartWorkflow", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		sent = args.Get(1).(*workflowservice.StartWorkflowExecutionRequest)
	}).Return(&workflowservice.StartWorkflowExecutionResponse{RunId: "run-1", Started: true}, nil).Once()

	resp, err := suite.service.Submit(suite.ctx, suite.request)

	suite.Require().NoError(err)
	suite.Equal(contracts.CreateRefundResponse{RefundID: "refund-user-a-order-1", Status: "running", Joined: false}, resp)
	suite.Require().NotNil(sent)
	suite.Equal("durin", sent.GetNamespace())
	suite.Equal("refund-user-a-order-1", sent.GetWorkflowId())
	suite.Equal("RefundWorkflow", sent.GetWorkflowType().GetName())
	suite.Equal("durin-refunds", sent.GetTaskQueue().GetName())
	suite.Equal(enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING, sent.GetWorkflowIdConflictPolicy())
	suite.Equal(enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE_FAILED_ONLY, sent.GetWorkflowIdReusePolicy())
	suite.NotEmpty(sent.GetRequestId())
	var input workflows.RefundInput
	suite.Require().NoError(converter.GetDefaultDataConverter().FromPayloads(sent.GetInput(), &input))
	suite.Equal(workflows.RefundInput{UserID: "user-a", OrderID: "order-1", TicketText: "Please refund.", Tenant: "acme",
		ChildRunTimeoutMS: 1200000}, input)
}

func (suite *RefundServiceTestSuite) TestSubmitReturnsJoinedForARunningWorkflow() {
	suite.onStart(false)

	resp, err := suite.service.Submit(suite.ctx, suite.request)

	suite.Require().NoError(err)
	suite.Equal(contracts.CreateRefundResponse{RefundID: "refund-user-a-order-1", Status: "running", Joined: true}, resp)
}

// TestSubmitReturnsJoinedForARunningWorkflow's concurrent twin: two duplicates at once, the server
// starts one and the other uses the existing run, so exactly one answer has joined false.
func (suite *RefundServiceTestSuite) TestSubmitCountsStartedAndJoined() {
	suite.onStart(true)
	suite.onStart(false)
	results := make(chan contracts.CreateRefundResponse, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := suite.service.Submit(suite.ctx, suite.request)
			suite.NoError(err)
			results <- resp
		}()
	}
	wg.Wait()
	close(results)

	joined := map[bool]int{}
	for resp := range results {
		suite.Equal("refund-user-a-order-1", resp.RefundID)
		joined[resp.Joined]++
	}
	suite.Equal(map[bool]int{false: 1, true: 1}, joined)
	suite.Equal(1.0, suite.counter(obs.WorkflowsTotal, obs.WorkflowStarted))
	suite.Equal(1.0, suite.counter(obs.WorkflowDuplicatesJoinedTotal, ""))
}

func (suite *RefundServiceTestSuite) TestSubmitReturnsConflictWhenWorkflowCompleted() {
	suite.temporal.On("StartWorkflow", mock.Anything, mock.Anything).Return(nil,
		serviceerror.NewWorkflowExecutionAlreadyStarted("Workflow execution already finished successfully", "req", "run-1")).Once()

	_, err := suite.service.Submit(suite.ctx, suite.request)

	suite.ErrorIs(err, errs.ErrRefundCompleted)
	suite.Equal(0.0, suite.counter(obs.WorkflowsTotal, obs.WorkflowStarted))
	suite.Equal(0.0, suite.counter(obs.WorkflowDuplicatesJoinedTotal, ""))
}

func (suite *RefundServiceTestSuite) TestSubmitRefusesAUserInNoTenant() {
	suite.tenants.On("TenantOf", "user-zz").Return("", fmt.Errorf("%w: user user-zz", errs.ErrUserNotInTenant)).Once()
	suite.request.UserID = "user-zz"

	_, err := suite.service.Submit(suite.ctx, suite.request)

	suite.ErrorIs(err, errs.ErrUserNotInTenant)
	suite.temporal.AssertNotCalled(suite.T(), "StartWorkflow", mock.Anything, mock.Anything)
}

func (suite *RefundServiceTestSuite) TestSubmitReturnsUnavailableWhenTemporalIsDown() {
	for _, temporalErr := range []error{serviceerror.NewUnavailable("connection refused"), context.DeadlineExceeded,
		errors.New("dial tcp 127.0.0.1:7233: connect: connection refused")} {
		suite.temporal.On("StartWorkflow", mock.Anything, mock.Anything).Return(nil, temporalErr).Once()

		_, err := suite.service.Submit(suite.ctx, suite.request)

		suite.ErrorIs(err, errs.ErrWorkflowUnavailable, temporalErr.Error())
	}
	suite.Equal(0.0, suite.counter(obs.WorkflowsTotal, obs.WorkflowStarted))
}

func (suite *RefundServiceTestSuite) TestSubmitRefusesAnInvalidRequestBeforeAnyCall() {
	for _, req := range []contracts.CreateRefundRequest{
		{OrderID: "order-1"}, {UserID: "user-a"}, {UserID: "user-", OrderID: "order-1"},
		{UserID: "user-a", OrderID: "order-12345678901"},
		{UserID: "user-a", OrderID: "order-1", TicketText: strings.Repeat("é", 2001)},
	} {
		_, err := suite.service.Submit(suite.ctx, req)

		suite.ErrorIs(err, errs.ErrInvalidRequest, fmt.Sprintf("%+v", req))
	}
	suite.onStart(true)
	_, err := suite.service.Submit(suite.ctx, contracts.CreateRefundRequest{UserID: "user-a", OrderID: "order-1",
		TicketText: strings.Repeat("é", 2000)})
	suite.NoError(err, "2000 characters pass the check and reach Temporal")
}

func (suite *RefundServiceTestSuite) TestStatusReturnsNotFoundForAnUnknownRefund() {
	suite.temporal.On("QueryWorkflow", mock.Anything, "refund-user-a-order-9", "status", mock.Anything).
		Return(serviceerror.NewNotFound("workflow not found")).Once()

	_, err := suite.service.Status(suite.ctx, "refund-user-a-order-9")
	suite.ErrorIs(err, errs.ErrRefundNotFound)

	_, err = suite.service.Status(suite.ctx, "refund-user-a-order-12345678901")
	suite.ErrorIs(err, errs.ErrRefundNotFound, "an ID outside the pattern never reaches Temporal")
}

func (suite *RefundServiceTestSuite) TestStatusReturnsTheQueryAnswer() {
	want := contracts.RefundStatusResponse{Status: "running", Steps: []contracts.StepRow{},
		Agents: []contracts.AgentRow{{AgentID: "refund-user-a-order-1-coordinator", Role: "coordinator",
			State: "running", TokenBudget: 20000}}}
	suite.temporal.On("QueryWorkflow", mock.Anything, "refund-user-a-order-1", "status", mock.Anything).
		Run(func(args mock.Arguments) { *args.Get(3).(*contracts.RefundStatusResponse) = want }).Return(nil).Once()

	got, err := suite.service.Status(suite.ctx, "refund-user-a-order-1")

	suite.Require().NoError(err)
	suite.Equal(want, got)

	suite.temporal.On("QueryWorkflow", mock.Anything, "refund-user-a-order-1", "status", mock.Anything).
		Return(serviceerror.NewUnavailable("down")).Once()
	_, err = suite.service.Status(suite.ctx, "refund-user-a-order-1")
	suite.ErrorIs(err, errs.ErrWorkflowUnavailable)
}

func TestRefundServiceTestSuite(t *testing.T) {
	suite.Run(t, new(RefundServiceTestSuite))
}
