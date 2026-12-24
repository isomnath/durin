package config

// Base keys, flat UPPER_SNAKE so an env var of the same name overrides config.yaml.
// Every other area keeps its own keys in config/<area>.go.
const (
	appName               = "APP_NAME"
	appVersion            = "APP_VERSION"
	appEnvironment        = "APP_ENVIRONMENT"
	appLogLevel           = "APP_LOG_LEVEL"
	appHealthCheckAPIPath = "APP_HEALTH_CHECK_API_PATH"
	appAPIPort            = "APP_API_PORT"
	appGatewayPort        = "APP_GATEWAY_PORT"
	appMetricsPort        = "APP_METRICS_PORT"
)

const (
	configFileName = "config"
	configFileType = "yaml"
)
