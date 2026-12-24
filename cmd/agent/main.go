// Command agent is the agent runtime inside every agent pod, built into the five agent-<role> images.
// It has no listener. It calls only the gateway at
// AGENT_GATEWAY_URL with its projected token, and holds no secret.
package main

import (
	"context"
	"os"

	"github.com/isomnath/durin/cmd/agent/agent"
	agentconfig "github.com/isomnath/durin/cmd/agent/config"
	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/log"
)

func main() {
	config.LoadBaseConfig()
	cfg := agentconfig.LoadAgentConfig()
	log.Setup()

	client := agent.NewGatewayClient(cfg.GatewayURL(), cfg.TokenFile())
	runtime, err := agent.NewRuntime(client, cfg.Role(), cfg.AgentID(), cfg.Context())
	if err != nil {
		log.Log.Errorf("agent boot failed: %v", err)
		os.Exit(agent.ExitFailed)
	}
	os.Exit(runtime.Run(context.Background()))
}
