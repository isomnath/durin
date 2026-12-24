package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type ConfigModelRouterTestSuite struct {
	suite.Suite
	originalSearchPaths []string
	configDir           string
	routerEnv           map[string]string
}

func (suite *ConfigModelRouterTestSuite) SetupTest() {
	viper.Reset()
	suite.originalSearchPaths = configSearchPaths
	suite.configDir = suite.T().TempDir()
	configSearchPaths = []string{suite.configDir}

	suite.routerEnv = map[string]string{
		modelRouterMode:                "default",
		modelRouterPrimary:             "lmstudio",
		modelRouterSecondary:           "anthropic",
		modelRouterPrimaryTokensPerMin: "60000",
		modelRouterTimeoutMS:           "60000",
		modelRouterFakeScriptsDir:      "/etc/durin-fake-scripts",
		modelRouterAnthropicURL:        "https://api.anthropic.com",
		modelRouterAnthropicModelLarge: "claude-sonnet-5-5",
		modelRouterAnthropicModelSmall: "claude-haiku-5-5",
		modelRouterPriceLargeIn:        "2",
		modelRouterPriceLargeOut:       "10",
		modelRouterPriceSmallIn:        "0.10",
		modelRouterPriceSmallOut:       "0.50",
		modelRouterLMStudioURL:         "http://host.docker.internal:1234/v1",
		modelRouterLMStudioModel:       "qwen/qwen3-30b-a3b-2507",
	}
	for key := range suite.routerEnv {
		suite.T().Setenv(key, "")
	}
	suite.T().Setenv(modelRouterFakeFaults, "")
	viper.AutomaticEnv()
}

func (suite *ConfigModelRouterTestSuite) TearDownTest() {
	configSearchPaths = suite.originalSearchPaths
	viper.Reset()
}

func (suite *ConfigModelRouterTestSuite) setEnvExcept(skip string) {
	for key, value := range suite.routerEnv {
		if key != skip {
			suite.T().Setenv(key, value)
		}
	}
}

func (suite *ConfigModelRouterTestSuite) assertSampleValues(cfg *ModelRouterConfig) {
	suite.Equal("default", cfg.Mode())
	suite.Equal("lmstudio", cfg.Primary())
	suite.Equal("anthropic", cfg.Secondary())
	suite.Equal(60000, cfg.PrimaryTokensPerMinute())
	suite.Equal(60*time.Second, cfg.AttemptTimeout())
	suite.Equal("/etc/durin-fake-scripts", cfg.FakeScriptsDir())
	suite.Equal("https://api.anthropic.com", cfg.AnthropicURL())
	suite.Equal("claude-sonnet-5-5", cfg.AnthropicModelLarge())
	suite.Equal("claude-haiku-5-5", cfg.AnthropicModelSmall())
	suite.Equal(2.0, cfg.AnthropicPriceLargeIn())
	suite.Equal(10.0, cfg.AnthropicPriceLargeOut())
	suite.Equal(0.10, cfg.AnthropicPriceSmallIn())
	suite.Equal(0.50, cfg.AnthropicPriceSmallOut())
	suite.Equal("http://host.docker.internal:1234/v1", cfg.LMStudioURL())
	suite.Equal("qwen/qwen3-30b-a3b-2507", cfg.LMStudioModel())
}

func (suite *ConfigModelRouterTestSuite) TestLoadsEveryValue() {
	suite.setEnvExcept("")
	suite.T().Setenv(modelRouterFakeFaults, "gateway-fixture-resolution=rate_limit,gateway-fixture-cap=outage")

	LoadModelRouterConfig()

	suite.assertSampleValues(ModelRouter())
	suite.Equal("gateway-fixture-resolution=rate_limit,gateway-fixture-cap=outage", ModelRouter().FakeFaults())
}

func (suite *ConfigModelRouterTestSuite) TestLoadsEveryValueFromConfigFile() {
	content := ""
	for key, value := range suite.routerEnv {
		content += key + ": \"" + value + "\"\n"
	}
	suite.Require().NoError(os.WriteFile(filepath.Join(suite.configDir, "config.yaml"), []byte(content), 0o600))
	viper.SetConfigName(configFileName)
	viper.SetConfigType(configFileType)
	viper.AddConfigPath(suite.configDir)
	suite.Require().NoError(viper.ReadInConfig())

	LoadModelRouterConfig()

	suite.assertSampleValues(ModelRouter())
	suite.Equal("", ModelRouter().FakeFaults())
}

func (suite *ConfigModelRouterTestSuite) TestSampleConfigCarriesEveryModelRouterKeyWithFaultsEmpty() {
	viper.SetConfigFile(filepath.Join("..", "config.sample.yaml"))
	suite.Require().NoError(viper.ReadInConfig())

	LoadModelRouterConfig()

	suite.assertSampleValues(ModelRouter())
	suite.Equal("", ModelRouter().FakeFaults())
}

func (suite *ConfigModelRouterTestSuite) TestPanicsOnEachMissingRequiredKey() {
	for key := range suite.routerEnv {
		if key == modelRouterSecondary {
			continue
		}
		for k := range suite.routerEnv {
			suite.T().Setenv(k, "")
		}
		suite.setEnvExcept(key)

		suite.PanicsWithValue("Missing key: "+key, LoadModelRouterConfig, key)
	}
}

func (suite *ConfigModelRouterTestSuite) TestFaultsAreOptional() {
	suite.setEnvExcept("")

	suite.NotPanics(LoadModelRouterConfig)
	suite.Equal("", ModelRouter().FakeFaults())
}

func (suite *ConfigModelRouterTestSuite) TestPanicsOnEachBadPrice() {
	for _, key := range []string{modelRouterPriceLargeIn, modelRouterPriceLargeOut, modelRouterPriceSmallIn,
		modelRouterPriceSmallOut} {
		for _, bad := range []string{"two", "1,5", "-1", "NaN", "Inf"} {
			suite.setEnvExcept("")
			suite.T().Setenv(key, bad)

			suite.PanicsWithValue("Invalid price for key "+key+": want a non-negative number of USD per million tokens",
				LoadModelRouterConfig, key+"="+bad)
		}
	}
}

func (suite *ConfigModelRouterTestSuite) TestPanicsOnNonPositiveTimeout() {
	for _, bad := range []string{"0", "-1", "abc", "1.5", "60s"} {
		suite.setEnvExcept("")
		suite.T().Setenv(modelRouterTimeoutMS, bad)

		suite.PanicsWithValue("Invalid timeout for key "+modelRouterTimeoutMS+": want a positive whole number of milliseconds",
			LoadModelRouterConfig, bad)
	}

	suite.setEnvExcept("")
	suite.T().Setenv(modelRouterTimeoutMS, " 1500 ")
	LoadModelRouterConfig()
	suite.Equal(1500*time.Millisecond, ModelRouter().AttemptTimeout())
}

func (suite *ConfigModelRouterTestSuite) TestModeAndProviderNamesAreTrimmedAndLowered() {
	suite.setEnvExcept("")
	suite.T().Setenv(modelRouterMode, " Fake ")
	suite.T().Setenv(modelRouterPrimary, " Anthropic")
	suite.T().Setenv(modelRouterSecondary, "LMStudio ")

	LoadModelRouterConfig()

	suite.Equal("fake", ModelRouter().Mode())
	suite.Equal("anthropic", ModelRouter().Primary())
	suite.Equal("lmstudio", ModelRouter().Secondary())
}

func (suite *ConfigModelRouterTestSuite) TestSecondaryIsOptional() {
	suite.setEnvExcept("")
	suite.T().Setenv(modelRouterSecondary, "")

	suite.NotPanics(LoadModelRouterConfig)

	suite.Equal("", ModelRouter().Secondary())
}

func (suite *ConfigModelRouterTestSuite) TestTokenLimitMustBeAWholeNumberOfZeroOrMore() {
	for _, bad := range []string{"-1", "20k", "1.5", "twenty"} {
		suite.setEnvExcept("")
		suite.T().Setenv(modelRouterPrimaryTokensPerMin, bad)
		suite.Panics(LoadModelRouterConfig, bad)
	}

	suite.setEnvExcept("")
	suite.T().Setenv(modelRouterPrimaryTokensPerMin, " 0 ")
	LoadModelRouterConfig()
	suite.Equal(0, ModelRouter().PrimaryTokensPerMinute(), "zero means no limit")
}

func TestConfigModelRouterTestSuite(t *testing.T) {
	suite.Run(t, new(ConfigModelRouterTestSuite))
}
