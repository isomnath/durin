package config

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type ConfigOrchestrationTestSuite struct {
	suite.Suite
	originalSearchPaths []string
	orchestrationEnv    map[string]string
}

// SetupTest points the config search at an empty directory and clears every orchestration key, so
// only the env each test sets counts.
func (suite *ConfigOrchestrationTestSuite) SetupTest() {
	viper.Reset()
	suite.originalSearchPaths = configSearchPaths
	configSearchPaths = []string{suite.T().TempDir()}

	suite.orchestrationEnv = map[string]string{
		temporalAddress:              "temporal.durin-system.svc.cluster.local:7233",
		temporalNamespace:            "durin",
		temporalTaskQueue:            "durin-refunds",
		temporalSpawnTimeoutMS:       "900000",
		orchestrationAgentGatewayURL: "http://durin.durin-system.svc.cluster.local:8081",
		orchestrationAgentImageTag:   "dev",
	}
	for key := range suite.orchestrationEnv {
		suite.T().Setenv(key, "")
	}
	viper.AutomaticEnv()
}

func (suite *ConfigOrchestrationTestSuite) TearDownTest() {
	configSearchPaths = suite.originalSearchPaths
	viper.Reset()
}

func (suite *ConfigOrchestrationTestSuite) setEnvExcept(skip string) {
	for key, value := range suite.orchestrationEnv {
		if key != skip {
			suite.T().Setenv(key, value)
		}
	}
}

func (suite *ConfigOrchestrationTestSuite) assertSampleValues(cfg *OrchestrationConfig) {
	suite.Equal("temporal.durin-system.svc.cluster.local:7233", cfg.TemporalAddress())
	suite.Equal("durin", cfg.TemporalNamespace())
	suite.Equal("durin-refunds", cfg.TemporalTaskQueue())
	suite.Equal(900*time.Second, cfg.SpawnTimeout())
	suite.Equal("http://durin.durin-system.svc.cluster.local:8081", cfg.AgentGatewayURL())
	suite.Equal("dev", cfg.AgentImageTag())
}

func (suite *ConfigOrchestrationTestSuite) TestLoadsEveryOrchestrationKey() {
	suite.setEnvExcept("")

	LoadOrchestrationConfig()

	suite.assertSampleValues(Orchestration())
}

func (suite *ConfigOrchestrationTestSuite) TestSampleConfigCarriesEveryOrchestrationKey() {
	viper.SetConfigFile(filepath.Join("..", "config.sample.yaml"))
	suite.Require().NoError(viper.ReadInConfig())

	LoadOrchestrationConfig()

	suite.assertSampleValues(Orchestration())
}

func (suite *ConfigOrchestrationTestSuite) TestPanicsOnMissingRequiredKey() {
	for key := range suite.orchestrationEnv {
		for k := range suite.orchestrationEnv {
			suite.T().Setenv(k, "")
		}
		suite.setEnvExcept(key)

		suite.PanicsWithValue("Missing key: "+key, LoadOrchestrationConfig, key)
	}
}

func (suite *ConfigOrchestrationTestSuite) TestPanicsOnNonPositiveTimeout() {
	for _, bad := range []string{"0", "-1", "abc", "1.5", "900s"} {
		suite.setEnvExcept("")
		suite.T().Setenv(temporalSpawnTimeoutMS, bad)

		suite.PanicsWithValue("Invalid timeout for key TEMPORAL_SPAWN_TIMEOUT_MS: want a positive whole number of milliseconds",
			LoadOrchestrationConfig, bad)
	}
}

func TestConfigOrchestrationTestSuite(t *testing.T) {
	suite.Run(t, new(ConfigOrchestrationTestSuite))
}

func (suite *ConfigOrchestrationTestSuite) TestMaxConcurrentRefundsDefaultsWhenAbsentOrNotPositive() {
	suite.setEnvExcept("")
	LoadOrchestrationConfig()
	suite.Equal(DefaultMaxConcurrentRefunds, Orchestration().MaxConcurrentRefunds())

	suite.T().Setenv(temporalMaxConcurrentRefunds, "-3")
	LoadOrchestrationConfig()
	suite.Equal(DefaultMaxConcurrentRefunds, Orchestration().MaxConcurrentRefunds())
}

func (suite *ConfigOrchestrationTestSuite) TestMaxConcurrentRefundsReadsTheKey() {
	suite.setEnvExcept("")
	suite.T().Setenv(temporalMaxConcurrentRefunds, "35")
	LoadOrchestrationConfig()

	suite.Equal(35, Orchestration().MaxConcurrentRefunds())
}
