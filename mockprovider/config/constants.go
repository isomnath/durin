package config

// Keys, flat UPPER_SNAKE so an env var of the same name overrides config.yaml.
const (
	appName               = "APP_NAME"
	appVersion            = "APP_VERSION"
	appEnvironment        = "APP_ENVIRONMENT"
	appLogLevel           = "APP_LOG_LEVEL"
	appHealthCheckAPIPath = "APP_HEALTH_CHECK_API_PATH"
	appAPIPort            = "APP_API_PORT"

	// mockProviderAPIKey is the key every caller must send in X-API-Key. It comes from the
	// environment and is never in a sample file.
	mockProviderAPIKey = "MOCKPROVIDER_API_KEY"
)

const (
	configFileName = "config"
	configFileType = "yaml"
)
