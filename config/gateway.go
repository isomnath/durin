package config

import (
	"time"

	"github.com/spf13/viper"
)

// Gateway keys, flat UPPER_SNAKE so an env var of the same name overrides config.yaml.
const (
	gatewayPolicyFile           = "GATEWAY_POLICY_FILE"
	gatewaySecretsFile          = "GATEWAY_SECRETS_FILE"
	gatewayTokenAudience        = "GATEWAY_TOKEN_AUDIENCE"
	gatewayAgentNamespace       = "GATEWAY_AGENT_NAMESPACE"
	gatewayKubernetesURL        = "GATEWAY_KUBERNETES_URL"
	gatewayTokenReviewTimeoutMS = "GATEWAY_TOKENREVIEW_TIMEOUT_MS"
	gatewayModelReserveTokens   = "GATEWAY_MODEL_RESERVE_TOKENS"
	gatewayAuditRingSize        = "GATEWAY_AUDIT_RING_SIZE"
	gatewayMockProviderURL      = "GATEWAY_MOCKPROVIDER_URL"
	gatewayUpstreamTimeoutMS    = "GATEWAY_UPSTREAM_TIMEOUT_MS"
	gatewayRequirePeer          = "GATEWAY_REQUIRE_PEER"
	gatewayExecScriptsURL       = "GATEWAY_EXEC_SCRIPTS_URL"
	gatewayExecCLIURL           = "GATEWAY_EXEC_CLI_URL"
	gatewayExecEgressURL        = "GATEWAY_EXEC_EGRESS_URL"
	gatewayExecTimeoutMS        = "GATEWAY_EXEC_TIMEOUT_MS"
)

// GatewayConfig holds the gateway keys. Every key is required except GATEWAY_REQUIRE_PEER, whose
// default is the fail-closed true, so a config.yaml without the key still boots.
type GatewayConfig struct {
	policyFile         string
	secretsFile        string
	tokenAudience      string
	agentNamespace     string
	kubernetesURL      string
	tokenReviewTimeout time.Duration
	modelReserveTokens int
	auditRingSize      int
	mockProviderURL    string
	upstreamTimeout    time.Duration
	requirePeer        bool
	execScriptsURL     string
	execCLIURL         string
	execEgressURL      string
	execTimeout        time.Duration
}

var gatewayConfig *GatewayConfig

// LoadGatewayConfig loads the gateway keys. Call after LoadBaseConfig, which sets up viper.
// A missing required key panics, so the binary fails fast at boot. The three timeouts are read through
// getTimeoutMS, so a value that is not a positive whole number of milliseconds panics too.
func LoadGatewayConfig() {
	gatewayConfig = &GatewayConfig{
		policyFile:         getString(gatewayPolicyFile, true),
		secretsFile:        getString(gatewaySecretsFile, true),
		tokenAudience:      getString(gatewayTokenAudience, true),
		agentNamespace:     getString(gatewayAgentNamespace, true),
		kubernetesURL:      getString(gatewayKubernetesURL, true),
		tokenReviewTimeout: getTimeoutMS(gatewayTokenReviewTimeoutMS),
		modelReserveTokens: getInt(gatewayModelReserveTokens, true),
		auditRingSize:      getInt(gatewayAuditRingSize, true),
		mockProviderURL:    getString(gatewayMockProviderURL, true),
		upstreamTimeout:    getTimeoutMS(gatewayUpstreamTimeoutMS),
		requirePeer:        boolOrTrue(gatewayRequirePeer),
		execScriptsURL:     getString(gatewayExecScriptsURL, true),
		execCLIURL:         getString(gatewayExecCLIURL, true),
		execEgressURL:      getString(gatewayExecEgressURL, true),
		execTimeout:        getTimeoutMS(gatewayExecTimeoutMS),
	}
}

// boolOrTrue reads an optional boolean key whose absent value is true.
func boolOrTrue(key string) bool {
	if !viper.IsSet(key) {
		return true
	}
	return viper.GetBool(key)
}

// Gateway returns the loaded gateway config, for constructor injection in dependencies/.
func Gateway() *GatewayConfig {
	return gatewayConfig
}

// PolicyFile returns GATEWAY_POLICY_FILE, the policy/policy.yaml path.
func (c *GatewayConfig) PolicyFile() string {
	return c.policyFile
}

// SecretsFile returns GATEWAY_SECRETS_FILE, the secrets.yaml path behind the SecretStore.
func (c *GatewayConfig) SecretsFile() string {
	return c.secretsFile
}

// TokenAudience returns GATEWAY_TOKEN_AUDIENCE, the audience TokenReview requires (durin-gateway).
func (c *GatewayConfig) TokenAudience() string {
	return c.tokenAudience
}

// AgentNamespace returns GATEWAY_AGENT_NAMESPACE, the only namespace agent tokens may come from.
func (c *GatewayConfig) AgentNamespace() string {
	return c.agentNamespace
}

// KubernetesURL returns GATEWAY_KUBERNETES_URL, the API server the TokenReview client calls.
func (c *GatewayConfig) KubernetesURL() string {
	return c.kubernetesURL
}

// TokenReviewTimeout returns GATEWAY_TOKENREVIEW_TIMEOUT_MS as a duration.
func (c *GatewayConfig) TokenReviewTimeout() time.Duration {
	return c.tokenReviewTimeout
}

// ModelReserveTokens returns GATEWAY_MODEL_RESERVE_TOKENS, the output tokens one model call reserves on
// top of its input estimate.
func (c *GatewayConfig) ModelReserveTokens() int {
	return c.modelReserveTokens
}

// AuditRingSize returns GATEWAY_AUDIT_RING_SIZE, the number of audit lines GET /audit keeps.
func (c *GatewayConfig) AuditRingSize() int {
	return c.auditRingSize
}

// MockProviderURL returns GATEWAY_MOCKPROVIDER_URL, the base URL of the payout client.
func (c *GatewayConfig) MockProviderURL() string {
	return c.mockProviderURL
}

// UpstreamTimeout returns GATEWAY_UPSTREAM_TIMEOUT_MS as a duration.
func (c *GatewayConfig) UpstreamTimeout() time.Duration {
	return c.upstreamTimeout
}

// RequirePeer returns GATEWAY_REQUIRE_PEER. When true, a /v1 call without the Istio
// X-Forwarded-Client-Cert header is a 401, so only mesh traffic reaches the agent routes. Absent means
// true.
func (c *GatewayConfig) RequirePeer() bool {
	return c.requirePeer
}

// ExecScriptsURL returns GATEWAY_EXEC_SCRIPTS_URL, the base URL of the exec-scripts executor.
func (c *GatewayConfig) ExecScriptsURL() string {
	return c.execScriptsURL
}

// ExecCLIURL returns GATEWAY_EXEC_CLI_URL, the base URL of the exec-cli executor.
func (c *GatewayConfig) ExecCLIURL() string {
	return c.execCLIURL
}

// ExecEgressURL returns GATEWAY_EXEC_EGRESS_URL, the base URL of the exec-egress executor.
func (c *GatewayConfig) ExecEgressURL() string {
	return c.execEgressURL
}

// ExecTimeout returns GATEWAY_EXEC_TIMEOUT_MS as a duration. It stays above EXECUTOR_RUN_TIMEOUT_MS, so a
// killed runaway reaches the agent as a timeout result, not as a 503.
func (c *GatewayConfig) ExecTimeout() time.Duration {
	return c.execTimeout
}
