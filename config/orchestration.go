package config

import "time"

// Orchestration keys, flat UPPER_SNAKE so an env var of the same name
// overrides config.yaml.
const (
	temporalAddress              = "TEMPORAL_ADDRESS"
	temporalNamespace            = "TEMPORAL_NAMESPACE"
	temporalTaskQueue            = "TEMPORAL_TASK_QUEUE"
	temporalSpawnTimeoutMS       = "TEMPORAL_SPAWN_TIMEOUT_MS"
	temporalMaxConcurrentRefunds = "TEMPORAL_MAX_CONCURRENT_REFUNDS"
	orchestrationAgentGatewayURL = "ORCHESTRATION_AGENT_GATEWAY_URL"
	orchestrationAgentImageTag   = "ORCHESTRATION_AGENT_IMAGE_TAG"
)

// DefaultMaxConcurrentRefunds is the refund concurrency cap when TEMPORAL_MAX_CONCURRENT_REFUNDS is
// absent or not a positive number.
const DefaultMaxConcurrentRefunds = 20

// OrchestrationConfig holds the Temporal and agent pod keys. Every key is required except
// TEMPORAL_MAX_CONCURRENT_REFUNDS.
type OrchestrationConfig struct {
	temporalAddress   string
	temporalNamespace string
	temporalTaskQueue string
	spawnTimeout      time.Duration
	maxRefunds        int
	agentGatewayURL   string
	agentImageTag     string
}

var orchestrationConfig *OrchestrationConfig

// LoadOrchestrationConfig loads the orchestration keys. Call after LoadBaseConfig, which sets up viper.
// A missing required key panics, and so does a spawn timeout that is not a positive whole number of
// milliseconds (getTimeoutMS).
func LoadOrchestrationConfig() {
	orchestrationConfig = &OrchestrationConfig{
		temporalAddress:   getString(temporalAddress, true),
		temporalNamespace: getString(temporalNamespace, true),
		temporalTaskQueue: getString(temporalTaskQueue, true),
		spawnTimeout:      getTimeoutMS(temporalSpawnTimeoutMS),
		maxRefunds:        getInt(temporalMaxConcurrentRefunds, false),
		agentGatewayURL:   getString(orchestrationAgentGatewayURL, true),
		agentImageTag:     getString(orchestrationAgentImageTag, true),
	}
}

// Orchestration returns the loaded orchestration config, for constructor injection in dependencies/.
func Orchestration() *OrchestrationConfig {
	return orchestrationConfig
}

// TemporalAddress returns TEMPORAL_ADDRESS, the host:port of the Temporal frontend.
func (c *OrchestrationConfig) TemporalAddress() string {
	return c.temporalAddress
}

// MaxConcurrentRefunds returns TEMPORAL_MAX_CONCURRENT_REFUNDS, how many refunds may run their agents at
// the same time. Further refunds are accepted and wait in Temporal for a free slot. The key is optional:
// absent, zero or negative means DefaultMaxConcurrentRefunds.
func (c *OrchestrationConfig) MaxConcurrentRefunds() int {
	if c.maxRefunds <= 0 {
		return DefaultMaxConcurrentRefunds
	}
	return c.maxRefunds
}

// TemporalNamespace returns TEMPORAL_NAMESPACE.
func (c *OrchestrationConfig) TemporalNamespace() string {
	return c.temporalNamespace
}

// TemporalTaskQueue returns TEMPORAL_TASK_QUEUE, the task queue of the refund workflow (durin-refunds).
func (c *OrchestrationConfig) TemporalTaskQueue() string {
	return c.temporalTaskQueue
}

// SpawnTimeout returns TEMPORAL_SPAWN_TIMEOUT_MS as a duration: the longest a spawn waits for its child.
func (c *OrchestrationConfig) SpawnTimeout() time.Duration {
	return c.spawnTimeout
}

// AgentGatewayURL returns ORCHESTRATION_AGENT_GATEWAY_URL, the gateway URL every agent pod gets as
// AGENT_GATEWAY_URL.
func (c *OrchestrationConfig) AgentGatewayURL() string {
	return c.agentGatewayURL
}

// AgentImageTag returns ORCHESTRATION_AGENT_IMAGE_TAG, the tag of the agent-<role> images.
func (c *OrchestrationConfig) AgentImageTag() string {
	return c.agentImageTag
}
