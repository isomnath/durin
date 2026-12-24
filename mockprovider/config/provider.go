package config

// ProviderConfig holds the provider's own key.
type ProviderConfig struct {
	apiKey string
}

var providerConfig *ProviderConfig

// LoadProviderConfig loads MOCKPROVIDER_API_KEY. Call after LoadBaseConfig, which sets up viper.
// A missing or empty key panics with the key name only, never a value.
func LoadProviderConfig() {
	providerConfig = &ProviderConfig{
		apiKey: getString(mockProviderAPIKey, true),
	}
}

// GetAPIKey returns MOCKPROVIDER_API_KEY. Callers compare against it and never log it.
func GetAPIKey() string {
	return providerConfig.apiKey
}
