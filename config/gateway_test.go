package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type ConfigGatewayTestSuite struct {
	suite.Suite
	originalSearchPaths []string
	configDir           string
	gatewayEnv          map[string]string
}

func (suite *ConfigGatewayTestSuite) SetupTest() {
	viper.Reset()
	suite.originalSearchPaths = configSearchPaths
	suite.configDir = suite.T().TempDir()
	configSearchPaths = []string{suite.configDir}

	suite.gatewayEnv = map[string]string{
		gatewayPolicyFile:           "/etc/durin-policy/policy.yaml",
		gatewaySecretsFile:          "/etc/durin/secrets.yaml",
		gatewayTokenAudience:        "durin-gateway",
		gatewayAgentNamespace:       "durin-agents",
		gatewayKubernetesURL:        "https://kubernetes.default.svc",
		gatewayTokenReviewTimeoutMS: "2000",
		gatewayModelReserveTokens:   "1024",
		gatewayAuditRingSize:        "1000",
		gatewayMockProviderURL:      "http://mockprovider.durin-exec.svc.cluster.local:8080",
		gatewayUpstreamTimeoutMS:    "5000",
		gatewayExecScriptsURL:       "http://exec-scripts.durin-exec.svc.cluster.local:8080",
		gatewayExecCLIURL:           "http://exec-cli.durin-exec.svc.cluster.local:8080",
		gatewayExecEgressURL:        "http://exec-egress.durin-exec.svc.cluster.local:8080",
		gatewayExecTimeoutMS:        "30000",
	}
	for key := range suite.gatewayEnv {
		suite.T().Setenv(key, "")
	}
	suite.T().Setenv(gatewayRequirePeer, "")
	viper.AutomaticEnv()
}

func (suite *ConfigGatewayTestSuite) TearDownTest() {
	configSearchPaths = suite.originalSearchPaths
	viper.Reset()
}

func (suite *ConfigGatewayTestSuite) setEnvExcept(skip string) {
	for key, value := range suite.gatewayEnv {
		if key != skip {
			suite.T().Setenv(key, value)
		}
	}
}

func (suite *ConfigGatewayTestSuite) assertSampleValues(cfg *GatewayConfig) {
	suite.Equal("/etc/durin-policy/policy.yaml", cfg.PolicyFile())
	suite.Equal("/etc/durin/secrets.yaml", cfg.SecretsFile())
	suite.Equal("durin-gateway", cfg.TokenAudience())
	suite.Equal("durin-agents", cfg.AgentNamespace())
	suite.Equal("https://kubernetes.default.svc", cfg.KubernetesURL())
	suite.Equal(2*time.Second, cfg.TokenReviewTimeout())
	suite.Equal(1024, cfg.ModelReserveTokens())
	suite.Equal(1000, cfg.AuditRingSize())
	suite.Equal("http://mockprovider.durin-exec.svc.cluster.local:8080", cfg.MockProviderURL())
	suite.Equal(5*time.Second, cfg.UpstreamTimeout())
	suite.Equal("http://exec-scripts.durin-exec.svc.cluster.local:8080", cfg.ExecScriptsURL())
	suite.Equal("http://exec-cli.durin-exec.svc.cluster.local:8080", cfg.ExecCLIURL())
	suite.Equal("http://exec-egress.durin-exec.svc.cluster.local:8080", cfg.ExecEgressURL())
	suite.Equal(30*time.Second, cfg.ExecTimeout())
}

func (suite *ConfigGatewayTestSuite) TestLoadGatewayConfigLoadsEveryKeyFromEnvironment() {
	suite.setEnvExcept("")
	suite.T().Setenv(gatewayRequirePeer, "true")

	LoadGatewayConfig()

	suite.assertSampleValues(Gateway())
	suite.True(Gateway().RequirePeer())
}

func (suite *ConfigGatewayTestSuite) TestLoadGatewayConfigLoadsEveryKeyFromConfigFile() {
	content := ""
	for key, value := range suite.gatewayEnv {
		content += key + ": " + value + "\n"
	}
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.configDir, "config.yaml"), []byte(content), 0o600))
	viper.SetConfigName(configFileName)
	viper.SetConfigType(configFileType)
	viper.AddConfigPath(suite.configDir)
	suite.Require().NoError(viper.ReadInConfig())

	LoadGatewayConfig()

	suite.assertSampleValues(Gateway())
}

func (suite *ConfigGatewayTestSuite) TestSampleConfigCarriesEveryGatewayKey() {
	viper.SetConfigFile(filepath.Join("..", "config.sample.yaml"))
	suite.Require().NoError(viper.ReadInConfig())

	LoadGatewayConfig()

	suite.assertSampleValues(Gateway())
	suite.True(Gateway().RequirePeer())
}

func (suite *ConfigGatewayTestSuite) TestLoadGatewayConfigEnvironmentOverridesConfigFile() {
	content := gatewayModelReserveTokens + ": 7\n" + gatewayAgentNamespace + ": other\n"
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.configDir, "config.yaml"), []byte(content), 0o600))
	viper.SetConfigName(configFileName)
	viper.SetConfigType(configFileType)
	viper.AddConfigPath(suite.configDir)
	suite.Require().NoError(viper.ReadInConfig())
	suite.setEnvExcept("")

	LoadGatewayConfig()

	suite.assertSampleValues(Gateway())
}

func (suite *ConfigGatewayTestSuite) TestLoadGatewayConfigPanicsOnEachMissingRequiredKey() {
	for key := range suite.gatewayEnv {
		for k := range suite.gatewayEnv {
			suite.T().Setenv(k, "")
		}
		suite.setEnvExcept(key)

		suite.PanicsWithValue("Missing key: "+key, LoadGatewayConfig, key)
	}
}

func (suite *ConfigGatewayTestSuite) TestPanicsOnNonPositiveTimeout() {
	for _, key := range []string{gatewayTokenReviewTimeoutMS, gatewayUpstreamTimeoutMS, gatewayExecTimeoutMS} {
		for _, bad := range []string{"0", "-1", "abc", "1.5", "60s"} {
			suite.setEnvExcept("")
			suite.T().Setenv(key, bad)

			suite.PanicsWithValue("Invalid timeout for key "+key+": want a positive whole number of milliseconds",
				LoadGatewayConfig, key+"="+bad)
		}
	}

	suite.setEnvExcept("")
	suite.T().Setenv(gatewayTokenReviewTimeoutMS, " 1500 ")
	suite.T().Setenv(gatewayUpstreamTimeoutMS, " 2500 ")
	suite.T().Setenv(gatewayExecTimeoutMS, " 9000 ")
	LoadGatewayConfig()
	suite.Equal(1500*time.Millisecond, Gateway().TokenReviewTimeout())
	suite.Equal(2500*time.Millisecond, Gateway().UpstreamTimeout())
	suite.Equal(9*time.Second, Gateway().ExecTimeout())
}

func (suite *ConfigGatewayTestSuite) TestSampleExecTimeoutStaysAboveTheExecutorRunTimeout() {
	viper.SetConfigFile(filepath.Join("..", "config.sample.yaml"))
	suite.Require().NoError(viper.ReadInConfig())

	LoadGatewayConfig()

	suite.Greater(Gateway().ExecTimeout(), time.Duration(viper.GetInt("EXECUTOR_RUN_TIMEOUT_MS"))*time.Millisecond)
	suite.Less(Gateway().UpstreamTimeout(), Gateway().ExecTimeout())
}

func (suite *ConfigGatewayTestSuite) TestRequirePeerFalseLoadsFromEnvironment() {
	suite.setEnvExcept("")
	suite.T().Setenv(gatewayRequirePeer, "false")

	LoadGatewayConfig()

	suite.False(Gateway().RequirePeer())
}

func (suite *ConfigGatewayTestSuite) TestRequirePeerDefaultsToTrueWhenAbsent() {
	suite.setEnvExcept("")

	suite.NotPanics(LoadGatewayConfig)
	suite.True(Gateway().RequirePeer())
}

func (suite *ConfigGatewayTestSuite) TestRequirePeerFalseLoadsFromConfigFile() {
	content := gatewayRequirePeer + ": false\n"
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.configDir, "config.yaml"), []byte(content), 0o600))
	viper.SetConfigName(configFileName)
	viper.SetConfigType(configFileType)
	viper.AddConfigPath(suite.configDir)
	suite.Require().NoError(viper.ReadInConfig())
	suite.setEnvExcept("")

	LoadGatewayConfig()

	suite.False(Gateway().RequirePeer())
}

func TestConfigGatewayTestSuite(t *testing.T) {
	suite.Run(t, new(ConfigGatewayTestSuite))
}
