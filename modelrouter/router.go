package modelrouter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
)

// DefaultAttemptTimeout bounds one provider attempt when no WithAttemptTimeout option is given.
const DefaultAttemptTimeout = 60 * time.Second

// Failure kinds in the failed-attempt warn line.
const (
	kindRateLimited = "rate_limited"
	kindUnavailable = "unavailable"
)

// Route reasons: why a provider was picked for a call. They label durin_model_routes_total.
const (
	// RoutePrimary is a call the primary got because it was under its token limit.
	RoutePrimary = "primary"
	// RouteBudget is a call sent straight to the secondary because the primary was past its token limit.
	RouteBudget = "budget"
	// RouteFailover is a call the secondary got because the primary failed with a rate limit or an outage.
	RouteFailover = "failover"
)

// Router serves one model turn through a primary and an optional secondary provider (MODELROUTER_PRIMARY,
// MODELROUTER_SECONDARY). The primary may serve a limited number of tokens per minute
// (MODELROUTER_PRIMARY_TOKENS_PER_MINUTE). A call past that limit goes to the secondary, which has no
// limit. A primary that fails with a rate limit or an outage falls over to the secondary. A call never
// goes back from the secondary to the primary. It implements gateway.ModelRouter.
type Router struct {
	primary   ModelProvider
	secondary ModelProvider
	limiter   *TokenLimiter
	metrics   *obs.Metrics
	timeout   time.Duration
}

// Option configures a Router.
type Option func(*Router)

// WithAttemptTimeout sets the timeout of each provider attempt (MODELROUTER_TIMEOUT_MS). A value of
// zero or less keeps the default.
func WithAttemptTimeout(timeout time.Duration) Option {
	return func(router *Router) {
		if timeout > 0 {
			router.timeout = timeout
		}
	}
}

// WithPrimaryTokenLimit sets the limiter of the primary. Without it the primary has no token limit.
func WithPrimaryTokenLimit(limiter *TokenLimiter) Option {
	return func(router *Router) {
		if limiter != nil {
			router.limiter = limiter
		}
	}
}

// NewRouter builds the router over the primary, the secondary (nil for none) and the shared metrics.
func NewRouter(primary, secondary ModelProvider, metrics *obs.Metrics, opts ...Option) *Router {
	router := &Router{primary: primary, secondary: secondary, limiter: NewTokenLimiter(0, nil), metrics: metrics,
		timeout: DefaultAttemptTimeout}
	for _, opt := range opts {
		opt(router)
	}
	if metrics != nil {
		metrics.SetModelPrimaryTokenLimit(router.limiter.Limit())
		metrics.SetModelPrimaryTokensSource(router.limiter.Used)
	}
	return router
}

// Complete serves one turn. The primary serves it while its last minute of tokens plus the call's
// estimated input stays within the limit. Past the limit the secondary serves it, and its failure is
// final. An error of the primary that wraps ErrRateLimited or ErrProviderUnavailable moves the call to
// the secondary. Any other error is returned as it is, so ErrProviderRejected (a 4xx other than 401, 403,
// 408 and 429) stops the call. A cancelled caller stops it too, also when it cancels during an attempt.
// With no secondary the primary serves every call, whatever the limit, because a limit with nowhere to
// send the call would only fail it. The response always names the serving provider. When every provider
// that was tried failed the error wraps ErrAllProvidersFailed.
func (router *Router) Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error) {
	if router.primary == nil {
		return contracts.ModelResponse{}, fmt.Errorf("%w: no primary provider", errs.ErrAllProvidersFailed)
	}
	tried := make([]string, 0, 2)
	reserved := router.limiter.Reserve(req.EstimatedInputTokens)
	if reserved || router.secondary == nil {
		resp, done, err := router.attempt(ctx, router.primary, req, RoutePrimary)
		served := 0
		if done && err == nil {
			served = resp.Usage.TokensIn + resp.Usage.TokensOut
		}
		if reserved {
			router.limiter.Settle(req.EstimatedInputTokens, served)
		} else {
			router.limiter.Add(served)
		}
		if done {
			return resp, err
		}
		tried = append(tried, router.primary.Name())
		if router.secondary == nil {
			return contracts.ModelResponse{}, fmt.Errorf("%w: tried %s", errs.ErrAllProvidersFailed, strings.Join(tried, ","))
		}
		resp, done, err = router.attempt(ctx, router.secondary, req, RouteFailover)
		if done {
			return resp, err
		}
		tried = append(tried, router.secondary.Name())
		return contracts.ModelResponse{}, fmt.Errorf("%w: tried %s", errs.ErrAllProvidersFailed, strings.Join(tried, ","))
	}
	resp, done, err := router.attempt(ctx, router.secondary, req, RouteBudget)
	if done {
		return resp, err
	}
	tried = append(tried, router.secondary.Name())
	return contracts.ModelResponse{}, fmt.Errorf("%w: tried %s", errs.ErrAllProvidersFailed, strings.Join(tried, ","))
}

// attempt runs one provider once. done is true when the call is settled: served, stopped by the caller,
// or failed with an error that no other provider may retry. done false means the provider failed with a
// rate limit or an outage, which was logged and counted, and another provider may try.
func (router *Router) attempt(ctx context.Context, provider ModelProvider, req contracts.ModelRequest,
	reason string) (contracts.ModelResponse, bool, error) {
	if err := ctx.Err(); err != nil {
		return contracts.ModelResponse{}, true, stopped(err)
	}
	name := provider.Name()
	attemptCtx, cancel := context.WithTimeout(ctx, router.timeout)
	startTime := time.Now()
	resp, err := provider.Complete(attemptCtx, req)
	cancel()
	if err == nil {
		resp.Provider = name
		router.countServed(resp, reason, time.Since(startTime))
		return resp, true, nil
	}
	// A caller that cancelled during the attempt is not a provider failure: it is neither logged nor
	// counted toward ErrAllProvidersFailed.
	if ctxErr := ctx.Err(); ctxErr != nil {
		return contracts.ModelResponse{}, true, stopped(ctxErr)
	}
	kind, ok := failureKind(err)
	if !ok {
		return contracts.ModelResponse{}, true, err
	}
	// The IDs go only into this log line. No provider sends them upstream.
	log.Log.For(log.ContextModelRouter, log.IDs{
		WorkflowID: req.WorkflowID, AgentID: req.AgentID, User: req.UserID, Tenant: req.Tenant,
	}).Warnf("model provider failed: provider=%s kind=%s", name, kind)
	if router.metrics != nil {
		router.metrics.IncModelProviderFailure(name, kind)
	}
	return contracts.ModelResponse{}, false, nil
}

// stopped wraps the caller's cancel or deadline error, so the call stops and the cause stays visible.
func stopped(ctxErr error) error {
	return fmt.Errorf("%w: model call stopped: %w", errs.ErrProviderUnavailable, ctxErr)
}

// countServed adds one durin_model_calls_total for a served turn, labelled with the serving provider
// and its model, and one durin_model_routes_total with the reason the provider was picked. The secondary label is
// true when the secondary served. Failed attempts are never counted here. The router never charges the
// agent's budget: the gateway reserves and settles with the returned usage, which is the provider's,
// unchanged. The same turn also records the serving attempt's duration and the usage's tokens and cost.
func (router *Router) countServed(resp contracts.ModelResponse, reason string, duration time.Duration) {
	if router.metrics != nil {
		router.metrics.IncModelCall(resp.Provider, resp.Model, reason != RoutePrimary)
		router.metrics.IncModelRoute(resp.Provider, reason)
		router.metrics.ObserveModelCall(resp.Provider, resp.Model, resp.Usage.TokensIn, resp.Usage.TokensOut,
			resp.Usage.CostUSD, duration)
	}
}

func failureKind(err error) (string, bool) {
	switch {
	case errors.Is(err, errs.ErrRateLimited):
		return kindRateLimited, true
	case errors.Is(err, errs.ErrProviderUnavailable):
		return kindUnavailable, true
	default:
		return "", false
	}
}
