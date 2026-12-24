package dependencies_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/dependencies"
	"github.com/isomnath/durin/log"
)

type DependenciesTestSuite struct {
	suite.Suite
	logs *bytes.Buffer
}

// SetupTest sets every base, gateway, model router and orchestration key by env, over the real policy
// file and a temporary secrets file, in fake mode.
func (suite *DependenciesTestSuite) SetupTest() {
	viper.Reset()
	dir := suite.T().TempDir()
	secretsFile := filepath.Join(dir, "secrets.yaml")
	suite.Require().NoError(os.WriteFile(secretsFile,
		[]byte("MOCKPROVIDER_API_KEY: \"canary-mockprovider-key-0f9e\"\nANTHROPIC_API_KEY: \"canary-anthropic-key-77aa\"\n"), 0o600))
	policyFile, err := filepath.Abs(filepath.Join("..", "policy", "policy.yaml"))
	suite.Require().NoError(err)
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "info",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT":    "9090",
		"GATEWAY_POLICY_FILE": policyFile, "GATEWAY_SECRETS_FILE": secretsFile,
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
		"MODELROUTER_FAKE_SCRIPTS_DIR":          filepath.Join(dir, "no-scripts"), "MODELROUTER_FAKE_FAULTS": "",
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
}

func (suite *DependenciesTestSuite) TearDownTest() {
	viper.Reset()
}

// boot loads the config as main does and returns the dependency wiring as a func for the panic asserts.
func (suite *DependenciesTestSuite) boot(environment string) func() {
	suite.T().Setenv("APP_ENVIRONMENT", environment)
	config.LoadBaseConfig()
	config.LoadGatewayConfig()
	config.LoadModelRouterConfig()
	config.LoadOrchestrationConfig()
	log.Setup()
	suite.logs = &bytes.Buffer{}
	log.Log.SetOutput(suite.logs)
	return func() { dependencies.InitializeDependencies() }
}

func (suite *DependenciesTestSuite) TestBootInAnyEnvironmentInDefaultMode() {
	suite.T().Setenv("MODELROUTER_MODE", "default")
	for _, environment := range []string{"production", "staging"} {
		suite.NotPanics(suite.boot(environment), environment)
	}
}

func (suite *DependenciesTestSuite) TestBootPanicsWhenKubernetesURLIsNotHTTPS() {
	suite.T().Setenv("GATEWAY_KUBERNETES_URL", "http://kubernetes.default.svc")

	suite.PanicsWithValue(`k8s: GATEWAY_KUBERNETES_URL "http://kubernetes.default.svc" is not an https URL with a host`,
		suite.boot("test"))
}

func TestDependenciesTestSuite(t *testing.T) {
	suite.Run(t, new(DependenciesTestSuite))
}
