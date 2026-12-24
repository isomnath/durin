package config

import (
	"github.com/spf13/viper"
)

// BaseConfig holds the keys the mock provider process needs.
type BaseConfig struct {
	name               string
	version            string
	environment        string
	logLevel           string
	healthCheckAPIPath string
	apiPort            int
}

var baseConfig *BaseConfig

// configSearchPaths are walked for config.yaml. Only the working directory, so a run from
// mockprovider/ never picks up the main module's config.yaml one level up.
var configSearchPaths = []string{"./"}

// LoadBaseConfig reads config.yaml (optional) with environment overrides and loads the base keys.
// A missing required key panics, so the binary fails fast at boot.
func LoadBaseConfig() {
	viper.AutomaticEnv()
	viper.SetConfigName(configFileName)
	viper.SetConfigType(configFileType)
	for _, path := range configSearchPaths {
		viper.AddConfigPath(path)
	}
	// The file is optional: in kind and in the image every key comes from the environment.
	_ = viper.ReadInConfig()

	baseConfig = &BaseConfig{
		name:               getString(appName, true),
		version:            getString(appVersion, true),
		environment:        getString(appEnvironment, true),
		logLevel:           getString(appLogLevel, true),
		healthCheckAPIPath: getString(appHealthCheckAPIPath, true),
		apiPort:            getInt(appAPIPort, true),
	}
}

// GetAppName returns APP_NAME.
func GetAppName() string {
	return baseConfig.name
}

// GetAppVersion returns APP_VERSION.
func GetAppVersion() string {
	return baseConfig.version
}

// GetAppEnvironment returns APP_ENVIRONMENT.
func GetAppEnvironment() string {
	return baseConfig.environment
}

// GetAppLogLevel returns APP_LOG_LEVEL.
func GetAppLogLevel() string {
	return baseConfig.logLevel
}

// GetAppHealthCheckAPIPath returns APP_HEALTH_CHECK_API_PATH.
func GetAppHealthCheckAPIPath() string {
	return baseConfig.healthCheckAPIPath
}

// GetAppAPIPort returns APP_API_PORT, the one listener (the API, /ping and /metrics).
func GetAppAPIPort() int {
	return baseConfig.apiPort
}
