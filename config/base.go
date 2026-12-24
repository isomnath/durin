package config

import (
	"github.com/spf13/viper"
)

// BaseConfig holds the keys every Durin process needs.
type BaseConfig struct {
	name               string
	version            string
	environment        string
	logLevel           string
	healthCheckAPIPath string
	apiPort            int
	gatewayPort        int
	metricsPort        int
}

var baseConfig *BaseConfig

// configSearchPaths are walked in order for config.yaml, so tests in subpackages find the root file.
var configSearchPaths = []string{"./", "../", "../../", "../../../", "../../../../", "../../../../../"}

// LoadBaseConfig reads config.yaml (optional) with environment overrides and loads the base keys.
// A missing required key panics, so the binary fails fast at boot.
func LoadBaseConfig() {
	viper.AutomaticEnv()
	viper.SetConfigName(configFileName)
	viper.SetConfigType(configFileType)
	for _, path := range configSearchPaths {
		viper.AddConfigPath(path)
	}
	// The file is optional: in kind every key comes from the environment.
	_ = viper.ReadInConfig()

	baseConfig = &BaseConfig{
		name:               getString(appName, true),
		version:            getString(appVersion, true),
		environment:        getString(appEnvironment, true),
		logLevel:           getString(appLogLevel, true),
		healthCheckAPIPath: getString(appHealthCheckAPIPath, true),
		apiPort:            getInt(appAPIPort, true),
		gatewayPort:        getInt(appGatewayPort, true),
		metricsPort:        getInt(appMetricsPort, true),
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

// GetAppAPIPort returns APP_API_PORT, the refund API listener.
func GetAppAPIPort() int {
	return baseConfig.apiPort
}

// GetAppGatewayPort returns APP_GATEWAY_PORT, the gateway listener (agents only).
func GetAppGatewayPort() int {
	return baseConfig.gatewayPort
}

// GetAppMetricsPort returns APP_METRICS_PORT, the listener of /metrics and /audit.
func GetAppMetricsPort() int {
	return baseConfig.metricsPort
}
