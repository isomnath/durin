package modelrouter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/obs"
)

type RouterTestSuite struct {
	suite.Suite
	logs      *bytes.Buffer
	metrics   *obs.Metrics
	primary   *MockModelProvider
	secondary *MockModelProvider
	router    *Router
	ctx       context.Context
	req       contracts.ModelRequest
}

func (suite *RouterTestSuite) SetupTest() {
	suite.logs = setupTestLog(suite.T())
	suite.metrics = obs.NewMetrics()
	suite.ctx = context.Background()
	suite.primary = &MockModelProvider{}
	suite.primary.On("Name").Return("primary").Maybe()
	suite.secondary = &MockModelProvider{}
	suite.secondary.On("Name").Return("secondary").Maybe()
	suite.router = NewRouter(suite.primary, suite.secondary, suite.metrics,
		WithAttemptTimeout(time.Second))
	suite.req = contracts.ModelRequest{
		AgentID:   "agent-r1",
		Role:      "coordinator",
		Tier:      contracts.TierLarge,
		MaxTokens: 1024,
		Messages:  []contracts.Message{{Role: contracts.MessageRoleUser, Content: "go"}},
		Tools:     []contracts.ToolSpec{},
	}
}

func served(provider, model string, tokensIn, tokensOut int) contracts.ModelResponse {
	return contracts.ModelResponse{
		Provider:  provider,
		Model:     model,
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: "reply from " + provider},
		ToolCalls: []contracts.ToolCall{},
		Usage:     contracts.Usage{TokensIn: tokensIn, TokensOut: tokensOut, CostUSD: 0.25},
	}
}

func (suite *RouterTestSuite) warnLines() []map[string]interface{} {
	var lines []map[string]interface{}
	for _, raw := range strings.Split(strings.TrimSpace(suite.logs.String()), "\n") {
		if raw == "" {
			continue
		}
		line := map[string]interface{}{}
		suite.Require().NoError(json.Unmarshal([]byte(raw), &line))
		if line["level"] == "warning" {
			lines = append(lines, line)
		}
	}
	return lines
}

func (suite *RouterTestSuite) TestRoutesToFirstProviderWhenHealthy() {
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("primary", "m-large", 10, 20), nil).Once()

	resp, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal("primary", resp.Provider)
	suite.primary.AssertExpectations(suite.T())
	suite.secondary.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
	suite.Empty(suite.warnLines())
}

func (suite *RouterTestSuite) TestPassesTierAndMaxTokensUnchanged() {
	suite.req.Tier = contracts.TierSmall
	suite.req.MaxTokens = 37
	suite.primary.On("Complete", mock.Anything, mock.Anything).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, mock.Anything).Return(served("secondary", "m", 1, 1), nil).Once()

	_, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	for _, provider := range []*MockModelProvider{suite.primary, suite.secondary} {
		var got contracts.ModelRequest
		for _, call := range provider.Calls {
			if call.Method == "Complete" {
				got = call.Arguments.Get(1).(contracts.ModelRequest)
			}
		}
		suite.Equal(suite.req, got)
		suite.Equal(contracts.TierSmall, got.Tier)
		suite.Equal(37, got.MaxTokens)
	}
}

func (suite *RouterTestSuite) TestFallsBackOnRateLimit() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary answered HTTP 429", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "m-fb", 5, 6), nil).Once()

	resp, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal("secondary", resp.Provider)
	suite.primary.AssertExpectations(suite.T())
	suite.secondary.AssertExpectations(suite.T())
}

func (suite *RouterTestSuite) TestServedTurnRecordsTokensDurationAndTheFailedAttempt() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary answered HTTP 429", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "m-fb", 5, 6), nil).Once()

	_, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	families, gatherErr := suite.metrics.Registry().Gather()
	suite.Require().NoError(gatherErr)
	seen := map[string]float64{}
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			labels := ""
			for _, pair := range metric.GetLabel() {
				labels += pair.GetName() + "=" + pair.GetValue() + ","
			}
			switch family.GetName() {
			case obs.ModelInputTokensTotal, obs.ModelOutputTokensTotal, obs.ModelProviderFailuresTotal:
				seen[family.GetName()+"{"+labels+"}"] = metric.GetCounter().GetValue()
			case obs.ModelCallDurationSeconds:
				seen[family.GetName()+"{"+labels+"}"] = float64(metric.GetHistogram().GetSampleCount())
			}
		}
	}
	suite.Equal(map[string]float64{
		obs.ModelInputTokensTotal + "{model=m-fb,provider=secondary,}":                      5,
		obs.ModelOutputTokensTotal + "{model=m-fb,provider=secondary,}":                     6,
		obs.ModelCallDurationSeconds + "{model=m-fb,provider=secondary,}":                   1,
		obs.ModelProviderFailuresTotal + "{kind=" + kindRateLimited + ",provider=primary,}": 1,
	}, seen)
}

func (suite *RouterTestSuite) TestFallsBackOnOutage() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary answered HTTP 401", errs.ErrProviderUnavailable)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "m-fb", 5, 6), nil).Once()

	resp, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal("secondary", resp.Provider)

	plain := &MockModelProvider{}
	plain.On("Name").Return("plain").Maybe()
	plain.On("Complete", mock.Anything, mock.Anything).Return(contracts.ModelResponse{}, errors.New("unknown tier")).Once()
	never := &MockModelProvider{}
	never.On("Name").Return("never").Maybe()
	_, err = NewRouter(plain, never, suite.metrics).Complete(suite.ctx, suite.req)
	suite.EqualError(err, "unknown tier", "an error outside the two sentinels is not a failover")
	never.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
}

func (suite *RouterTestSuite) TestReturnsAllProvidersFailedWhenBothProvidersFail() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary body-text", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: secondary body-text", errs.ErrProviderUnavailable)).Once()

	resp, err := suite.router.Complete(suite.ctx, suite.req)

	suite.ErrorIs(err, errs.ErrAllProvidersFailed)
	suite.NotErrorIs(err, errs.ErrRateLimited)
	suite.NotErrorIs(err, errs.ErrProviderUnavailable)
	suite.EqualError(err, "all model providers failed: tried primary,secondary")
	suite.Equal(contracts.ModelResponse{}, resp)
	status, _, ok := errs.Classify(err)
	suite.True(ok)
	suite.Equal(contracts.ErrorUpstreamUnavailable, status)
}

func (suite *RouterTestSuite) TestDoesNotTryNextProviderAfterContextCancelled() {
	ctx, cancel := context.WithCancel(suite.ctx)
	suite.primary.On("Complete", mock.Anything, suite.req).
		Run(func(mock.Arguments) { cancel() }).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary timed out", errs.ErrProviderUnavailable)).Once()

	_, err := suite.router.Complete(ctx, suite.req)

	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	suite.ErrorIs(err, context.Canceled)
	suite.NotErrorIs(err, errs.ErrAllProvidersFailed)
	suite.secondary.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)

	_, err = suite.router.Complete(ctx, suite.req)
	suite.ErrorIs(err, context.Canceled)
	suite.primary.AssertNumberOfCalls(suite.T(), "Complete", 1)
}

func (suite *RouterTestSuite) TestCancelDuringLastProviderReturnsCancelNotAllProvidersFailed() {
	ctx, cancel := context.WithCancel(suite.ctx)
	defer cancel()
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary answered HTTP 503", errs.ErrProviderUnavailable)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).
		Run(func(mock.Arguments) { cancel() }).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: secondary timed out", errs.ErrProviderUnavailable)).Once()

	_, err := suite.router.Complete(ctx, suite.req)

	suite.ErrorIs(err, context.Canceled)
	suite.ErrorIs(err, errs.ErrProviderUnavailable)
	suite.NotErrorIs(err, errs.ErrAllProvidersFailed)
	lines := suite.warnLines()
	suite.Require().Len(lines, 1, "the cancelled attempt is not logged as a provider failure")
	suite.Equal("model provider failed: provider=primary kind=unavailable", lines[0]["msg"])
}

func (suite *RouterTestSuite) TestFailedAttemptWarnLineCarriesWorkflowUserAndTenant() {
	req := suite.req
	req.WorkflowID = "refund-user-a-order-1"
	req.UserID = "user-a"
	req.Tenant = "acme"
	suite.primary.On("Complete", mock.Anything, req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary answered HTTP 429", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, req).Return(served("secondary", "m-small", 1, 2), nil).Once()

	_, err := suite.router.Complete(suite.ctx, req)

	suite.Require().NoError(err)
	lines := suite.warnLines()
	suite.Require().Len(lines, 1)
	suite.Equal("model provider failed: provider=primary kind=rate_limited", lines[0]["msg"])
	suite.Equal("modelrouter", lines[0]["context"])
	suite.Equal("agent-r1", lines[0]["agent_id"])
	suite.Equal("refund-user-a-order-1", lines[0]["workflow_id"])
	suite.Equal("user-a", lines[0]["user"])
	suite.Equal("acme", lines[0]["tenant"])
}

func (suite *RouterTestSuite) TestEachAttemptHasItsOwnTimeout() {
	timeout := 300 * time.Millisecond
	router := NewRouter(suite.primary, suite.secondary, suite.metrics, WithAttemptTimeout(timeout))
	var primaryWait, secondaryLeft time.Duration
	var primaryCtx context.Context
	// start is taken before the router derives the attempt context, so the wait to its deadline is at
	// least the timeout. Taking it inside the provider would start the clock after the deadline was set.
	start := time.Now()
	suite.primary.On("Complete", mock.Anything, suite.req).Run(func(args mock.Arguments) {
		primaryCtx = args.Get(0).(context.Context)
		<-primaryCtx.Done()
		primaryWait = time.Since(start)
	}).Return(contracts.ModelResponse{}, fmt.Errorf("%w: primary timed out", errs.ErrProviderUnavailable)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Run(func(args mock.Arguments) {
		ctx := args.Get(0).(context.Context)
		deadline, ok := ctx.Deadline()
		suite.True(ok)
		suite.NoError(ctx.Err())
		secondaryLeft = time.Until(deadline)
	}).Return(served("secondary", "m", 1, 1), nil).Once()

	resp, err := router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal("secondary", resp.Provider)
	suite.ErrorIs(primaryCtx.Err(), context.DeadlineExceeded)
	suite.GreaterOrEqual(primaryWait, timeout)
	suite.Less(primaryWait, time.Second)
	suite.GreaterOrEqual(secondaryLeft, timeout/2, "the secondary gets a fresh timeout, not what the primary left")
	suite.LessOrEqual(secondaryLeft, timeout)
}

func (suite *RouterTestSuite) TestResponseNamesServingProviderAndModel() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrProviderUnavailable)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "model-fb", 1, 1), nil).Once()

	resp, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal("secondary", resp.Provider)
	suite.Equal("model-fb", resp.Model)
}

func (suite *RouterTestSuite) TestResponseProviderIsAlwaysTheServingProvidersOwnName() {
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("spoofed", "m-large", 1, 1), nil).Once()

	resp, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal("primary", resp.Provider)
	suite.Equal(map[string]float64{"primary m-large false": 1}, suite.modelCalls())
}

func (suite *RouterTestSuite) TestUsagePassedThroughUnchanged() {
	want := served("primary", "m-large", 321, 45)
	want.ToolCalls = []contracts.ToolCall{{ID: "t1", Name: "payout", Args: map[string]interface{}{"order_id": "order-1"}}}
	suite.primary.On("Complete", mock.Anything, suite.req).Return(want, nil).Once()

	resp, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal(want, resp)
	suite.Equal(contracts.Usage{TokensIn: 321, TokensOut: 45, CostUSD: 0.25}, resp.Usage)
}

func (suite *RouterTestSuite) TestFailedAttemptLogsProviderAndKindWithoutKey() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: key %s body-text", errs.ErrRateLimited, testAnthropicKey)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: key %s body-text", errs.ErrProviderUnavailable, testAnthropicKey)).Once()

	_, err := suite.router.Complete(suite.ctx, suite.req)

	suite.ErrorIs(err, errs.ErrAllProvidersFailed)
	lines := suite.warnLines()
	suite.Require().Len(lines, 2)
	suite.Equal("model provider failed: provider=primary kind=rate_limited", lines[0]["msg"])
	suite.Equal("model provider failed: provider=secondary kind=unavailable", lines[1]["msg"])
	for _, line := range lines {
		suite.Equal("modelrouter", line["context"])
		suite.Equal("agent-r1", line["agent_id"])
	}
	suite.NotContains(suite.logs.String(), testAnthropicKey)
	suite.NotContains(suite.logs.String(), "body-text")
}

func (suite *RouterTestSuite) TestLargeAndSmallTiersReachDifferentModels() {
	fake, err := NewFakeProvider(ProviderFake, nil, nil)
	suite.Require().NoError(err)
	router := NewRouter(fake, nil, suite.metrics)

	large, err := router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)
	suite.req.Tier = contracts.TierSmall
	small, err := router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)

	suite.Equal("fake-large", large.Model)
	suite.Equal("fake-small", small.Model)
	suite.Equal("fake reply provider=fake model=fake-large", large.Message.Content)
	suite.Equal("fake reply provider=fake model=fake-small", small.Message.Content)
}

// modelCalls reads durin_model_calls_total back from the registry, keyed "provider model secondary". A
// counter vector with no series is not gathered, so no call means an empty map.
func (suite *RouterTestSuite) modelCalls() map[string]float64 {
	families, err := suite.metrics.Registry().Gather()
	suite.Require().NoError(err)
	series := map[string]float64{}
	for _, family := range families {
		if family.GetName() != obs.ModelCallsTotal {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, pair := range metric.GetLabel() {
				labels[pair.GetName()] = pair.GetValue()
			}
			key := labels[obs.LabelProvider] + " " + labels[obs.LabelModel] + " " + labels[obs.LabelSecondary]
			series[key] = metric.GetCounter().GetValue()
		}
	}
	return series
}

func (suite *RouterTestSuite) TestModelCallMetricOnServedTurn() {
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("primary", "m-large", 10, 20), nil).Twice()

	_, err := suite.router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)
	suite.Equal(map[string]float64{"primary m-large false": 1}, suite.modelCalls())

	_, err = suite.router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)
	suite.Equal(map[string]float64{"primary m-large false": 2}, suite.modelCalls())
}

func (suite *RouterTestSuite) TestModelCallMetricFallbackTrueWhenNotFirst() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "m-fb", 5, 6), nil).Once()

	_, err := suite.router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)

	suite.Equal(map[string]float64{"secondary m-fb true": 1}, suite.modelCalls())
}

func (suite *RouterTestSuite) TestFailedAttemptAddsNoMetric() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrProviderUnavailable)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "m-fb", 5, 6), nil).Once()

	_, err := suite.router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal(map[string]float64{"secondary m-fb true": 1}, suite.modelCalls(), "no series for the failed primary")

	plain := &MockModelProvider{}
	plain.On("Name").Return("plain").Maybe()
	plain.On("Complete", mock.Anything, mock.Anything).Return(contracts.ModelResponse{}, errors.New("unknown tier")).Once()
	metrics := obs.NewMetrics()
	_, err = NewRouter(plain, nil, metrics).Complete(suite.ctx, suite.req)
	suite.Error(err)
	suite.metrics = metrics
	suite.Empty(suite.modelCalls(), "an error outside the two sentinels adds nothing")
}

func (suite *RouterTestSuite) TestBothProvidersFailingAddsNoMetric() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrProviderUnavailable)).Once()

	_, err := suite.router.Complete(suite.ctx, suite.req)

	suite.ErrorIs(err, errs.ErrAllProvidersFailed)
	suite.Empty(suite.modelCalls())
}

// TestRouterNeverCallsBudget: the router has no Budget to call (NewRouter takes the two providers, the metrics
// and its options only), so the gateway's single settle is the only charge. What it can get wrong is the usage
// it hands back: the served turn's usage must reach the gateway exactly as the provider reported it,
// on the first provider and after a failover, with no change to tokens or cost.
func (suite *RouterTestSuite) TestRouterNeverCallsBudget() {
	first := contracts.Usage{TokensIn: 777, TokensOut: 333, CostUSD: 0.012345}
	afterFallback := contracts.Usage{TokensIn: 1301, TokensOut: 7, CostUSD: 0.000777}
	primaryTurn := served("primary", "m-large", 0, 0)
	primaryTurn.Usage = first
	secondaryTurn := served("secondary", "m-fb", 0, 0)
	secondaryTurn.Usage = afterFallback
	suite.primary.On("Complete", mock.Anything, suite.req).Return(primaryTurn, nil).Once()
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrRateLimited)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(secondaryTurn, nil).Once()

	served1, err := suite.router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)
	served2, err := suite.router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)

	suite.Equal(first, served1.Usage)
	suite.Equal(primaryTurn, served1)
	suite.Equal(afterFallback, served2.Usage)
	suite.Equal(secondaryTurn, served2)
}

// statusProviders returns a real Anthropic and a real LM Studio provider, both on one httptest server that
// answers status after delay, and a close func for the server.
func (suite *RouterTestSuite) statusProviders(status int, delay time.Duration) ([]ModelProvider, func()) {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(`{"error":{"message":"body-text"}}`))
	}))
	store := &MockSecretStore{}
	store.On("Get", contracts.SecretAnthropicAPIKey).Return(testAnthropicKey, nil)
	return []ModelProvider{
		NewAnthropicProvider(server.URL, "m-large", "m-small", TierPrices{}, store, nil),
		NewLMStudioProvider(server.URL+"/v1", "m-local", nil),
	}, server.Close
}

func (suite *RouterTestSuite) TestCallerErrorStatusDoesNotFallBack() {
	for _, status := range []int{400, 404, 409, 413, 422} {
		providers, closeServer := suite.statusProviders(status, 0)
		for _, first := range providers {
			never := &MockModelProvider{}
			never.On("Name").Return("never").Maybe()
			metrics := obs.NewMetrics()
			label := fmt.Sprintf("%s %d", first.Name(), status)

			resp, err := NewRouter(first, never, metrics, WithAttemptTimeout(time.Second)).
				Complete(suite.ctx, suite.req)

			suite.ErrorIs(err, errs.ErrProviderRejected, label)
			suite.NotErrorIs(err, errs.ErrAllProvidersFailed, label)
			suite.NotErrorIs(err, errs.ErrProviderUnavailable, label)
			suite.NotContains(err.Error(), "body-text", label)
			suite.Equal(contracts.ModelResponse{}, resp, label)
			never.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
			suite.metrics = metrics
			suite.Empty(suite.modelCalls(), label)
		}
		closeServer()
	}
}

func (suite *RouterTestSuite) TestRateLimitAuthServerErrorAndTimeoutFallBack() {
	cases := []struct {
		status int
		delay  time.Duration
	}{
		{status: 429}, {status: 401}, {status: 403}, {status: 408}, {status: 500}, {status: 502},
		{status: 503}, {status: 529}, {status: http.StatusOK, delay: 500 * time.Millisecond},
	}
	for _, tc := range cases {
		providers, closeServer := suite.statusProviders(tc.status, tc.delay)
		for _, first := range providers {
			secondary := &MockModelProvider{}
			secondary.On("Name").Return("secondary").Maybe()
			secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "m-fb", 5, 6), nil).Once()
			label := fmt.Sprintf("%s %d delay=%s", first.Name(), tc.status, tc.delay)

			resp, err := NewRouter(first, secondary, obs.NewMetrics(),
				WithAttemptTimeout(100*time.Millisecond)).Complete(suite.ctx, suite.req)

			suite.Require().NoError(err, label)
			suite.Equal("secondary", resp.Provider, label)
			secondary.AssertExpectations(suite.T())
		}
		closeServer()
	}

	providers, closeServer := suite.statusProviders(http.StatusOK, 0)
	closeServer()
	for _, first := range providers {
		secondary := &MockModelProvider{}
		secondary.On("Name").Return("secondary").Maybe()
		secondary.On("Complete", mock.Anything, suite.req).Return(served("secondary", "m-fb", 5, 6), nil).Once()

		resp, err := NewRouter(first, secondary, obs.NewMetrics()).Complete(suite.ctx, suite.req)

		suite.Require().NoError(err, "unreachable "+first.Name())
		suite.Equal("secondary", resp.Provider)
		secondary.AssertExpectations(suite.T())
	}
}

func TestRouterTestSuite(t *testing.T) {
	suite.Run(t, new(RouterTestSuite))
}

// The routing rule: under the limit the primary serves, past it the secondary serves, and a call never
// goes back from the secondary to the primary.

type RoutingRuleTestSuite struct {
	suite.Suite
	metrics   *obs.Metrics
	primary   *MockModelProvider
	secondary *MockModelProvider
	clock     time.Time
	limiter   *TokenLimiter
	router    *Router
	ctx       context.Context
	req       contracts.ModelRequest
}

func TestRoutingRuleTestSuite(t *testing.T) {
	suite.Run(t, new(RoutingRuleTestSuite))
}

func (suite *RoutingRuleTestSuite) SetupTest() {
	setupTestLog(suite.T())
	suite.metrics = obs.NewMetrics()
	suite.ctx = context.Background()
	suite.primary = &MockModelProvider{}
	suite.primary.On("Name").Return("lmstudio").Maybe()
	suite.secondary = &MockModelProvider{}
	suite.secondary.On("Name").Return("anthropic").Maybe()
	suite.clock = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	suite.limiter = NewTokenLimiter(1000, func() time.Time { return suite.clock })
	suite.router = NewRouter(suite.primary, suite.secondary, suite.metrics, WithPrimaryTokenLimit(suite.limiter))
	suite.req = contracts.ModelRequest{AgentID: "agent-r1", Role: "coordinator", Tier: contracts.TierLarge,
		MaxTokens: 1024, EstimatedInputTokens: 100}
}

func (suite *RoutingRuleTestSuite) routes() map[string]float64 {
	out := map[string]float64{}
	families, err := suite.metrics.Registry().Gather()
	suite.Require().NoError(err)
	for _, family := range families {
		if family.GetName() != obs.ModelRoutesTotal {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, pair := range metric.GetLabel() {
				labels[pair.GetName()] = pair.GetValue()
			}
			out[labels[obs.LabelProvider]+" "+labels[obs.LabelReason]] = metric.GetCounter().GetValue()
		}
	}
	return out
}

func (suite *RoutingRuleTestSuite) call() contracts.ModelResponse {
	resp, err := suite.router.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)
	return resp
}

func (suite *RoutingRuleTestSuite) TestPrimaryServesUntilItsMinuteIsSpentThenTheSecondaryServes() {
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-local", 300, 200), nil)
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-cloud", 300, 200), nil)

	// 500 tokens per served call. The first call sees 0 + 100, the second 500 + 100, the third 1000 + 100.
	suite.Equal("lmstudio", suite.call().Provider)
	suite.Equal("lmstudio", suite.call().Provider)
	suite.Equal("anthropic", suite.call().Provider)
	suite.Equal("anthropic", suite.call().Provider)

	suite.primary.AssertNumberOfCalls(suite.T(), "Complete", 2)
	suite.secondary.AssertNumberOfCalls(suite.T(), "Complete", 2)
	suite.Equal(1000, suite.limiter.Used(), "tokens the secondary served never count against the primary")
	suite.Equal(map[string]float64{"lmstudio primary": 2, "anthropic budget": 2}, suite.routes())
}

func (suite *RoutingRuleTestSuite) TestPrimaryServesAgainOnceTheMinuteRolled() {
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-local", 600, 400), nil)
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-cloud", 1, 1), nil)

	suite.Equal("lmstudio", suite.call().Provider)
	suite.clock = suite.clock.Add(59 * time.Second)
	suite.Equal("anthropic", suite.call().Provider)
	suite.clock = suite.clock.Add(time.Second)
	suite.Equal("lmstudio", suite.call().Provider)
}

func (suite *RoutingRuleTestSuite) TestSecondaryFailureAfterABudgetRouteNeverGoesBackToThePrimary() {
	suite.limiter.Add(1000)
	suite.secondary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrProviderUnavailable)).Once()

	_, err := suite.router.Complete(suite.ctx, suite.req)

	suite.ErrorIs(err, errs.ErrAllProvidersFailed)
	suite.Contains(err.Error(), "tried anthropic")
	suite.primary.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
}

func (suite *RoutingRuleTestSuite) TestPrimaryFailureFailsOverAndCountsNoPrimaryTokens() {
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrProviderUnavailable)).Once()
	suite.secondary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-cloud", 300, 200), nil).Once()

	suite.Equal("anthropic", suite.call().Provider)

	suite.Zero(suite.limiter.Used())
	suite.Equal(map[string]float64{"anthropic failover": 1}, suite.routes())
}

func (suite *RoutingRuleTestSuite) TestWithoutASecondaryThePrimaryServesPastItsLimit() {
	router := NewRouter(suite.primary, nil, suite.metrics, WithPrimaryTokenLimit(suite.limiter))
	suite.limiter.Add(5000)
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-local", 1, 1), nil).Once()

	resp, err := router.Complete(suite.ctx, suite.req)

	suite.Require().NoError(err)
	suite.Equal("lmstudio", resp.Provider)
}

func (suite *RoutingRuleTestSuite) TestWithoutASecondaryAFailedPrimaryIsAllProvidersFailed() {
	router := NewRouter(suite.primary, nil, suite.metrics)
	suite.primary.On("Complete", mock.Anything, suite.req).
		Return(contracts.ModelResponse{}, fmt.Errorf("%w: x", errs.ErrRateLimited)).Once()

	_, err := router.Complete(suite.ctx, suite.req)

	suite.ErrorIs(err, errs.ErrAllProvidersFailed)
	suite.Contains(err.Error(), "tried lmstudio")
}

func (suite *RoutingRuleTestSuite) TestALimitOfZeroMeansThePrimaryServesEverything() {
	router := NewRouter(suite.primary, suite.secondary, suite.metrics, WithPrimaryTokenLimit(NewTokenLimiter(0, nil)))
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-local", 900000, 900000), nil)

	for i := 0; i < 5; i++ {
		resp, err := router.Complete(suite.ctx, suite.req)
		suite.Require().NoError(err)
		suite.Equal("lmstudio", resp.Provider)
	}
	suite.secondary.AssertNotCalled(suite.T(), "Complete", mock.Anything, mock.Anything)
}

func (suite *RoutingRuleTestSuite) TestGaugesShowTheLimitAndTheLiveWindow() {
	suite.primary.On("Complete", mock.Anything, suite.req).Return(served("x", "m-local", 300, 200), nil).Once()
	suite.call()

	gauge := func(name string) float64 {
		families, err := suite.metrics.Registry().Gather()
		suite.Require().NoError(err)
		for _, family := range families {
			if family.GetName() == name {
				return family.GetMetric()[0].GetGauge().GetValue()
			}
		}
		suite.Failf("metric absent", name)
		return -1
	}
	suite.Equal(float64(1000), gauge(obs.ModelPrimaryTokenLimit))
	suite.Equal(float64(500), gauge(obs.ModelPrimaryTokensWindow))
	suite.clock = suite.clock.Add(61 * time.Second)
	suite.Equal(float64(0), gauge(obs.ModelPrimaryTokensWindow), "the window empties with no further call")
}
