package agent

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

type GatewayClientTestSuite struct {
	suite.Suite
	gateway   *fakeGateway
	server    *httptest.Server
	tokenFile string
	client    *GatewayClient
}

func (suite *GatewayClientTestSuite) SetupTest() {
	suite.gateway = newFakeGateway()
	suite.server = httptest.NewServer(suite.gateway)
	suite.tokenFile = filepath.Join(suite.T().TempDir(), "token")
	suite.Require().NoError(os.WriteFile(suite.tokenFile, []byte(testToken+"\n"), 0o600))
	suite.client = newGatewayClient(suite.server.URL, suite.tokenFile, 0)
}

func (suite *GatewayClientTestSuite) TearDownTest() {
	suite.server.Close()
}

func (suite *GatewayClientTestSuite) TestEveryCallSendsTheProjectedTokenAsBearer() {
	suite.gateway.modelAnswers = []answer{modelTurn("hi")}
	suite.gateway.spawnAnswer = okData(contracts.SpawnResponse{AgentID: "a"})
	suite.gateway.toolAnswers["python"] = toolOK(nil)
	ctx := context.Background()

	_, err := suite.client.SelfState(ctx)
	suite.Require().NoError(err)
	_, err = suite.client.CompleteModel(ctx, contracts.ModelCompleteRequest{})
	suite.Require().NoError(err)
	_, err = suite.client.CallTool(ctx, "python", contracts.ToolCallRequest{})
	suite.Require().NoError(err)
	_, err = suite.client.Spawn(ctx, contracts.SpawnRequest{Role: "validator"})
	suite.Require().NoError(err)
	suite.Require().NoError(suite.client.RecordStep(ctx, contracts.RecordStepRequest{Step: 1}))

	suite.Equal([]string{
		"GET /v1/agents/self/state", "POST /v1/model/complete", "POST /v1/tools/python/call",
		"POST /v1/agents/spawn", "POST /v1/agents/self/steps",
	}, suite.gateway.paths)
	for _, header := range suite.gateway.authz {
		suite.Equal("Bearer "+testToken, header)
	}
	suite.Len(suite.gateway.authz, 5)
}

func (suite *GatewayClientTestSuite) TestTokenFileIsReadOnEveryCall() {
	_, err := suite.client.SelfState(context.Background())
	suite.Require().NoError(err)
	suite.Require().NoError(os.WriteFile(suite.tokenFile, []byte("rotated-agent-token-0002"), 0o600))
	_, err = suite.client.SelfState(context.Background())
	suite.Require().NoError(err)
	suite.Require().NoError(os.Remove(suite.tokenFile))

	_, err = suite.client.SelfState(context.Background())

	suite.ErrorIs(err, errs.ErrUnauthenticated)
	suite.Equal([]string{"Bearer " + testToken, "Bearer rotated-agent-token-0002"}, suite.gateway.authz)
	suite.NotContains(err.Error(), testToken)
}

func (suite *GatewayClientTestSuite) TestGetIsRetriedOnReset() {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	var mu sync.Mutex
	accepted := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			accepted++
			mu.Unlock()
			// Read the request, then reset the connection without an answer.
			_, _ = conn.Read(make([]byte, 4096))
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetLinger(0)
			}
			_ = conn.Close()
		}
	}()
	client := newGatewayClient("http://"+listener.Addr().String(), suite.tokenFile, 0)

	_, err = client.SelfState(context.Background())
	_ = listener.Close()
	<-done

	suite.ErrorIs(err, errs.ErrUpstreamUnavailable)
	suite.NotContains(err.Error(), testToken)
	mu.Lock()
	defer mu.Unlock()
	suite.Equal(1+transportRetries, accepted)
	suite.Equal(5, transportRetries)
}

func (suite *GatewayClientTestSuite) TestPostIsNotRetriedAfterTheRequestWasSent() {
	var mu sync.Mutex
	received := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received++
		mu.Unlock()
		_, _ = io.ReadAll(r.Body)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	defer server.Close()
	client := newGatewayClient(server.URL, suite.tokenFile, 0)

	_, spawnErr := client.Spawn(context.Background(), contracts.SpawnRequest{Role: "validator"})
	_, toolErr := client.CallTool(context.Background(), "payout", contracts.ToolCallRequest{})

	suite.ErrorIs(spawnErr, errs.ErrUpstreamUnavailable)
	suite.ErrorIs(toolErr, errs.ErrUpstreamUnavailable)
	suite.NotContains(spawnErr.Error(), testToken)
	mu.Lock()
	defer mu.Unlock()
	suite.Equal(2, received, "each POST reached the gateway exactly once")
}

func (suite *GatewayClientTestSuite) TestConnectRefusedIsRetried() {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	suite.Require().NoError(err)
	address := listener.Addr().String()
	suite.Require().NoError(listener.Close())
	client := newGatewayClient("http://"+address, suite.tokenFile, 0)
	counter := &countingTransport{next: http.DefaultTransport}
	client.spawnClient.Transport = counter

	_, err = client.Spawn(context.Background(), contracts.SpawnRequest{Role: "validator"})

	suite.ErrorIs(err, errs.ErrUpstreamUnavailable)
	suite.Equal(1+transportRetries, counter.count())
}

func (suite *GatewayClientTestSuite) TestStatusErrorsAreNotRetried() {
	cases := []struct {
		reply  answer
		target error
	}{
		{errorAnswer(http.StatusServiceUnavailable), errs.ErrUpstreamUnavailable},
		{errorAnswer(http.StatusInternalServerError), errs.ErrUpstreamUnavailable},
		{answer{status: http.StatusUnauthorized, body: `{"success":false,"reason":"unauthenticated"}`}, errs.ErrUnauthenticated},
		{errorAnswer(http.StatusBadRequest), errs.ErrInvalidRequest},
		{denyAnswer(http.StatusForbidden, contracts.ReasonCrossUser), errs.ErrCrossUser},
		{denyAnswer(http.StatusTooManyRequests, contracts.ReasonBudgetExhausted), errs.ErrBudgetExhausted},
	}
	for _, tc := range cases {
		suite.gateway.modelRequests = nil
		suite.gateway.modelAnswers = []answer{tc.reply, modelTurn("never served")}

		_, err := suite.client.CompleteModel(context.Background(), contracts.ModelCompleteRequest{})

		suite.True(errors.Is(err, tc.target), "status %d: %v", tc.reply.status, err)
		suite.Len(suite.gateway.modelRequests, 1, "status %d", tc.reply.status)
	}
	deny, ok := asDeny(func() error {
		suite.gateway.modelAnswers = []answer{denyAnswer(http.StatusForbidden, contracts.ReasonGrantExpired)}
		_, err := suite.client.CompleteModel(context.Background(), contracts.ModelCompleteRequest{})
		return err
	}())
	suite.True(ok)
	suite.Equal(contracts.ReasonGrantExpired, deny.Reason)
}

// countingTransport counts the round trips it passes on, so a test can count attempts that never
// reach a server.
type countingTransport struct {
	mu    sync.Mutex
	calls int
	next  http.RoundTripper
}

func (t *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	t.calls++
	t.mu.Unlock()
	return t.next.RoundTrip(req)
}

func (t *countingTransport) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.calls
}

func TestGatewayClientTestSuite(t *testing.T) {
	suite.Run(t, new(GatewayClientTestSuite))
}
