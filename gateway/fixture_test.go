package gateway

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/obs"
)

// testCanary is the SecretStore value the pipeline suites plant as MOCKPROVIDER_API_KEY.
const testCanary = "canary-mockprovider-key-0f9e"

// serviceFixture is a gateway Service over the real policy file and the real units, with a mocked
// TokenReviewer and SecretStore, the stand-ins, and a fixed clock.
type serviceFixture struct {
	clock    time.Time
	reviewer *MockTokenReviewer
	store    *MockSecretStore
	registry *Registry
	policies *Policies
	budgets  *TokenBudgets
	audit    *AuditLog
	auditOut *bytes.Buffer
	logs     *bytes.Buffer
	metrics  *obs.Metrics
	service  *Service
}

// setupTestLog loads the base config from env and points log.Log at a buffer.
func setupTestLog(t *testing.T) *bytes.Buffer {
	viper.Reset()
	for key, value := range map[string]string{
		"APP_NAME": "durin", "APP_VERSION": "0.0.1", "APP_ENVIRONMENT": "test", "APP_LOG_LEVEL": "debug",
		"APP_HEALTH_CHECK_API_PATH": "/ping", "APP_API_PORT": "8080", "APP_GATEWAY_PORT": "8081",
		"APP_METRICS_PORT": "9090",
	} {
		t.Setenv(key, value)
	}
	config.LoadBaseConfig()
	log.Setup()
	logs := &bytes.Buffer{}
	log.Log.SetOutput(logs)
	return logs
}

func newServiceFixture(t *testing.T) *serviceFixture {
	f := &serviceFixture{
		clock:    time.Date(2026, 12, 19, 22, 0, 0, 0, time.UTC),
		reviewer: &MockTokenReviewer{},
		store:    &MockSecretStore{},
		registry: NewRegistry(),
		budgets:  NewTokenBudgets(),
		auditOut: &bytes.Buffer{},
		metrics:  obs.NewMetrics(),
	}
	f.logs = setupTestLog(t)
	now := func() time.Time { return f.clock }
	policy, err := LoadPolicy(filepath.Join("..", "policy", "policy.yaml"))
	require.NoError(t, err)
	f.policies = NewPolicies(policy, now)
	f.audit = NewAuditLog(f.auditOut, 100, now)
	f.store.On("Get", contracts.SecretMockProviderAPIKey).Return(testCanary, nil)
	f.store.On("Get", contracts.SecretAnthropicAPIKey).Return("canary-anthropic-key-77aa", nil)
	f.service = NewService(ServiceDeps{
		Verifier:           NewVerifier(f.reviewer, f.registry, "durin-agents"),
		Registry:           f.registry,
		Policies:           f.policies,
		Budgets:            f.budgets,
		Auditor:            f.audit,
		Injector:           NewInjector(f.store),
		Scrubber:           NewScrubber(f.store),
		Steps:              NewSteps(),
		Router:             StandInModelRouter{},
		Orchestrator:       StandInOrchestrator{},
		RunTool:            StandInTools,
		Metrics:            f.metrics,
		AgentNamespace:     "durin-agents",
		ModelReserveTokens: 1024,
		Now:                now,
	})
	return f
}
