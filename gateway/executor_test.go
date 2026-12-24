package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

const execCanary = "canary-mockprovider-key-exec-7c1d"

// execBodyCanary is a value that only the stub's response body carries.
const execBodyCanary = "canary-exec-body-55e0"

// execCall is what one stub executor saw on one request.
type execCall struct {
	method string
	path   string
	header http.Header
	raw    string
}

// stubExecutor is one httptest execd. Its answer can be changed per test, and a blocking stub waits
// for the request context, so a client timeout ends it.
type stubExecutor struct {
	mu       sync.Mutex
	calls    []execCall
	status   int
	answer   string
	block    bool
	location string
	server   *httptest.Server
}

func newStubExecutor() *stubExecutor {
	stub := &stubExecutor{status: http.StatusOK,
		answer: `{"success":true,"data":{"ok":true,"exit_code":0,"stdout":"out\n","stderr":""}}`}
	stub.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		stub.mu.Lock()
		stub.calls = append(stub.calls, execCall{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), raw: string(raw)})
		status, answer, block, location := stub.status, stub.answer, stub.block, stub.location
		stub.mu.Unlock()
		if block {
			<-r.Context().Done()
			return
		}
		if location != "" {
			rw.Header().Set("Location", location)
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(answer))
	}))
	return stub
}

func (stub *stubExecutor) set(status int, answer string) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.status, stub.answer = status, answer
}

func (stub *stubExecutor) blockUntilCancelled() {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.block = true
}

func (stub *stubExecutor) redirectTo(location string, status int) {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	stub.location, stub.status, stub.answer = location, status, ""
}

func (stub *stubExecutor) snapshot() []execCall {
	stub.mu.Lock()
	defer stub.mu.Unlock()
	return append([]execCall(nil), stub.calls...)
}

type ExecutorClientTestSuite struct {
	suite.Suite
	ctx       context.Context
	stubs     map[string]*stubExecutor
	redirect  *stubExecutor
	routes    map[string]string
	client    *ExecutorClient
	injector  *Injector
	store     *MockSecretStore
	timeout   time.Duration
	execNames []string
}

// SetupTest starts one stub per executor and builds the client over the real policy's routing table.
func (suite *ExecutorClientTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.execNames = []string{ExecutorScripts, ExecutorCLI, ExecutorEgress}
	suite.stubs = map[string]*stubExecutor{}
	urls := map[string]string{}
	for _, name := range suite.execNames {
		suite.stubs[name] = newStubExecutor()
		urls[name] = suite.stubs[name].server.URL + "/"
	}
	suite.redirect = newStubExecutor()
	policy, err := LoadPolicy(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	suite.routes = NewPolicies(policy, time.Now).ToolExecutors()
	suite.timeout = 300 * time.Millisecond
	suite.client, err = NewExecutorClient(urls, suite.routes, suite.timeout)
	suite.Require().NoError(err)
	suite.store = &MockSecretStore{}
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return(execCanary, nil)
	suite.injector = NewInjector(suite.store)
}

func (suite *ExecutorClientTestSuite) TearDownTest() {
	for _, stub := range suite.stubs {
		stub.server.Close()
	}
	suite.redirect.server.Close()
}

// request builds an injected ExecRequest for a tool, as CallTool hands it to the executor.
func (suite *ExecutorClientTestSuite) request(tool string, args map[string]interface{}) contracts.ExecRequest {
	req, err := suite.injector.Inject(contracts.ExecRequest{
		AgentID:        "tools-fixture-resolution",
		WorkflowID:     "refund-user-a-order-601",
		Tool:           tool,
		Args:           args,
		IdempotencyKey: "refund-user-a-order-601",
	})
	suite.Require().NoError(err)
	return req
}

func (suite *ExecutorClientTestSuite) curlRequest() contracts.ExecRequest {
	return suite.request(ToolCurl, map[string]interface{}{"method": "GET", "path": "/users/user-a/payment-methods",
		"user_id": "user-a"})
}

// failureModes are every way a run can fail upstream, each set on the exec-egress stub.
func (suite *ExecutorClientTestSuite) failureModes() map[string]func() {
	egress := suite.stubs[ExecutorEgress]
	return map[string]func(){
		"status 500": func() {
			egress.set(http.StatusInternalServerError, `{"success":false,"error":{"message":"`+execBodyCanary+`"}}`)
		},
		"status 400": func() {
			egress.set(http.StatusBadRequest, `{"success":false,"error":{"message":"`+execBodyCanary+`"}}`)
		},
		"status 502":    func() { egress.set(http.StatusBadGateway, execBodyCanary) },
		"redirect":      func() { egress.redirectTo(suite.redirect.server.URL+"/v1/run", http.StatusFound) },
		"bad json":      func() { egress.set(http.StatusOK, `{"success":true,"data":`+execBodyCanary) },
		"success false": func() { egress.set(http.StatusOK, `{"success":false,"data":{"stdout":"`+execBodyCanary+`"}}`) },
		"no data":       func() { egress.set(http.StatusOK, `{"success":true,"note":"`+execBodyCanary+`"}`) },
		"over the limit": func() {
			egress.set(http.StatusOK, `{"success":true,"data":{"ok":true,"stdout":"`+
				strings.Repeat("x", execResponseLimit)+execBodyCanary+`"}}`)
		},
		"unreachable": func() { egress.server.Close() },
		"timeout":     func() { egress.blockUntilCancelled() },
	}
}

func (suite *ExecutorClientTestSuite) TestRunPostsToTheToolsExecutor() {
	for tool, want := range map[string]string{ToolPython: ExecutorScripts, ToolJQ: ExecutorCLI, ToolPandoc: ExecutorCLI,
		ToolCurl: ExecutorEgress} {
		before := map[string]int{}
		for _, name := range suite.execNames {
			before[name] = len(suite.stubs[name].snapshot())
		}

		_, err := suite.client.Run(suite.ctx, suite.request(tool, map[string]interface{}{"user_id": "user-a"}))
		suite.Require().NoError(err, tool)

		for _, name := range suite.execNames {
			calls := suite.stubs[name].snapshot()
			if name != want {
				suite.Len(calls, before[name], "%s must not reach %s", tool, name)
				continue
			}
			suite.Require().Len(calls, before[name]+1, "%s must reach %s", tool, name)
			call := calls[len(calls)-1]
			suite.Equal(http.MethodPost, call.method)
			suite.Equal("/v1/run", call.path)
			suite.Equal("application/json", call.header.Get("Content-Type"))
			decoder := json.NewDecoder(strings.NewReader(call.raw))
			decoder.DisallowUnknownFields()
			var wire struct {
				AgentID        string                 `json:"agent_id"`
				WorkflowID     string                 `json:"workflow_id"`
				Tool           string                 `json:"tool"`
				Args           map[string]interface{} `json:"args"`
				IdempotencyKey string                 `json:"idempotency_key"`
			}
			suite.Require().NoError(decoder.Decode(&wire), tool)
			suite.Equal("tools-fixture-resolution", wire.AgentID)
			suite.Equal("refund-user-a-order-601", wire.WorkflowID)
			suite.Equal(tool, wire.Tool)
			suite.Equal(map[string]interface{}{"user_id": "user-a"}, wire.Args)
			suite.Equal("refund-user-a-order-601", wire.IdempotencyKey)
		}
	}
}

func (suite *ExecutorClientTestSuite) TestRunSendsAnEmptyArgsObjectForNilArgs() {
	_, err := suite.client.Run(suite.ctx, suite.request(ToolJQ, nil))
	suite.Require().NoError(err)

	calls := suite.stubs[ExecutorCLI].snapshot()
	suite.Require().Len(calls, 1)
	suite.Contains(calls[0].raw, `"args":{}`)
	suite.NotContains(calls[0].raw, "null")
}

func (suite *ExecutorClientTestSuite) TestCredentialsTravelAsHeadersNeverInTheBody() {
	req := suite.curlRequest()
	suite.Require().Equal(map[string]string{HeaderAPIKey: execCanary}, req.Credentials)

	_, err := suite.client.Run(suite.ctx, req)
	suite.Require().NoError(err)

	calls := suite.stubs[ExecutorEgress].snapshot()
	suite.Require().Len(calls, 1)
	suite.Equal([]string{execCanary}, calls[0].header.Values(HeaderAPIKey))
	suite.NotContains(calls[0].raw, execCanary)
	suite.NotContains(calls[0].raw, "credentials")
	suite.NotContains(calls[0].raw, HeaderAPIKey)
}

func (suite *ExecutorClientTestSuite) TestToolWithoutCredentialSendsNoKeyHeader() {
	for _, tool := range []string{ToolPython, ToolJQ, ToolPandoc} {
		req := suite.request(tool, map[string]interface{}{})
		suite.Require().Empty(req.Credentials, tool)

		_, err := suite.client.Run(suite.ctx, req)
		suite.Require().NoError(err, tool)
	}

	for _, name := range []string{ExecutorScripts, ExecutorCLI} {
		for _, call := range suite.stubs[name].snapshot() {
			suite.Empty(call.header.Values(HeaderAPIKey), name)
			suite.NotContains(call.raw, execCanary, name)
		}
	}
	suite.store.AssertNotCalled(suite.T(), "Get", contracts.SecretMockProviderAPIKey)
}

func (suite *ExecutorClientTestSuite) TestSuccessEnvelopeReturnsExecResult() {
	suite.stubs[ExecutorScripts].set(http.StatusOK, `{"success":true,"data":{"ok":true,"exit_code":0,`+
		`"stdout":"{\"found\":true,\"order_id\":\"order-1\"}\n","stderr":"note\n"}}`)

	result, err := suite.client.Run(suite.ctx, suite.request(ToolPython, map[string]interface{}{"script": "order_lookup"}))

	suite.Require().NoError(err)
	suite.Equal(contracts.ExecResult{OK: true, ExitCode: 0, Stdout: "{\"found\":true,\"order_id\":\"order-1\"}\n",
		Stderr: "note\n"}, result)
}

func (suite *ExecutorClientTestSuite) TestFailedRunIsAResultNotAnError() {
	for _, code := range contracts.ExecErrorCodes {
		suite.stubs[ExecutorCLI].set(http.StatusOK, `{"success":true,"data":{"ok":false,"error":"`+code+
			`","exit_code":-1,"stdout":"","stderr":"why\n"}}`)

		result, err := suite.client.Run(suite.ctx, suite.request(ToolJQ, map[string]interface{}{}))

		suite.Require().NoError(err, code)
		suite.Equal(contracts.ExecResult{OK: false, Error: code, ExitCode: -1, Stderr: "why\n"}, result, code)
	}
}

func (suite *ExecutorClientTestSuite) TestNonSuccessStatusWrapsErrUpstreamUnavailable() {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusMethodNotAllowed,
		http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable} {
		suite.stubs[ExecutorEgress].set(status, `{"success":false,"error":{"message":"boom"}}`)

		_, err := suite.client.Run(suite.ctx, suite.curlRequest())

		suite.Require().Error(err)
		suite.True(errors.Is(err, errs.ErrUpstreamUnavailable), "%d", status)
		suite.Equal("upstream unavailable: executor exec-egress answered "+strconv.Itoa(status), err.Error())
	}
}

func (suite *ExecutorClientTestSuite) TestRedirectIsNotFollowed() {
	suite.stubs[ExecutorEgress].redirectTo(suite.redirect.server.URL+"/v1/run", http.StatusTemporaryRedirect)

	_, err := suite.client.Run(suite.ctx, suite.curlRequest())

	suite.True(errors.Is(err, errs.ErrUpstreamUnavailable))
	suite.Equal("upstream unavailable: executor exec-egress answered 307", err.Error())
	suite.Empty(suite.redirect.snapshot(), "the key must never reach the redirect target")
}

func (suite *ExecutorClientTestSuite) TestUnreachableExecutorWrapsErrUpstreamUnavailable() {
	suite.stubs[ExecutorCLI].server.Close()

	_, err := suite.client.Run(suite.ctx, suite.request(ToolPandoc, map[string]interface{}{}))

	suite.True(errors.Is(err, errs.ErrUpstreamUnavailable))
	suite.Equal("upstream unavailable: executor exec-cli unreachable", err.Error())
}

func (suite *ExecutorClientTestSuite) TestClientTimeoutWrapsErrUpstreamUnavailable() {
	suite.stubs[ExecutorScripts].blockUntilCancelled()
	start := time.Now()

	_, err := suite.client.Run(suite.ctx, suite.request(ToolPython, map[string]interface{}{}))

	suite.True(errors.Is(err, errs.ErrUpstreamUnavailable))
	suite.Equal("upstream unavailable: executor exec-scripts unreachable", err.Error())
	suite.Less(time.Since(start), 10*suite.timeout)
}

func (suite *ExecutorClientTestSuite) TestOverLimitOrUndecodableAnswerWrapsErrUpstreamUnavailable() {
	for _, answer := range []string{`not json`, `{"success":false,"data":{"ok":true}}`, `{"success":true}`,
		`{"success":true,"data":{"ok":true,"stdout":"` + strings.Repeat("x", execResponseLimit) + `"}}`} {
		suite.stubs[ExecutorEgress].set(http.StatusOK, answer)

		_, err := suite.client.Run(suite.ctx, suite.curlRequest())

		suite.True(errors.Is(err, errs.ErrUpstreamUnavailable), answer[:min(len(answer), 40)])
	}
}

func (suite *ExecutorClientTestSuite) TestAnswerJustUnderTheLimitIsAResult() {
	stdout := strings.Repeat("x", 2*65536)
	suite.stubs[ExecutorCLI].set(http.StatusOK, `{"success":true,"data":{"ok":false,"error":"output_limit",`+
		`"exit_code":-1,"stdout":"`+stdout+`","stderr":""}}`)

	result, err := suite.client.Run(suite.ctx, suite.request(ToolJQ, map[string]interface{}{}))

	suite.Require().NoError(err)
	suite.Equal(contracts.ExecErrorOutputLimit, result.Error)
	suite.Equal(stdout, result.Stdout)
}

func (suite *ExecutorClientTestSuite) TestGatewayToolIsAFault() {
	for _, tool := range []string{ToolPayout, "no-such-tool"} {
		_, err := suite.client.Run(suite.ctx, suite.request(tool, map[string]interface{}{}))

		suite.Require().Error(err, tool)
		suite.False(errors.Is(err, errs.ErrUpstreamUnavailable), tool)
		_, _, known := errs.Classify(err)
		suite.False(known, "%s must be a plain fault, a 500", tool)
	}
	for _, name := range suite.execNames {
		suite.Empty(suite.stubs[name].snapshot(), name)
	}
}

func (suite *ExecutorClientTestSuite) TestErrorTextNeverHoldsKeyOrBody() {
	for name := range suite.failureModes() {
		suite.TearDownTest()
		suite.SetupTest()
		suite.failureModes()[name]()

		_, err := suite.client.Run(suite.ctx, suite.curlRequest())

		suite.Require().Error(err, name)
		suite.True(errors.Is(err, errs.ErrUpstreamUnavailable), name)
		suite.NotContains(err.Error(), execCanary, name)
		suite.NotContains(err.Error(), execBodyCanary, name)
		suite.NotContains(err.Error(), "user-a", name)
		suite.NotContains(err.Error(), "127.0.0.1", name)
		suite.True(strings.HasPrefix(err.Error(), "upstream unavailable: executor exec-egress "), "%s: %s", name, err)
	}
}

func (suite *ExecutorClientTestSuite) TestMissingOrBadExecutorURLIsAnError() {
	good := map[string]string{ExecutorScripts: "http://exec-scripts:8080", ExecutorCLI: "http://exec-cli:8080",
		ExecutorEgress: "https://exec-egress:8080"}
	_, err := NewExecutorClient(good, suite.routes, time.Second)
	suite.Require().NoError(err)

	for _, bad := range []string{"", "  ", "exec-cli:8080", "ftp://exec-cli", "http://", "http://%zz"} {
		urls := map[string]string{ExecutorScripts: good[ExecutorScripts], ExecutorCLI: bad, ExecutorEgress: good[ExecutorEgress]}

		_, err := NewExecutorClient(urls, suite.routes, time.Second)

		suite.Require().Error(err, bad)
		suite.Contains(err.Error(), "gateway: executor exec-cli for tool ", bad)
	}
	_, err = NewExecutorClient(good, map[string]string{"python": "exec-typo"}, time.Second)
	suite.Equal("gateway: executor exec-typo for tool python has no http URL", err.Error())
	_, err = NewExecutorClient(good, suite.routes, 0)
	suite.Error(err)
}

func (suite *ExecutorClientTestSuite) TestToolExecutorsIsTheGatewayPolicyTableAndACopy() {
	suite.Equal(map[string]string{ToolPython: ExecutorScripts, ToolJQ: ExecutorCLI, ToolPandoc: ExecutorCLI,
		ToolCurl: ExecutorEgress, ToolPayout: ExecutorGateway, ToolBash: ExecutorCLI, ToolNode: ExecutorScripts}, suite.routes)

	suite.routes[ToolPython] = ExecutorEgress
	policy, err := LoadPolicy(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	policies := NewPolicies(policy, time.Now)
	copied := policies.ToolExecutors()
	copied[ToolPython] = ExecutorEgress
	suite.Equal(ExecutorScripts, policies.ToolExecutors()[ToolPython])
}

func TestExecutorClientTestSuite(t *testing.T) {
	suite.Run(t, new(ExecutorClientTestSuite))
}
