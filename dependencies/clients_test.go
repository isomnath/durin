package dependencies

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/testsuite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/gateway"
	"github.com/isomnath/durin/k8s"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/modelrouter"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/activities"
	"github.com/isomnath/durin/temporal/orchestrator"
)

type ClientsTestSuite struct {
	suite.Suite
	dir     string
	logs    *bytes.Buffer
	metrics *obs.Metrics
	req     contracts.ModelRequest
}

// SetupTest sets every base, gateway and model router key by env, over a real secrets file, with
// the fake mode, no faults and a scripts directory that does not exist.
func (suite *ClientsTestSuite) SetupTest() {
	viper.Reset()
	suite.dir = suite.T().TempDir()
	secretsFile := filepath.Join(suite.dir, "secrets.yaml")
	suite.Require().NoError(os.WriteFile(secretsFile,
		[]byte("MOCKPROVIDER_API_KEY: \"canary-mockprovider-key-0f9e\"\nANTHROPIC_API_KEY: \"canary-anthropic-key-77aa\"\n"), 0o600))
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "info",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT":    "9090",
		"GATEWAY_POLICY_FILE": filepath.Join("..", "policy", "policy.yaml"), "GATEWAY_SECRETS_FILE": secretsFile,
		"GATEWAY_TOKEN_AUDIENCE": "durin-gateway", "GATEWAY_AGENT_NAMESPACE": "durin-agents",
		"GATEWAY_KUBERNETES_URL": "https://kubernetes.default.svc", "GATEWAY_TOKENREVIEW_TIMEOUT_MS": "2000",
		"GATEWAY_MODEL_RESERVE_TOKENS": "1024", "GATEWAY_AUDIT_RING_SIZE": "1000",
		"GATEWAY_MOCKPROVIDER_URL":    "http://mockprovider.durin-exec.svc.cluster.local:8080",
		"GATEWAY_UPSTREAM_TIMEOUT_MS": "5000",
		"GATEWAY_REQUIRE_PEER":        "true",
		"GATEWAY_EXEC_SCRIPTS_URL":    "http://exec-scripts.durin-exec.svc.cluster.local:8080",
		"GATEWAY_EXEC_CLI_URL":        "http://exec-cli.durin-exec.svc.cluster.local:8080",
		"GATEWAY_EXEC_EGRESS_URL":     "http://exec-egress.durin-exec.svc.cluster.local:8080",
		"GATEWAY_EXEC_TIMEOUT_MS":     "15000",
		"MODELROUTER_MODE":            "fake", "MODELROUTER_TIMEOUT_MS": "60000",
		"MODELROUTER_PRIMARY": "lmstudio", "MODELROUTER_SECONDARY": "anthropic",
		"MODELROUTER_PRIMARY_TOKENS_PER_MINUTE": "20000",
		"MODELROUTER_FAKE_SCRIPTS_DIR":          filepath.Join(suite.dir, "no-scripts"), "MODELROUTER_FAKE_FAULTS": "",
		"MODELROUTER_ANTHROPIC_URL":         "https://api.anthropic.com",
		"MODELROUTER_ANTHROPIC_MODEL_LARGE": "claude-sonnet-5-5", "MODELROUTER_ANTHROPIC_MODEL_SMALL": "claude-haiku-5-5",
		"MODELROUTER_ANTHROPIC_PRICE_LARGE_IN": "2", "MODELROUTER_ANTHROPIC_PRICE_LARGE_OUT": "10",
		"MODELROUTER_ANTHROPIC_PRICE_SMALL_IN": "0.10", "MODELROUTER_ANTHROPIC_PRICE_SMALL_OUT": "0.50",
		"MODELROUTER_LMSTUDIO_URL":   "http://host.docker.internal:1234/v1",
		"MODELROUTER_LMSTUDIO_MODEL": "qwen/qwen3-30b-a3b-2507",
		"TEMPORAL_ADDRESS":           "127.0.0.1:1", "TEMPORAL_NAMESPACE": "durin",
		"TEMPORAL_TASK_QUEUE": "durin-refunds", "TEMPORAL_SPAWN_TIMEOUT_MS": "900000",
		"ORCHESTRATION_AGENT_GATEWAY_URL": "http://durin.durin-system.svc.cluster.local:8081",
		"ORCHESTRATION_AGENT_IMAGE_TAG":   "dev",
	} {
		suite.T().Setenv(key, value)
	}
	suite.metrics = obs.NewMetrics()
	suite.req = contracts.ModelRequest{
		AgentID:   "gateway-fixture-validator",
		Role:      "validator",
		Tier:      contracts.TierSmall,
		MaxTokens: 1024,
		Messages:  []contracts.Message{{Role: contracts.MessageRoleUser, Content: "go"}},
		Tools:     []contracts.ToolSpec{},
	}
}

func (suite *ClientsTestSuite) TearDownTest() {
	viper.Reset()
}

// clients loads the config as main does and returns the client wiring as a func for the panic asserts.
func (suite *ClientsTestSuite) clients(out **Clients) func() {
	return func() {
		config.LoadBaseConfig()
		config.LoadGatewayConfig()
		config.LoadModelRouterConfig()
		config.LoadOrchestrationConfig()
		log.Setup()
		suite.logs = &bytes.Buffer{}
		log.Log.SetOutput(suite.logs)
		policy, err := gateway.LoadPolicy(config.Gateway().PolicyFile())
		suite.Require().NoError(err)
		toolExecutors := gateway.NewPolicies(policy, time.Now).ToolExecutors()
		*out = initializeClients(config.Gateway(), config.ModelRouter(), config.Orchestration(), toolExecutors,
			suite.metrics)
	}
}

func (suite *ClientsTestSuite) TestRealOrchestratorWired() {
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	_, ok := clients.Orchestrator.(*orchestrator.Orchestrator)
	suite.True(ok, "the real Temporal orchestrator, not the stand-in and not nil")
	suite.NotNil(clients.Temporal, "built lazily, with no Temporal at 127.0.0.1:1")
	suite.NotNil(clients.Launcher)
}

func (suite *ClientsTestSuite) TestLauncherHasItsOwnKubernetesClientWithAFifteenSecondTimeout() {
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	reviewer, ok := clients.TokenReviewer.(*k8s.TokenReviewer)
	suite.Require().True(ok, "the real TokenReview client")
	suite.Require().NotNil(clients.Launcher)
	suite.NotSame(reviewer.Client(), clients.Launcher.Client(), "the launcher never shares the TokenReview client")
	suite.Equal(15*time.Second, clients.Launcher.Client().Timeout())
	suite.Equal(2000*time.Millisecond, reviewer.Client().Timeout(), "GATEWAY_TOKENREVIEW_TIMEOUT_MS still applies")
}

// TestFinishCountsAnAgentTheGatewayForgotAsEnded runs the real Finish over the real gateway service, so
// the gateway's unknown-agent text and the activity's match of it cannot drift apart.
func (suite *ClientsTestSuite) TestFinishCountsAnAgentTheGatewayForgotAsEnded() {
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))
	services := initializeServices(config.Gateway(), config.Orchestration(), clients,
		initializeRepositories(config.Gateway()), suite.metrics)
	suite.Error(services.Gateway.EndGrant(context.Background(), "refund-user-a-order-2-resolution-1"),
		"the gateway knows no such agent")
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	env.RegisterActivity(services.Activities)

	_, err := env.ExecuteActivity(services.Activities.Finish, activities.FinishInput{Outcome: obs.WorkflowCompleted,
		Agents: []activities.FinishAgent{{AgentID: "refund-user-a-order-2-resolution-1",
			EndsOn: contracts.EndsOnRefundSettled}}})

	suite.NoError(err)
	suite.Contains(suite.logs.String(), "grant of refund-user-a-order-2-resolution-1 already gone, counted as ended")
}

func (suite *ClientsTestSuite) TestRealRouterWired() {
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	router, ok := clients.Router.(*modelrouter.Router)
	suite.Require().True(ok, "the real router, not the stand-in")
	resp, err := router.Complete(context.Background(), suite.req)
	suite.Require().NoError(err)
	suite.Equal("fake", resp.Provider)
	suite.Equal("fake-small", resp.Model)
	suite.Equal("fake reply provider=fake model=fake-small", resp.Message.Content)
	suite.Equal(contracts.Usage{TokensIn: 120, TokensOut: 130}, resp.Usage)
}

func (suite *ClientsTestSuite) TestBadRouterConfigFailsBoot() {
	suite.T().Setenv("MODELROUTER_MODE", "bogus")
	var clients *Clients

	suite.PanicsWithValue(`modelrouter: MODELROUTER_MODE is "bogus", want one of [default fake]`,
		suite.clients(&clients))
}

func (suite *ClientsTestSuite) TestFakeModeFallsOverToItsFallbackTwinOnAFault() {
	suite.T().Setenv("MODELROUTER_FAKE_FAULTS", "gateway-fixture-validator=outage")
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	resp, err := clients.Router.Complete(context.Background(), suite.req)

	suite.Require().NoError(err)
	suite.Equal("fake-secondary", resp.Provider)
	suite.Contains(suite.logs.String(), "model provider failed: provider=fake kind=unavailable")
}

func (suite *ClientsTestSuite) TestAnthropicGetsConfiguredModelsPricesAndSharedKey() {
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("x-api-key"))
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1000000,"output_tokens":1000000}}`))
	}))
	defer server.Close()
	suite.T().Setenv("MODELROUTER_MODE", "default")
	suite.T().Setenv("MODELROUTER_PRIMARY", "anthropic")
	suite.T().Setenv("MODELROUTER_SECONDARY", "lmstudio")
	suite.T().Setenv("MODELROUTER_PRIMARY_TOKENS_PER_MINUTE", "0")
	suite.T().Setenv("MODELROUTER_ANTHROPIC_URL", server.URL)
	suite.T().Setenv("MODELROUTER_ANTHROPIC_PRICE_LARGE_IN", "3")
	suite.T().Setenv("MODELROUTER_ANTHROPIC_PRICE_LARGE_OUT", "15")
	suite.T().Setenv("MODELROUTER_ANTHROPIC_PRICE_SMALL_IN", "0.25")
	suite.T().Setenv("MODELROUTER_ANTHROPIC_PRICE_SMALL_OUT", "1.25")
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	small, err := clients.Router.Complete(context.Background(), suite.req)
	suite.Require().NoError(err)
	suite.req.Tier = contracts.TierLarge
	large, err := clients.Router.Complete(context.Background(), suite.req)
	suite.Require().NoError(err)

	suite.Equal("claude-haiku-5-5", small.Model)
	suite.InDelta(1.50, small.Usage.CostUSD, 1e-12)
	suite.Equal("claude-sonnet-5-5", large.Model)
	suite.InDelta(18.0, large.Usage.CostUSD, 1e-12)
	suite.Equal([]string{"canary-anthropic-key-77aa", "canary-anthropic-key-77aa"}, keys)
}

// modelStub answers like an Anthropic or an OpenAI-compatible server, whichever path is asked, and
// counts the calls per path.
func (suite *ClientsTestSuite) modelStub(hits map[string]int, mu *sync.Mutex) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			_, _ = rw.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"local"}}],` +
				`"usage":{"prompt_tokens":300,"completion_tokens":200}}`))
			return
		}
		_, _ = rw.Write([]byte(`{"content":[{"type":"text","text":"cloud"}],"usage":{"input_tokens":300,"output_tokens":200}}`))
	}))
	suite.T().Cleanup(server.Close)
	return server
}

func (suite *ClientsTestSuite) defaultMode(primary, secondary, limit string) map[string]int {
	hits := map[string]int{}
	server := suite.modelStub(hits, &sync.Mutex{})
	suite.T().Setenv("MODELROUTER_MODE", "default")
	suite.T().Setenv("MODELROUTER_PRIMARY", primary)
	suite.T().Setenv("MODELROUTER_SECONDARY", secondary)
	suite.T().Setenv("MODELROUTER_PRIMARY_TOKENS_PER_MINUTE", limit)
	suite.T().Setenv("MODELROUTER_ANTHROPIC_URL", server.URL)
	suite.T().Setenv("MODELROUTER_LMSTUDIO_URL", server.URL+"/v1")
	return hits
}

func (suite *ClientsTestSuite) servedBy(clients *Clients, calls int) []string {
	var providers []string
	for i := 0; i < calls; i++ {
		resp, err := clients.Router.Complete(context.Background(), suite.req)
		suite.Require().NoError(err)
		providers = append(providers, resp.Provider)
	}
	return providers
}

func (suite *ClientsTestSuite) TestDefaultModeSendsThePrimaryItsLimitThenTheSecondary() {
	suite.defaultMode("lmstudio", "anthropic", "900")
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	// Each served call is 500 tokens, so the primary has room for two calls in the minute.
	suite.Equal([]string{"lmstudio", "lmstudio", "anthropic", "anthropic"}, suite.servedBy(clients, 4))
}

func (suite *ClientsTestSuite) TestDefaultModeProvidersSwapWithTheConfig() {
	suite.defaultMode("anthropic", "lmstudio", "900")
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	suite.Equal([]string{"anthropic", "anthropic", "lmstudio", "lmstudio"}, suite.servedBy(clients, 4))
}

func (suite *ClientsTestSuite) TestDefaultModeWithALimitOfZeroKeepsEveryCallOnThePrimary() {
	suite.defaultMode("lmstudio", "anthropic", "0")
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	suite.Equal([]string{"lmstudio", "lmstudio", "lmstudio", "lmstudio"}, suite.servedBy(clients, 4))
}

func (suite *ClientsTestSuite) TestDefaultModeNeverBuildsAFake() {
	for key, value := range map[string]string{"MODELROUTER_PRIMARY": "fake", "MODELROUTER_SECONDARY": "fake-secondary"} {
		suite.defaultMode("lmstudio", "anthropic", "20000")
		suite.T().Setenv(key, value)
		var clients *Clients

		suite.PanicsWithValue(`modelrouter: `+key+` names provider "`+value+`", want one of [lmstudio anthropic]`,
			suite.clients(&clients), key)
	}
}

func (suite *ClientsTestSuite) TestUnknownOrMissingPrimaryFailsBoot() {
	suite.defaultMode("openai", "anthropic", "20000")
	var clients *Clients

	suite.PanicsWithValue(`modelrouter: MODELROUTER_PRIMARY names provider "openai", want one of [lmstudio anthropic]`,
		suite.clients(&clients))
}

func (suite *ClientsTestSuite) TestSamePrimaryAndSecondaryFailsBoot() {
	suite.defaultMode("lmstudio", "LMStudio", "20000")
	var clients *Clients

	suite.PanicsWithValue(`modelrouter: MODELROUTER_PRIMARY and MODELROUTER_SECONDARY both name "lmstudio"`,
		suite.clients(&clients))
}

func (suite *ClientsTestSuite) TestFakeModeRefusedOutsideLocalAndTest() {
	for _, environment := range []string{"production", "staging", "Local"} {
		suite.T().Setenv("APP_ENVIRONMENT", environment)
		var clients *Clients

		suite.PanicsWithValue(`modelrouter: MODELROUTER_MODE fake is refused in environment "`+environment+
			`", it is for local and test only`, suite.clients(&clients), environment)
	}
}

func (suite *ClientsTestSuite) TestMalformedFaultFailsBoot() {
	for value, want := range map[string]string{
		"gateway-fixture-cap":      `modelrouter: MODELROUTER_FAKE_FAULTS entry "gateway-fixture-cap" is not <agent_id>=<kind>`,
		"=outage":                  `modelrouter: MODELROUTER_FAKE_FAULTS entry "=outage" is not <agent_id>=<kind>`,
		"gateway-fixture-cap=boom": `modelrouter: MODELROUTER_FAKE_FAULTS kind "boom" is not rate_limit, outage or all`,
		"a=outage,a=rate_limit":    `modelrouter: MODELROUTER_FAKE_FAULTS names agent "a" twice`,
	} {
		suite.T().Setenv("MODELROUTER_FAKE_FAULTS", value)
		var clients *Clients

		suite.PanicsWithValue(want, suite.clients(&clients), value)
	}
}

func (suite *ClientsTestSuite) TestFaultsRefusedInProduction() {
	suite.T().Setenv("MODELROUTER_FAKE_FAULTS", "gateway-fixture-cap=outage")
	for _, environment := range []string{"production", "Production", "staging", " local", "TEST"} {
		for _, chain := range []string{"fake", "default"} {
			suite.T().Setenv("APP_ENVIRONMENT", environment)
			suite.T().Setenv("MODELROUTER_MODE", chain)
			var clients *Clients

			suite.PanicsWithValue(`modelrouter: MODELROUTER_FAKE_FAULTS is set in APP_ENVIRONMENT "`+environment+
				`", allowed only in local or test`, suite.clients(&clients), environment+" "+chain)
		}
	}
	for _, environment := range []string{"local", "test"} {
		suite.T().Setenv("APP_ENVIRONMENT", environment)
		var clients *Clients

		suite.NotPanics(suite.clients(&clients), environment)
	}
}

func (suite *ClientsTestSuite) TestBadFakeScriptFailsBootOnlyInFakeMode() {
	scripts := filepath.Join(suite.dir, "scripts")
	suite.Require().NoError(os.Mkdir(scripts, 0o700))
	suite.Require().NoError(os.WriteFile(filepath.Join(scripts, "refund.yaml"), []byte("turns:\n  - surprise: 1\n"), 0o600))
	suite.T().Setenv("MODELROUTER_FAKE_SCRIPTS_DIR", scripts)
	var clients *Clients

	suite.Panics(suite.clients(&clients))

	suite.T().Setenv("MODELROUTER_MODE", "default")
	suite.NotPanics(suite.clients(&clients))
}

// execStub is an httptest execd that counts its run calls and answers one fixed jq result.
func (suite *ClientsTestSuite) execStub(hits *int, mu *sync.Mutex) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if r.Method == http.MethodPost && r.URL.Path == "/v1/run" {
			*hits++
		}
		mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(`{"success":true,"data":{"ok":true,"exit_code":0,"stdout":"[\"pm-a-card\"]\n","stderr":""}}`))
	}))
}

func (suite *ClientsTestSuite) jqRequest() contracts.ExecRequest {
	return contracts.ExecRequest{AgentID: "tools-fixture-resolution", WorkflowID: "refund-user-a-order-601", Tool: gateway.ToolJQ,
		Args: map[string]interface{}{"filter": ".", "input": "[]", "user_id": "user-a"}, Credentials: map[string]string{}}
}

func (suite *ClientsTestSuite) TestRealExecutorClientWired() {
	var mu sync.Mutex
	hits := 0
	server := suite.execStub(&hits, &mu)
	defer server.Close()
	suite.T().Setenv("GATEWAY_EXEC_CLI_URL", server.URL)
	var clients *Clients
	suite.Require().NotPanics(suite.clients(&clients))

	result, err := clients.RunTool(context.Background(), "user-a", suite.jqRequest())

	suite.Require().NoError(err)
	suite.Equal(contracts.ToolResult{OK: true, Fields: map[string]interface{}{"exit_code": 0, "stdout": "[\"pm-a-card\"]\n",
		"stderr": ""}}, result)
	mu.Lock()
	suite.Equal(1, hits)
	mu.Unlock()
}

// TestMissingExecutorURLFailsBoot sets each executor URL to a blank or bad value by env, which wins over any
// config.yaml the search path finds, so the constructor check is what fails boot. The unset key panic ("Missing key") is ConfigGatewayTestSuite's, which isolates config.yaml.
func (suite *ClientsTestSuite) TestMissingExecutorURLFailsBoot() {
	firstTool := map[string]string{"GATEWAY_EXEC_SCRIPTS_URL": "exec-scripts for tool node",
		"GATEWAY_EXEC_CLI_URL": "exec-cli for tool bash", "GATEWAY_EXEC_EGRESS_URL": "exec-egress for tool curl"}
	for key, named := range firstTool {
		value := os.Getenv(key)
		for _, bad := range []string{" ", "exec-cli:8080", "ftp://exec-cli", "http://"} {
			suite.T().Setenv(key, bad)
			var clients *Clients

			suite.PanicsWithValue("gateway: executor "+named+" has no http URL", suite.clients(&clients),
				key+"="+bad)
		}
		suite.T().Setenv(key, value)
	}
}

func TestClientsTestSuite(t *testing.T) {
	suite.Run(t, new(ClientsTestSuite))
}
