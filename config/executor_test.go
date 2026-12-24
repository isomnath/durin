package config

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type ConfigExecutorTestSuite struct {
	suite.Suite
	originalSearchPaths []string
	executorEnv         map[string]string
}

func (suite *ConfigExecutorTestSuite) SetupTest() {
	viper.Reset()
	suite.originalSearchPaths = configSearchPaths
	configSearchPaths = []string{suite.T().TempDir()}

	suite.executorEnv = map[string]string{
		executorKind:             "exec-cli",
		executorWorkDir:          "/work",
		executorRunTimeoutMS:     "8000",
		executorOutputLimitBytes: "65536",
		executorMockProviderURL:  "http://mockprovider.durin-exec.svc.cluster.local:8080",
	}
	for key := range suite.executorEnv {
		suite.T().Setenv(key, "")
	}
	viper.AutomaticEnv()
}

func (suite *ConfigExecutorTestSuite) TearDownTest() {
	configSearchPaths = suite.originalSearchPaths
	viper.Reset()
}

func (suite *ConfigExecutorTestSuite) setEnvExcept(skip string) {
	for key, value := range suite.executorEnv {
		if key != skip {
			suite.T().Setenv(key, value)
		}
	}
}

func (suite *ConfigExecutorTestSuite) assertSampleValues(cfg *ExecutorConfig) {
	suite.Equal("exec-cli", cfg.Kind())
	suite.Equal("/work", cfg.WorkDir())
	suite.Equal(8*time.Second, cfg.RunTimeout())
	suite.Equal(65536, cfg.OutputLimitBytes())
	suite.Equal("http://mockprovider.durin-exec.svc.cluster.local:8080", cfg.MockProviderURL())
}

func (suite *ConfigExecutorTestSuite) TestLoadsEveryValue() {
	suite.setEnvExcept("")

	LoadExecutorConfig()

	suite.assertSampleValues(Executor())
}

func (suite *ConfigExecutorTestSuite) TestReceiptDirIsOptionalAndEmptyByDefault() {
	suite.T().Setenv(executorReceiptDir, "")
	suite.setEnvExcept("")

	LoadExecutorConfig()

	suite.Empty(Executor().ReceiptDir())
}

func (suite *ConfigExecutorTestSuite) TestReceiptDirIsReadWhenSet() {
	suite.setEnvExcept("")
	suite.T().Setenv(executorReceiptDir, "/receipts")

	LoadExecutorConfig()

	suite.Equal("/receipts", Executor().ReceiptDir())
}

func (suite *ConfigExecutorTestSuite) TestSampleConfigCarriesEveryExecutorKey() {
	viper.SetConfigFile(filepath.Join("..", "config.sample.yaml"))
	suite.Require().NoError(viper.ReadInConfig())

	LoadExecutorConfig()

	suite.assertSampleValues(Executor())
}

func (suite *ConfigExecutorTestSuite) TestPanicsOnEachMissingRequiredKey() {
	for key := range suite.executorEnv {
		for k := range suite.executorEnv {
			suite.T().Setenv(k, "")
		}
		suite.setEnvExcept(key)

		suite.PanicsWithValue("Missing key: "+key, LoadExecutorConfig, key)
	}
}

func (suite *ConfigExecutorTestSuite) TestPanicsOnBadRunTimeoutOrOutputLimit() {
	for _, key := range []string{executorRunTimeoutMS, executorOutputLimitBytes} {
		for _, bad := range []string{"0", "-1", "abc", "1.5", "8s"} {
			suite.setEnvExcept("")
			suite.T().Setenv(key, bad)

			suite.Panics(LoadExecutorConfig, key+"="+bad)
		}
	}
}

func TestConfigExecutorTestSuite(t *testing.T) {
	suite.Run(t, new(ConfigExecutorTestSuite))
}
