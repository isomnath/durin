// Package config loads the agent runtime's own keys. The launcher
// sets every key as literal env, except AGENT_ROLE, which comes from the image ENV. Call LoadAgentConfig
// after the Durin config.LoadBaseConfig, which sets up viper with AutomaticEnv.
package config

import (
	"log"

	"github.com/spf13/viper"
)

// Agent keys, flat UPPER_SNAKE like every Durin key.
const (
	agentRole       = "AGENT_ROLE"
	agentID         = "AGENT_ID"
	agentGatewayURL = "AGENT_GATEWAY_URL"
	agentTokenFile  = "AGENT_TOKEN_FILE"
	agentContext    = "AGENT_CONTEXT"
)

// AgentConfig holds the agent runtime keys. Every key is required.
type AgentConfig struct {
	role       string
	agentID    string
	gatewayURL string
	tokenFile  string
	context    string
}

// LoadAgentConfig loads the agent keys. A missing key panics with "Missing key: <key>", so the pod fails
// at boot and names the key.
func LoadAgentConfig() *AgentConfig {
	return &AgentConfig{
		role:       getString(agentRole),
		agentID:    getString(agentID),
		gatewayURL: getString(agentGatewayURL),
		tokenFile:  getString(agentTokenFile),
		context:    getString(agentContext),
	}
}

// getString reads a required key. viper treats an empty env value as unset.
func getString(key string) string {
	if !viper.IsSet(key) {
		log.Panicf("Missing key: %s", key)
	}
	return viper.GetString(key)
}

// Role returns AGENT_ROLE, the role of the image.
func (c *AgentConfig) Role() string {
	return c.role
}

// AgentID returns AGENT_ID, the agent ID the gateway made.
func (c *AgentConfig) AgentID() string {
	return c.agentID
}

// GatewayURL returns AGENT_GATEWAY_URL, the only address the runtime calls.
func (c *AgentConfig) GatewayURL() string {
	return c.gatewayURL
}

// TokenFile returns AGENT_TOKEN_FILE, the projected service account token with audience durin-gateway.
func (c *AgentConfig) TokenFile() string {
	return c.tokenFile
}

// Context returns AGENT_CONTEXT, the untrusted spawn context as JSON.
func (c *AgentConfig) Context() string {
	return c.context
}
