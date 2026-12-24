package obs

import (
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics owns Durin's Prometheus registry and every monolith metric. Build one with NewMetrics
// in dependencies/ and inject it into the packages that record metrics.
type Metrics struct {
	registry                 *prometheus.Registry
	gatewayDecisions         *prometheus.CounterVec
	tokensUsed               *prometheus.CounterVec
	tokenBudget              *prometheus.GaugeVec
	modelCalls               *prometheus.CounterVec
	workflows                *prometheus.CounterVec
	workflowDuplicatesJoined prometheus.Counter
	agentRespawns            *prometheus.CounterVec
	toolCalls                *prometheus.CounterVec
	httpRequests             *prometheus.CounterVec
	httpRequestDuration      *prometheus.HistogramVec
	workflowDuration         *prometheus.HistogramVec
	activityExecutions       *prometheus.CounterVec
	activityDuration         *prometheus.HistogramVec
	agentRuns                *prometheus.CounterVec
	agentRunDuration         *prometheus.HistogramVec
	refundsActive            prometheus.Gauge
	modelRoutes              *prometheus.CounterVec
	modelPrimaryWindow       prometheus.GaugeFunc
	modelPrimarySource       atomic.Value
	modelPrimaryLimit        prometheus.Gauge
	refundLimit              prometheus.Gauge
	gatewayDenials           *prometheus.CounterVec
	modelCallDuration        *prometheus.HistogramVec
	modelInputTokens         *prometheus.CounterVec
	modelOutputTokens        *prometheus.CounterVec
	modelCostUSD             *prometheus.CounterVec
	modelProviderFailures    *prometheus.CounterVec
}

// Histogram buckets in seconds. Requests are fast, a model call or an activity takes seconds, and an
// agent run or a whole workflow takes up to minutes.
var (
	requestBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}
	callBuckets    = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120}
	runBuckets     = []float64{1, 2.5, 5, 10, 20, 30, 60, 120, 300, 600, 900}
)

// NewMetrics creates a fresh registry holding the Go and process collectors (the go_ and
// process_ series) and every monolith metric.
func NewMetrics() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		gatewayDecisions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: GatewayDecisionsTotal,
			Help: "Gateway decisions by agent role, tool and decision (allow or deny).",
		}, []string{LabelRole, LabelTool, LabelDecision}),
		tokensUsed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: TokensUsedTotal,
			Help: "Model tokens used, by agent, user and tenant.",
		}, []string{LabelAgent, LabelUser, LabelTenant}),
		tokenBudget: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: TokenBudget,
			Help: "Token budget granted, by agent and user.",
		}, []string{LabelAgent, LabelUser}),
		modelCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ModelCallsTotal,
			Help: "Served model calls by provider and model. The secondary label is true when the secondary provider served the call.",
		}, []string{LabelProvider, LabelModel, LabelSecondary}),
		workflows: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: WorkflowsTotal,
			Help: "Refund workflows by state transition (started, completed, failed).",
		}, []string{LabelState}),
		workflowDuplicatesJoined: prometheus.NewCounter(prometheus.CounterOpts{
			Name: WorkflowDuplicatesJoinedTotal,
			Help: "Duplicate refund requests that joined a running workflow.",
		}),
		agentRespawns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: AgentRespawnsTotal,
			Help: "Agent pods respawned after a failure, by role.",
		}, []string{LabelRole}),
		toolCalls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ToolCallsTotal,
			Help: "Gateway tool-call attempts by agent, allowed or denied.",
		}, []string{LabelAgent}),
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: HTTPRequestsTotal,
			Help: "HTTP requests by listener (api, gateway, metrics), route template, method and status code.",
		}, []string{LabelListener, LabelRoute, LabelMethod, LabelCode}),
		httpRequestDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    HTTPRequestDurationSeconds,
			Help:    "HTTP request duration in seconds, by listener and route template.",
			Buckets: requestBuckets,
		}, []string{LabelListener, LabelRoute}),
		workflowDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    WorkflowDurationSeconds,
			Help:    "Refund workflow duration in seconds from start to its finish step, by final state.",
			Buckets: runBuckets,
		}, []string{LabelState}),
		activityExecutions: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ActivityExecutionsTotal,
			Help: "Temporal activity attempts by activity type and result (ok or error).",
		}, []string{LabelActivity, LabelResult}),
		activityDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    ActivityDurationSeconds,
			Help:    "Temporal activity attempt duration in seconds, by activity type.",
			Buckets: runBuckets,
		}, []string{LabelActivity}),
		agentRuns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: AgentRunsTotal,
			Help: "Agent pod attempts by role and result (ok or error).",
		}, []string{LabelRole, LabelResult}),
		agentRunDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    AgentRunDurationSeconds,
			Help:    "Agent pod attempt duration in seconds, from launch to its final result, by role.",
			Buckets: runBuckets,
		}, []string{LabelRole}),
		modelRoutes: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ModelRoutesTotal,
			Help: "Served model calls by provider and by why it was picked: primary, budget or failover.",
		}, []string{LabelProvider, LabelReason}),
		modelPrimaryLimit: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: ModelPrimaryTokenLimit,
			Help: "Tokens per minute the primary model provider may serve, zero for no limit.",
		}),
		refundsActive: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: RefundsActive,
			Help: "Refunds that hold a concurrency slot and run their agents now.",
		}),
		refundLimit: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: RefundConcurrencyLimit,
			Help: "How many refunds may run their agents at the same time.",
		}),
		gatewayDenials: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: GatewayDenialsTotal,
			Help: "Gateway deny decisions by agent role and deny reason.",
		}, []string{LabelRole, LabelReason}),
		modelCallDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    ModelCallDurationSeconds,
			Help:    "Duration in seconds of the provider attempt that served a model call, by provider and model.",
			Buckets: callBuckets,
		}, []string{LabelProvider, LabelModel}),
		modelInputTokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ModelInputTokensTotal,
			Help: "Input tokens of served model calls, by provider and model.",
		}, []string{LabelProvider, LabelModel}),
		modelOutputTokens: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ModelOutputTokensTotal,
			Help: "Output tokens of served model calls, by provider and model.",
		}, []string{LabelProvider, LabelModel}),
		modelCostUSD: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ModelCostUSDTotal,
			Help: "Model cost in USD of served model calls, by provider and model.",
		}, []string{LabelProvider, LabelModel}),
		modelProviderFailures: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: ModelProviderFailuresTotal,
			Help: "Provider attempts that failed and made the router try the next provider, by provider and failure kind.",
		}, []string{LabelProvider, LabelKind}),
	}
	m.modelPrimaryWindow = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: ModelPrimaryTokensWindow,
		Help: "Tokens the primary model provider served in the last minute.",
	}, func() float64 {
		if source, ok := m.modelPrimarySource.Load().(func() int); ok {
			return float64(source())
		}
		return 0
	})
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.gatewayDecisions,
		m.tokensUsed,
		m.tokenBudget,
		m.modelCalls,
		m.workflows,
		m.workflowDuplicatesJoined,
		m.agentRespawns,
		m.toolCalls,
		m.httpRequests,
		m.httpRequestDuration,
		m.workflowDuration,
		m.activityExecutions,
		m.activityDuration,
		m.agentRuns,
		m.agentRunDuration,
		m.refundsActive,
		m.modelRoutes,
		m.modelPrimaryWindow,
		m.modelPrimaryLimit,
		m.refundLimit,
		m.gatewayDenials,
		m.modelCallDuration,
		m.modelInputTokens,
		m.modelOutputTokens,
		m.modelCostUSD,
		m.modelProviderFailures,
	)
	return m
}

// Registry returns the registry, for gathering in tests.
func (m *Metrics) Registry() *prometheus.Registry {
	return m.registry
}

// Handler serves the registry in the Prometheus text format, for the :9090 /metrics route.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{Registry: m.registry})
}

// IncGatewayDecision counts one gateway decision (DecisionAllow or DecisionDeny).
func (m *Metrics) IncGatewayDecision(role, tool, decision string) {
	m.gatewayDecisions.WithLabelValues(role, tool, decision).Inc()
}

// AddTokensUsed adds the tokens one model call used.
func (m *Metrics) AddTokensUsed(agent, user, tenant string, tokens int) {
	m.tokensUsed.WithLabelValues(agent, user, tenant).Add(float64(tokens))
}

// IncModelRoute counts one served model call by its provider and the reason it was picked.
func (m *Metrics) IncModelRoute(provider, reason string) {
	m.modelRoutes.WithLabelValues(provider, reason).Inc()
}

// SetModelPrimaryTokensSource sets where durin_model_primary_tokens_window reads the tokens the primary
// served in the last minute. The gauge asks the source on every scrape, so it falls back to zero when
// the traffic stops. Until a source is set the gauge reads zero.
func (m *Metrics) SetModelPrimaryTokensSource(source func() int) {
	if source != nil {
		m.modelPrimarySource.Store(source)
	}
}

// SetModelPrimaryTokenLimit records the primary's tokens per minute, zero for no limit.
func (m *Metrics) SetModelPrimaryTokenLimit(limit int) {
	m.modelPrimaryLimit.Set(float64(limit))
}

// RefundSlotTaken counts one refund that started to run its agents. The returned function gives the slot
// back and must be called once when the refund's coordinator ended.
func (m *Metrics) RefundSlotTaken() (release func()) {
	m.refundsActive.Inc()
	return m.refundsActive.Dec
}

// SetRefundConcurrencyLimit records how many refunds may run their agents at the same time.
func (m *Metrics) SetRefundConcurrencyLimit(limit int) {
	m.refundLimit.Set(float64(limit))
}

// SetTokenBudget records the token budget granted to an agent.
func (m *Metrics) SetTokenBudget(agent, user string, budget int) {
	m.tokenBudget.WithLabelValues(agent, user).Set(float64(budget))
}

// IncModelCall counts one served model call. secondary is true when the secondary provider served it,
// past the primary's token limit or after a failed primary.
func (m *Metrics) IncModelCall(provider, model string, secondary bool) {
	m.modelCalls.WithLabelValues(provider, model, strconv.FormatBool(secondary)).Inc()
}

// IncWorkflow counts one workflow state transition (WorkflowStarted, WorkflowCompleted, WorkflowFailed).
func (m *Metrics) IncWorkflow(state string) {
	m.workflows.WithLabelValues(state).Inc()
}

// IncWorkflowDuplicateJoined counts one duplicate request that joined a running workflow.
func (m *Metrics) IncWorkflowDuplicateJoined() {
	m.workflowDuplicatesJoined.Inc()
}

// IncAgentRespawn counts one agent pod respawn.
func (m *Metrics) IncAgentRespawn(role string) {
	m.agentRespawns.WithLabelValues(role).Inc()
}

// IncToolCall counts one tool-call attempt by an agent, allowed or denied.
func (m *Metrics) IncToolCall(agent string) {
	m.toolCalls.WithLabelValues(agent).Inc()
}

// ObserveHTTPRequest counts one HTTP request and records its duration. route is the route template,
// or RouteUnmatched, never the raw path.
func (m *Metrics) ObserveHTTPRequest(listener, route, method string, code int, duration time.Duration) {
	m.httpRequests.WithLabelValues(listener, route, method, strconv.Itoa(code)).Inc()
	m.httpRequestDuration.WithLabelValues(listener, route).Observe(duration.Seconds())
}

// ObserveWorkflowDuration records how long one refund workflow ran before its finish step.
func (m *Metrics) ObserveWorkflowDuration(state string, duration time.Duration) {
	m.workflowDuration.WithLabelValues(state).Observe(duration.Seconds())
}

// ObserveActivity counts one activity attempt and records its duration. A failed attempt is ResultError.
func (m *Metrics) ObserveActivity(activity string, failed bool, duration time.Duration) {
	m.activityExecutions.WithLabelValues(activity, resultOf(failed)).Inc()
	m.activityDuration.WithLabelValues(activity).Observe(duration.Seconds())
}

// ObserveAgentRun counts one agent pod attempt and records its duration.
func (m *Metrics) ObserveAgentRun(role string, failed bool, duration time.Duration) {
	m.agentRuns.WithLabelValues(role, resultOf(failed)).Inc()
	m.agentRunDuration.WithLabelValues(role).Observe(duration.Seconds())
}

// IncGatewayDenial counts one deny decision by its reason.
func (m *Metrics) IncGatewayDenial(role, reason string) {
	m.gatewayDenials.WithLabelValues(role, reason).Inc()
}

// ObserveModelCall records the duration, tokens and cost of one served model call.
func (m *Metrics) ObserveModelCall(provider, model string, tokensIn, tokensOut int, costUSD float64, duration time.Duration) {
	m.modelCallDuration.WithLabelValues(provider, model).Observe(duration.Seconds())
	m.modelInputTokens.WithLabelValues(provider, model).Add(float64(tokensIn))
	m.modelOutputTokens.WithLabelValues(provider, model).Add(float64(tokensOut))
	m.modelCostUSD.WithLabelValues(provider, model).Add(costUSD)
}

// IncModelProviderFailure counts one failed provider attempt that made the router move on.
func (m *Metrics) IncModelProviderFailure(provider, kind string) {
	m.modelProviderFailures.WithLabelValues(provider, kind).Inc()
}

func resultOf(failed bool) string {
	if failed {
		return ResultError
	}
	return ResultOK
}
