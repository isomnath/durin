package config

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

const canaryKey = "canary-mockprovider-key-0001"

type ConfigTestSuite struct {
	suite.Suite
	originalSearchPaths []string
	env                 map[string]string
}

func (suite *ConfigTestSuite) SetupTest() {
	viper.Reset()
	// Point the file search at an empty temp dir so a local config.yaml never changes what the suite sees.
	suite.originalSearchPaths = configSearchPaths
	configSearchPaths = []string{suite.T().TempDir()}

	suite.env = map[string]string{
		appName:               "mockprovider",
		appVersion:            "0.0.1",
		appEnvironment:        "test",
		appLogLevel:           "debug",
		appHealthCheckAPIPath: "/ping",
		appAPIPort:            "8080",
		mockProviderAPIKey:    canaryKey,
	}
	// Empty env values count as unset in viper. Setenv also restores outer values afterwards.
	for key := range suite.env {
		suite.T().Setenv(key, "")
	}
}

func (suite *ConfigTestSuite) TearDownTest() {
	configSearchPaths = suite.originalSearchPaths
	viper.Reset()
}

func (suite *ConfigTestSuite) setEnvExcept(skip string) {
	for key, value := range suite.env {
		if key != skip {
			suite.T().Setenv(key, value)
		}
	}
}

func (suite *ConfigTestSuite) TestLoadsEveryValue() {
	suite.setEnvExcept("")

	LoadBaseConfig()
	LoadProviderConfig()

	suite.Equal("mockprovider", GetAppName())
	suite.Equal("0.0.1", GetAppVersion())
	suite.Equal("test", GetAppEnvironment())
	suite.Equal("debug", GetAppLogLevel())
	suite.Equal("/ping", GetAppHealthCheckAPIPath())
	suite.Equal(8080, GetAppAPIPort())
	suite.Equal(canaryKey, GetAPIKey())
}

func (suite *ConfigTestSuite) TestPanicsOnMissingAPIKey() {
	suite.setEnvExcept(mockProviderAPIKey)
	LoadBaseConfig()

	suite.PanicsWithValue("Missing key: MOCKPROVIDER_API_KEY", func() { LoadProviderConfig() })
}

func TestConfigTestSuite(t *testing.T) {
	suite.Run(t, new(ConfigTestSuite))
}
