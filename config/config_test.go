package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type ConfigTestSuite struct {
	suite.Suite
	originalSearchPaths []string
	configDir           string
	baseEnv             map[string]string
}

func (suite *ConfigTestSuite) SetupTest() {
	viper.Reset()
	// Point the file search at an empty temp dir so a real config.yaml at the repo root
	// never changes what the suite sees.
	suite.originalSearchPaths = configSearchPaths
	suite.configDir = suite.T().TempDir()
	configSearchPaths = []string{suite.configDir}

	suite.baseEnv = map[string]string{
		appName:               "durin",
		appVersion:            "0.0.1",
		appEnvironment:        "test",
		appLogLevel:           "debug",
		appHealthCheckAPIPath: "/ping",
		appAPIPort:            "8080",
		appGatewayPort:        "8081",
		appMetricsPort:        "9090",
	}
	// Empty env values count as unset in viper. This also restores any outer values afterwards.
	for key := range suite.baseEnv {
		suite.T().Setenv(key, "")
	}
}

func (suite *ConfigTestSuite) TearDownTest() {
	configSearchPaths = suite.originalSearchPaths
	viper.Reset()
}

func (suite *ConfigTestSuite) setEnvExcept(skip string) {
	for key, value := range suite.baseEnv {
		if key != skip {
			suite.T().Setenv(key, value)
		}
	}
}

func (suite *ConfigTestSuite) assertBaseValues(environment string, apiPort int) {
	suite.Equal("durin", GetAppName())
	suite.Equal("0.0.1", GetAppVersion())
	suite.Equal(environment, GetAppEnvironment())
	suite.Equal("debug", GetAppLogLevel())
	suite.Equal("/ping", GetAppHealthCheckAPIPath())
	suite.Equal(apiPort, GetAppAPIPort())
	suite.Equal(8081, GetAppGatewayPort())
	suite.Equal(9090, GetAppMetricsPort())
}

func (suite *ConfigTestSuite) TestLoadBaseConfigLoadsEveryKeyFromEnvironment() {
	suite.setEnvExcept("")

	LoadBaseConfig()

	suite.assertBaseValues("test", 8080)
}

func (suite *ConfigTestSuite) TestLoadBaseConfigLoadsEveryKeyFromConfigFile() {
	content := "APP_NAME: durin\n" +
		"APP_VERSION: 0.0.1\n" +
		"APP_ENVIRONMENT: file\n" +
		"APP_LOG_LEVEL: debug\n" +
		"APP_HEALTH_CHECK_API_PATH: /ping\n" +
		"APP_API_PORT: 8080\n" +
		"APP_GATEWAY_PORT: 8081\n" +
		"APP_METRICS_PORT: 9090\n"
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.configDir, "config.yaml"), []byte(content), 0o600))

	LoadBaseConfig()

	suite.assertBaseValues("file", 8080)
}

func (suite *ConfigTestSuite) TestLoadBaseConfigEnvironmentOverridesConfigFile() {
	content := "APP_ENVIRONMENT: file\nAPP_API_PORT: 7000\n"
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.configDir, "config.yaml"), []byte(content), 0o600))
	suite.setEnvExcept("")

	LoadBaseConfig()

	suite.assertBaseValues("test", 8080)
}

func (suite *ConfigTestSuite) TestLoadBaseConfigPanicsOnEachMissingRequiredKey() {
	for key := range suite.baseEnv {
		viper.Reset()
		for k := range suite.baseEnv {
			suite.T().Setenv(k, "")
		}
		suite.setEnvExcept(key)

		suite.PanicsWithValue("Missing key: "+key, LoadBaseConfig, key)
	}
}

func (suite *ConfigTestSuite) TestGettersReadTypedValuesFromEnvironment() {
	viper.AutomaticEnv()
	suite.T().Setenv("DURIN_TEST_STRING", "value")
	suite.T().Setenv("DURIN_TEST_INT", "42")

	suite.Equal("value", getString("DURIN_TEST_STRING", true))
	suite.Equal(42, getInt("DURIN_TEST_INT", true))
}

func (suite *ConfigTestSuite) TestOptionalGettersReturnZeroValueWithoutPanicWhenKeyMissing() {
	viper.AutomaticEnv()

	suite.NotPanics(func() {
		suite.Equal("", getString("DURIN_TEST_ABSENT", false))
		suite.Equal(0, getInt("DURIN_TEST_ABSENT", false))
	})
}

func (suite *ConfigTestSuite) TestCheckKeyPanicsWithMissingKeyMessage() {
	viper.AutomaticEnv()

	suite.PanicsWithValue("Missing key: DURIN_TEST_ABSENT", func() { checkKey("DURIN_TEST_ABSENT") })
}

func TestConfigTestSuite(t *testing.T) {
	suite.Run(t, new(ConfigTestSuite))
}
