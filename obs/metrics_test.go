package obs

import (
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/suite"
)

type ObsTestSuite struct {
	suite.Suite
	metrics *Metrics
}

func (suite *ObsTestSuite) SetupTest() {
	suite.metrics = NewMetrics()
}

// gather returns the registry's metric families by name.
func (suite *ObsTestSuite) gather() map[string]*dto.MetricFamily {
	families, err := suite.metrics.Registry().Gather()
	suite.Require().NoError(err)
	byName := make(map[string]*dto.MetricFamily, len(families))
	for _, family := range families {
		byName[family.GetName()] = family
	}
	return byName
}

// recordOneOfEach touches every monolith metric once, so each vector has a series to gather.
func (suite *ObsTestSuite) recordOneOfEach() {
	suite.metrics.IncModelRoute("anthropic", "budget")
	suite.metrics.IncGatewayDecision("payments", "issue_refund", DecisionAllow)
	suite.metrics.AddTokensUsed("agent-1", "user-1", "tenant-1", 10)
	suite.metrics.SetTokenBudget("agent-1", "user-1", 1000)
	suite.metrics.IncModelCall("anthropic", "claude", false)
	suite.metrics.IncWorkflow(WorkflowStarted)
	suite.metrics.IncWorkflowDuplicateJoined()
	suite.metrics.IncAgentRespawn("payments")
	suite.metrics.IncToolCall("agent-1")
	suite.metrics.ObserveHTTPRequest("api", "/refunds", "POST", 202, 20*time.Millisecond)
	suite.metrics.ObserveWorkflowDuration(WorkflowCompleted, 25*time.Second)
	suite.metrics.ObserveActivity("RunAgent", false, 8*time.Second)
	suite.metrics.ObserveAgentRun("payments", false, 8*time.Second)
	suite.metrics.IncGatewayDenial("payments", "not_granted")
	suite.metrics.ObserveModelCall("anthropic", "claude", 120, 30, 0.002, 900*time.Millisecond)
	suite.metrics.IncModelProviderFailure("anthropic", "rate_limited")
}

func labelNames(metric *dto.Metric) []string {
	names := make([]string, 0, len(metric.GetLabel()))
	for _, pair := range metric.GetLabel() {
		names = append(names, pair.GetName())
	}
	sort.Strings(names)
	return names
}

func labelValue(metric *dto.Metric, name string) string {
	for _, pair := range metric.GetLabel() {
		if pair.GetName() == name {
			return pair.GetValue()
		}
	}
	return ""
}

// series returns the one series of a family whose labels match want.
func (suite *ObsTestSuite) series(family *dto.MetricFamily, want map[string]string) *dto.Metric {
	suite.Require().NotNil(family)
	for _, metric := range family.GetMetric() {
		matches := true
		for name, value := range want {
			if labelValue(metric, name) != value {
				matches = false
			}
		}
		if matches {
			return metric
		}
	}
	suite.FailNow("series not found", "family %s labels %v", family.GetName(), want)
	return nil
}

func (suite *ObsTestSuite) TestMetricNamesEqualThePinnedNames() {
	suite.Equal("durin_gateway_decisions_total", GatewayDecisionsTotal)
	suite.Equal("durin_tokens_used_total", TokensUsedTotal)
	suite.Equal("durin_token_budget", TokenBudget)
	suite.Equal("durin_model_calls_total", ModelCallsTotal)
	suite.Equal("durin_workflows_total", WorkflowsTotal)
	suite.Equal("durin_workflow_duplicates_joined_total", WorkflowDuplicatesJoinedTotal)
	suite.Equal("durin_agent_respawns_total", AgentRespawnsTotal)
	suite.Equal("durin_mockprovider_payouts_total", MockProviderPayoutsTotal)
	suite.Equal("durin_tool_calls_total", ToolCallsTotal)
}

func (suite *ObsTestSuite) TestEachMetricRegistersWithItsExactNameTypeAndLabels() {
	suite.recordOneOfEach()
	families := suite.gather()

	expected := map[string]struct {
		kind   dto.MetricType
		labels []string
	}{
		GatewayDecisionsTotal:         {dto.MetricType_COUNTER, []string{LabelDecision, LabelRole, LabelTool}},
		TokensUsedTotal:               {dto.MetricType_COUNTER, []string{LabelAgent, LabelTenant, LabelUser}},
		TokenBudget:                   {dto.MetricType_GAUGE, []string{LabelAgent, LabelUser}},
		ModelCallsTotal:               {dto.MetricType_COUNTER, []string{LabelModel, LabelProvider, LabelSecondary}},
		WorkflowsTotal:                {dto.MetricType_COUNTER, []string{LabelState}},
		WorkflowDuplicatesJoinedTotal: {dto.MetricType_COUNTER, []string{}},
		AgentRespawnsTotal:            {dto.MetricType_COUNTER, []string{LabelRole}},
		ToolCallsTotal:                {dto.MetricType_COUNTER, []string{LabelAgent}},
		HTTPRequestsTotal:             {dto.MetricType_COUNTER, []string{LabelCode, LabelListener, LabelMethod, LabelRoute}},
		HTTPRequestDurationSeconds:    {dto.MetricType_HISTOGRAM, []string{LabelListener, LabelRoute}},
		WorkflowDurationSeconds:       {dto.MetricType_HISTOGRAM, []string{LabelState}},
		ActivityExecutionsTotal:       {dto.MetricType_COUNTER, []string{LabelActivity, LabelResult}},
		ActivityDurationSeconds:       {dto.MetricType_HISTOGRAM, []string{LabelActivity}},
		AgentRunsTotal:                {dto.MetricType_COUNTER, []string{LabelResult, LabelRole}},
		AgentRunDurationSeconds:       {dto.MetricType_HISTOGRAM, []string{LabelRole}},
		GatewayDenialsTotal:           {dto.MetricType_COUNTER, []string{LabelReason, LabelRole}},
		ModelCallDurationSeconds:      {dto.MetricType_HISTOGRAM, []string{LabelModel, LabelProvider}},
		ModelInputTokensTotal:         {dto.MetricType_COUNTER, []string{LabelModel, LabelProvider}},
		ModelOutputTokensTotal:        {dto.MetricType_COUNTER, []string{LabelModel, LabelProvider}},
		ModelCostUSDTotal:             {dto.MetricType_COUNTER, []string{LabelModel, LabelProvider}},
		ModelProviderFailuresTotal:    {dto.MetricType_COUNTER, []string{LabelKind, LabelProvider}},
		RefundsActive:                 {dto.MetricType_GAUGE, []string{}},
		RefundConcurrencyLimit:        {dto.MetricType_GAUGE, []string{}},
		ModelRoutesTotal:              {dto.MetricType_COUNTER, []string{LabelProvider, LabelReason}},
		ModelPrimaryTokensWindow:      {dto.MetricType_GAUGE, []string{}},
		ModelPrimaryTokenLimit:        {dto.MetricType_GAUGE, []string{}},
	}

	durinFamilies := 0
	for name := range families {
		if strings.HasPrefix(name, "durin_") {
			durinFamilies++
		}
	}
	suite.Equal(len(expected), durinFamilies, "registry holds exactly the monolith metrics")

	for name, want := range expected {
		family, ok := families[name]
		suite.Require().True(ok, "metric %s is registered", name)
		suite.Equal(want.kind, family.GetType(), "type of %s", name)
		suite.Require().Len(family.GetMetric(), 1, "one series of %s", name)
		suite.Equal(want.labels, labelNames(family.GetMetric()[0]), "labels of %s", name)
	}
}

func (suite *ObsTestSuite) TestMockProviderPayoutsIsNotRegisteredInTheMonolith() {
	suite.recordOneOfEach()
	_, ok := suite.gather()[MockProviderPayoutsTotal]
	suite.False(ok)
}

func (suite *ObsTestSuite) TestGatewayDecisionIncrementShowsUpWhenGathered() {
	suite.metrics.IncGatewayDecision("payments", "issue_refund", DecisionDeny)
	suite.metrics.IncGatewayDecision("payments", "issue_refund", DecisionDeny)
	suite.metrics.IncGatewayDecision("payments", "issue_refund", DecisionAllow)

	family := suite.gather()[GatewayDecisionsTotal]
	deny := suite.series(family, map[string]string{LabelRole: "payments", LabelTool: "issue_refund", LabelDecision: DecisionDeny})
	allow := suite.series(family, map[string]string{LabelRole: "payments", LabelTool: "issue_refund", LabelDecision: DecisionAllow})
	suite.Equal(2.0, deny.GetCounter().GetValue())
	suite.Equal(1.0, allow.GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestTokensUsedAddsTokensPerAgentUserAndTenant() {
	suite.metrics.AddTokensUsed("agent-1", "user-1", "tenant-1", 120)
	suite.metrics.AddTokensUsed("agent-1", "user-1", "tenant-1", 30)

	family := suite.gather()[TokensUsedTotal]
	metric := suite.series(family, map[string]string{LabelAgent: "agent-1", LabelUser: "user-1", LabelTenant: "tenant-1"})
	suite.Equal(150.0, metric.GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestTokenBudgetGaugeHoldsTheLastValueSet() {
	suite.metrics.SetTokenBudget("agent-1", "user-1", 1000)
	suite.metrics.SetTokenBudget("agent-1", "user-1", 2000)

	family := suite.gather()[TokenBudget]
	metric := suite.series(family, map[string]string{LabelAgent: "agent-1", LabelUser: "user-1"})
	suite.Equal(2000.0, metric.GetGauge().GetValue())
}

func (suite *ObsTestSuite) TestModelCallRecordsFallbackAsTrueOrFalse() {
	suite.metrics.IncModelCall("anthropic", "claude", false)
	suite.metrics.IncModelCall("lmstudio", "qwen", true)

	family := suite.gather()[ModelCallsTotal]
	primary := suite.series(family, map[string]string{LabelProvider: "anthropic", LabelModel: "claude", LabelSecondary: "false"})
	secondary := suite.series(family, map[string]string{LabelProvider: "lmstudio", LabelModel: "qwen", LabelSecondary: "true"})
	suite.Equal(1.0, primary.GetCounter().GetValue())
	suite.Equal(1.0, secondary.GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestWorkflowStatesAndDuplicatesJoinedAreCounted() {
	suite.metrics.IncWorkflow(WorkflowStarted)
	suite.metrics.IncWorkflow(WorkflowStarted)
	suite.metrics.IncWorkflow(WorkflowCompleted)
	suite.metrics.IncWorkflow(WorkflowFailed)
	suite.metrics.IncWorkflowDuplicateJoined()

	families := suite.gather()
	suite.Equal(2.0, suite.series(families[WorkflowsTotal], map[string]string{LabelState: WorkflowStarted}).GetCounter().GetValue())
	suite.Equal(1.0, suite.series(families[WorkflowsTotal], map[string]string{LabelState: WorkflowCompleted}).GetCounter().GetValue())
	suite.Equal(1.0, suite.series(families[WorkflowsTotal], map[string]string{LabelState: WorkflowFailed}).GetCounter().GetValue())
	suite.Equal(1.0, suite.series(families[WorkflowDuplicatesJoinedTotal], map[string]string{}).GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestAgentRespawnIsCountedByRole() {
	suite.metrics.IncAgentRespawn("payments")

	family := suite.gather()[AgentRespawnsTotal]
	suite.Equal(1.0, suite.series(family, map[string]string{LabelRole: "payments"}).GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestToolCallTwiceForOneAgentGivesTwoUnderDurinToolCallsTotalWithAgentLabel() {
	suite.metrics.IncToolCall("agent-1")
	suite.metrics.IncToolCall("agent-1")

	family, ok := suite.gather()["durin_tool_calls_total"]
	suite.Require().True(ok, "durin_tool_calls_total is registered")
	suite.Equal(dto.MetricType_COUNTER, family.GetType())
	suite.Require().Len(family.GetMetric(), 1)
	metric := family.GetMetric()[0]
	suite.Equal([]string{"agent"}, labelNames(metric))
	suite.Equal("agent-1", labelValue(metric, "agent"))
	suite.Equal(2.0, metric.GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestHTTPRequestIsCountedByCodeAndTimedByRoute() {
	suite.metrics.ObserveHTTPRequest("gateway", "/v1/tools/{tool}/call", "POST", 403, 40*time.Millisecond)
	suite.metrics.ObserveHTTPRequest("gateway", "/v1/tools/{tool}/call", "POST", 403, 60*time.Millisecond)
	families := suite.gather()

	counted := suite.series(families[HTTPRequestsTotal], map[string]string{
		LabelListener: "gateway", LabelRoute: "/v1/tools/{tool}/call", LabelMethod: "POST", LabelCode: "403"})
	suite.Equal(float64(2), counted.GetCounter().GetValue())
	timed := suite.series(families[HTTPRequestDurationSeconds], map[string]string{
		LabelListener: "gateway", LabelRoute: "/v1/tools/{tool}/call"})
	suite.Equal(uint64(2), timed.GetHistogram().GetSampleCount())
	suite.InDelta(0.1, timed.GetHistogram().GetSampleSum(), 0.0001)
}

func (suite *ObsTestSuite) TestActivityAndAgentRunSplitOKFromError() {
	suite.metrics.ObserveActivity("RunAgent", false, time.Second)
	suite.metrics.ObserveActivity("RunAgent", true, time.Second)
	suite.metrics.ObserveAgentRun("refund", true, 3*time.Second)
	families := suite.gather()

	suite.Equal(float64(1), suite.series(families[ActivityExecutionsTotal],
		map[string]string{LabelActivity: "RunAgent", LabelResult: ResultOK}).GetCounter().GetValue())
	suite.Equal(float64(1), suite.series(families[ActivityExecutionsTotal],
		map[string]string{LabelActivity: "RunAgent", LabelResult: ResultError}).GetCounter().GetValue())
	suite.Equal(uint64(2), suite.series(families[ActivityDurationSeconds],
		map[string]string{LabelActivity: "RunAgent"}).GetHistogram().GetSampleCount())
	suite.Equal(float64(1), suite.series(families[AgentRunsTotal],
		map[string]string{LabelRole: "refund", LabelResult: ResultError}).GetCounter().GetValue())
	suite.InDelta(3, suite.series(families[AgentRunDurationSeconds],
		map[string]string{LabelRole: "refund"}).GetHistogram().GetSampleSum(), 0.0001)
}

func (suite *ObsTestSuite) TestModelCallAddsTokensCostAndDuration() {
	suite.metrics.ObserveModelCall("anthropic", "claude", 100, 40, 0.5, 2*time.Second)
	suite.metrics.ObserveModelCall("anthropic", "claude", 50, 10, 0.25, time.Second)
	suite.metrics.IncModelProviderFailure("lmstudio", "unavailable")
	families := suite.gather()
	labels := map[string]string{LabelProvider: "anthropic", LabelModel: "claude"}

	suite.Equal(float64(150), suite.series(families[ModelInputTokensTotal], labels).GetCounter().GetValue())
	suite.Equal(float64(50), suite.series(families[ModelOutputTokensTotal], labels).GetCounter().GetValue())
	suite.InDelta(0.75, suite.series(families[ModelCostUSDTotal], labels).GetCounter().GetValue(), 0.0001)
	suite.Equal(uint64(2), suite.series(families[ModelCallDurationSeconds], labels).GetHistogram().GetSampleCount())
	suite.Equal(float64(1), suite.series(families[ModelProviderFailuresTotal],
		map[string]string{LabelProvider: "lmstudio", LabelKind: "unavailable"}).GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestWorkflowDurationAndGatewayDenialAreRecorded() {
	suite.metrics.ObserveWorkflowDuration(WorkflowFailed, 40*time.Second)
	suite.metrics.IncGatewayDenial("validator", "not_granted")
	families := suite.gather()

	suite.InDelta(40, suite.series(families[WorkflowDurationSeconds],
		map[string]string{LabelState: WorkflowFailed}).GetHistogram().GetSampleSum(), 0.0001)
	suite.Equal(float64(1), suite.series(families[GatewayDenialsTotal],
		map[string]string{LabelRole: "validator", LabelReason: "not_granted"}).GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestRefundSlotsAndLimitAreGauges() {
	suite.metrics.SetRefundConcurrencyLimit(20)
	first := suite.metrics.RefundSlotTaken()
	second := suite.metrics.RefundSlotTaken()
	suite.Equal(float64(2), suite.gather()[RefundsActive].GetMetric()[0].GetGauge().GetValue())

	first()
	second()
	families := suite.gather()

	suite.Equal(float64(0), families[RefundsActive].GetMetric()[0].GetGauge().GetValue())
	suite.Equal(float64(20), families[RefundConcurrencyLimit].GetMetric()[0].GetGauge().GetValue())
}

func (suite *ObsTestSuite) TestEachNewMetricsHasItsOwnRegistry() {
	suite.metrics.IncWorkflowDuplicateJoined()

	suite.metrics = NewMetrics()
	family := suite.gather()[WorkflowDuplicatesJoinedTotal]
	suite.Equal(0.0, suite.series(family, map[string]string{}).GetCounter().GetValue())
}

func (suite *ObsTestSuite) TestHandlerServesGoCollectorsAndDurinMetricsAsText() {
	suite.metrics.IncAgentRespawn("payments")

	rw := httptest.NewRecorder()
	suite.metrics.Handler().ServeHTTP(rw, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	suite.Equal(http.StatusOK, rw.Code)
	body := rw.Body.String()
	suite.Contains(body, "\ngo_goroutines ")
	suite.Contains(body, `durin_agent_respawns_total{role="payments"} 1`)
}

func TestObsTestSuite(t *testing.T) {
	suite.Run(t, new(ObsTestSuite))
}

func (suite *ObsTestSuite) TestPrimaryTokenGaugesReadTheLimitAndTheLiveSource() {
	suite.Equal(float64(0), suite.gather()[ModelPrimaryTokensWindow].GetMetric()[0].GetGauge().GetValue(),
		"zero until a source is set")

	used := 1200
	suite.metrics.SetModelPrimaryTokenLimit(20000)
	suite.metrics.SetModelPrimaryTokensSource(func() int { return used })
	suite.metrics.SetModelPrimaryTokensSource(nil)

	families := suite.gather()
	suite.Equal(float64(20000), families[ModelPrimaryTokenLimit].GetMetric()[0].GetGauge().GetValue())
	suite.Equal(float64(1200), families[ModelPrimaryTokensWindow].GetMetric()[0].GetGauge().GetValue())
	used = 0
	suite.Equal(float64(0), suite.gather()[ModelPrimaryTokensWindow].GetMetric()[0].GetGauge().GetValue(),
		"the gauge asks the source on every scrape")
}
