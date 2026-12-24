package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

type ToolRunTestSuite struct {
	suite.Suite
	ctx      context.Context
	executor *MockExecutor
	mu       sync.Mutex
	payouts  int
	provider *httptest.Server
	run      ToolRunFunc
}

func (suite *ToolRunTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.executor = &MockExecutor{}
	suite.payouts = 0
	suite.provider = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		suite.mu.Lock()
		suite.payouts++
		suite.mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"success":true,"data":{"payout_id":"po-1"}}`))
	}))
	suite.run = NewToolRun(suite.executor, NewPayoutClient(suite.provider.URL, time.Second))
}

func (suite *ToolRunTestSuite) TearDownTest() {
	suite.provider.Close()
}

func (suite *ToolRunTestSuite) request(tool string) contracts.ExecRequest {
	return contracts.ExecRequest{AgentID: "tools-fixture-validator", WorkflowID: "refund-user-a-order-601", Tool: tool,
		Args: map[string]interface{}{"user_id": "user-a"}, IdempotencyKey: "refund-user-a-order-601",
		Credentials: map[string]string{}}
}

func (suite *ToolRunTestSuite) runWith(result contracts.ExecResult, err error) (contracts.ToolResult, error) {
	req := suite.request(ToolJQ)
	suite.executor.On("Run", mock.Anything, req).Return(result, err).Once()
	return suite.run(suite.ctx, "user-a", req)
}

func (suite *ToolRunTestSuite) TestExecResultMapsToToolResultFields() {
	for _, code := range contracts.ExecErrorCodes {
		suite.SetupTest()
		got, err := suite.runWith(contracts.ExecResult{OK: false, Error: code, ExitCode: 2, Stdout: "partial\n",
			Stderr: "why\n"}, nil)

		suite.Require().NoError(err, code)
		suite.Equal(contracts.ToolResult{OK: false, Error: code, Fields: map[string]interface{}{
			"exit_code": 2, "stdout": "partial\n", "stderr": "why\n"}}, got, code)
		suite.TearDownTest()
	}
	suite.SetupTest()
}

func (suite *ToolRunTestSuite) TestUnknownErrorCodeBecomesExecFailed() {
	for _, code := range []string{"exec_failed", "boom", "Timeout", " timeout", "timeout\n", "payment_method_inactive",
		"canary-mockprovider-key-0001", ""} {
		suite.SetupTest()
		got, err := suite.runWith(contracts.ExecResult{OK: false, Error: code, ExitCode: -1, Stderr: "x"}, nil)

		suite.Require().NoError(err, code)
		suite.False(got.OK, code)
		suite.Equal(contracts.ExecErrorExecFailed, got.Error, "%q", code)
		suite.Equal(map[string]interface{}{"exit_code": -1, "stdout": "", "stderr": "x"}, got.Fields, code)
		suite.TearDownTest()
	}
	suite.SetupTest()
}

func (suite *ToolRunTestSuite) TestOkResultCarriesNoError() {
	for _, code := range []string{"", "timeout", "boom"} {
		suite.SetupTest()
		got, err := suite.runWith(contracts.ExecResult{OK: true, Error: code, ExitCode: 0, Stdout: "[\"pm-a-card\"]\n"}, nil)

		suite.Require().NoError(err, code)
		suite.Equal(contracts.ToolResult{OK: true, Fields: map[string]interface{}{
			"exit_code": 0, "stdout": "[\"pm-a-card\"]\n", "stderr": ""}}, got, code)
		raw, err := got.MarshalJSON()
		suite.Require().NoError(err)
		suite.NotContains(string(raw), `"error"`, code)
		suite.TearDownTest()
	}
	suite.SetupTest()
}

func (suite *ToolRunTestSuite) TestPayoutNeverReachesTheExecutor() {
	req := suite.request(ToolPayout)
	req.Args["order_id"] = "order-601"
	req.Args["payment_method_id"] = "pm-a-card"
	req.Credentials[HeaderAPIKey] = "canary-mockprovider-key-0001"

	got, err := suite.run(suite.ctx, "user-a", req)

	suite.Require().NoError(err)
	suite.Equal(contracts.ToolResult{OK: true, Fields: map[string]interface{}{"payout_id": "po-1"}}, got)
	suite.mu.Lock()
	suite.Equal(1, suite.payouts)
	suite.mu.Unlock()
	suite.executor.AssertNotCalled(suite.T(), "Run", mock.Anything, mock.Anything)
}

func (suite *ToolRunTestSuite) TestUpstreamErrorPassesThroughAsA503() {
	upstream := fmt.Errorf("%w: executor exec-cli answered 500", errs.ErrUpstreamUnavailable)

	_, err := suite.runWith(contracts.ExecResult{}, upstream)

	suite.Equal(upstream, err)
	status, _, known := errs.Classify(err)
	suite.True(known)
	suite.Equal(contracts.ErrorUpstreamUnavailable, status)
}

func (suite *ToolRunTestSuite) TestExecutorFaultStaysAFaultNotA503() {
	fault := errors.New("gateway: tool jq has no executor in the policy")

	_, err := suite.runWith(contracts.ExecResult{}, fault)

	suite.Equal(fault, err)
	suite.False(errors.Is(err, errs.ErrUpstreamUnavailable))
	_, _, known := errs.Classify(err)
	suite.False(known, "a fault answers the 500 envelope")
}

func (suite *ToolRunTestSuite) TestNilExecutorAnswers503() {
	run := NewToolRun(nil, nil)

	_, err := run(suite.ctx, "user-a", suite.request(ToolPython))

	suite.True(errors.Is(err, errs.ErrUpstreamUnavailable))
}

func TestToolRunTestSuite(t *testing.T) {
	suite.Run(t, new(ToolRunTestSuite))
}
