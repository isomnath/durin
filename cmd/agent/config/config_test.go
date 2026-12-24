package config

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/suite"
)

type AgentConfigTestSuite struct {
	suite.Suite
	env map[string]string
}

func (suite *AgentConfigTestSuite) SetupTest() {
	viper.Reset()
	suite.env = map[string]string{
		agentRole:       "validator",
		agentID:         "refund-user-a-order-1-validator-1",
		agentGatewayURL: "http://durin.durin-system.svc.cluster.local:8081",
		agentTokenFile:  "/var/run/durin/gateway-token/token",
		agentContext:    `{"order_id":"order-1"}`,
	}
	for key := range suite.env {
		suite.T().Setenv(key, "")
	}
	viper.AutomaticEnv()
}

func (suite *AgentConfigTestSuite) TearDownTest() {
	viper.Reset()
}

func (suite *AgentConfigTestSuite) setEnvExcept(skip string) {
	for key, value := range suite.env {
		if key == skip {
			suite.T().Setenv(key, "")
			continue
		}
		suite.T().Setenv(key, value)
	}
}

func (suite *AgentConfigTestSuite) TestLoadsEveryAgentKey() {
	suite.setEnvExcept("")

	cfg := LoadAgentConfig()

	suite.Equal("validator", cfg.Role())
	suite.Equal("refund-user-a-order-1-validator-1", cfg.AgentID())
	suite.Equal("http://durin.durin-system.svc.cluster.local:8081", cfg.GatewayURL())
	suite.Equal("/var/run/durin/gateway-token/token", cfg.TokenFile())
	suite.Equal(`{"order_id":"order-1"}`, cfg.Context())
}

func (suite *AgentConfigTestSuite) TestPanicsOnMissingRequiredKey() {
	for key := range suite.env {
		suite.setEnvExcept(key)

		suite.PanicsWithValue("Missing key: "+key, func() { LoadAgentConfig() }, key)
	}
}

func TestAgentConfigTestSuite(t *testing.T) {
	suite.Run(t, new(AgentConfigTestSuite))
}
