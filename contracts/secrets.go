package contracts

// Secret keys in secrets.yaml, read only through a SecretStore. The values never go to
// an agent, a log line or an error.
const (
	SecretAnthropicAPIKey    = "ANTHROPIC_API_KEY"
	SecretMockProviderAPIKey = "MOCKPROVIDER_API_KEY"
)
