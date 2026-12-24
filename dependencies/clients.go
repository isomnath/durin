package dependencies

import (
	"fmt"
	"time"

	"go.temporal.io/sdk/client"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/gateway"
	"github.com/isomnath/durin/k8s"
	"github.com/isomnath/durin/modelrouter"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/secrets"
	"github.com/isomnath/durin/temporal/activities"
	"github.com/isomnath/durin/temporal/orchestrator"
)

// The real router serves the gateway's ModelRouter seam and the real orchestrator its
// Orchestrator seam. The launcher and the gateway service serve the workflow's two seams. The assertions
// live here, so neither gateway/ nor k8s/ imports temporal/.
var (
	_ gateway.ModelRouter     = (*modelrouter.Router)(nil)
	_ gateway.Orchestrator    = (*orchestrator.Orchestrator)(nil)
	_ activities.PodLauncher  = (*k8s.Launcher)(nil)
	_ activities.AgentGateway = (*gateway.Service)(nil)
	_ gateway.AgentReleaser   = (*k8s.Launcher)(nil)
)

// LauncherAPITimeout is the fixed per-request timeout of the launcher's Kubernetes client. A pod create
// passes the Istio injection webhook and can take longer than the TokenReview timeout, and a timed out
// create would make RunAgent retry and mint a second attempt pod. It is not a config key.
const LauncherAPITimeout = 15 * time.Second

// Clients are the outside systems at the bottom of the chain: the Kubernetes API (TokenReview and the
// pod launcher each have their own client, so a slow pod create never inherits the TokenReview
// timeout), the secrets file, the mock provider, Temporal, and the model router,
// workflow and tool runner seams. The model router and the executor client are built from config, so a
// bad router or executor config fails boot in every mode. The tool runner is the executor client plus
// the payout client. The Temporal client is lazy, so durin boots with Temporal down, and the
// orchestrator is built over it.
type Clients struct {
	TokenReviewer gateway.TokenReviewer
	Secrets       gateway.SecretStore
	Router        gateway.ModelRouter
	Orchestrator  gateway.Orchestrator
	RunTool       gateway.ToolRunFunc
	Temporal      client.Client
	Workflows     *orchestrator.SDKClient
	Launcher      *k8s.Launcher
}

func initializeClients(cfg *config.GatewayConfig, routerCfg *config.ModelRouterConfig,
	orchestrationCfg *config.OrchestrationConfig, toolExecutors map[string]string, metrics *obs.Metrics) *Clients {
	store, err := secrets.NewFileStore(cfg.SecretsFile())
	if err != nil {
		panic(err.Error())
	}
	router, err := buildRouter(routerCfg, config.GetAppEnvironment(), store, metrics)
	if err != nil {
		panic(err.Error())
	}
	executor, err := gateway.NewExecutorClient(executorURLs(cfg), toolExecutors, cfg.ExecTimeout())
	if err != nil {
		panic(err.Error())
	}
	kubernetes, err := k8s.NewClient(cfg.KubernetesURL(), k8s.ServiceAccountTokenPath, k8s.ServiceAccountCAPath,
		cfg.TokenReviewTimeout())
	if err != nil {
		panic(err.Error())
	}
	launcherKubernetes, err := k8s.NewClient(cfg.KubernetesURL(), k8s.ServiceAccountTokenPath,
		k8s.ServiceAccountCAPath, LauncherAPITimeout)
	if err != nil {
		panic(err.Error())
	}
	temporalClient, err := orchestrator.NewLazyClient(orchestrationCfg.TemporalAddress(), orchestrationCfg.TemporalNamespace())
	if err != nil {
		panic(err.Error())
	}
	workflows := orchestrator.NewSDKClient(temporalClient)
	clients := &Clients{
		TokenReviewer: k8s.NewTokenReviewer(kubernetes, cfg.TokenAudience()),
		Secrets:       store,
		Router:        router,
		Orchestrator:  orchestrator.NewOrchestrator(workflows, orchestrationCfg.SpawnTimeout()),
		RunTool:       gateway.NewToolRun(executor, gateway.NewPayoutClient(cfg.MockProviderURL(), cfg.UpstreamTimeout())),
		Temporal:      temporalClient,
		Workflows:     workflows,
		Launcher: k8s.NewLauncher(launcherKubernetes, k8s.LauncherConfig{
			Namespace:      cfg.AgentNamespace(),
			TokenAudience:  cfg.TokenAudience(),
			ImageTag:       orchestrationCfg.AgentImageTag(),
			GatewayURL:     orchestrationCfg.AgentGatewayURL(),
			AppVersion:     config.GetAppVersion(),
			AppEnvironment: config.GetAppEnvironment(),
			AppLogLevel:    config.GetAppLogLevel(),
		}),
	}
	return clients
}

// executorURLs maps each executor name of the policy to its GATEWAY_EXEC_*_URL.
func executorURLs(cfg *config.GatewayConfig) map[string]string {
	return map[string]string{
		gateway.ExecutorScripts: cfg.ExecScriptsURL(),
		gateway.ExecutorCLI:     cfg.ExecCLIURL(),
		gateway.ExecutorEgress:  cfg.ExecEgressURL(),
	}
}

// buildRouter builds the router for MODELROUTER_MODE. In default mode the primary and the secondary
// are the live providers named by MODELROUTER_PRIMARY and MODELROUTER_SECONDARY, and the primary gets
// the token limit of MODELROUTER_PRIMARY_TOKENS_PER_MINUTE. In fake mode, allowed only in local and
// test, the primary is the scripted fake and the secondary is its twin named fake-secondary, with no
// token limit, so every scripted flow plays the same way each time. An unknown mode, an unknown or repeated provider name, fake mode
// outside local and test, a bad fault map, faults outside local and test, or a bad fake script is an
// error, so durin fails fast at boot. The fault map is parsed in every mode, so its environment guard
// always applies. Only the providers of the mode are built.
func buildRouter(cfg *config.ModelRouterConfig, environment string, store modelrouter.SecretStore,
	metrics *obs.Metrics) (*modelrouter.Router, error) {
	faults, err := modelrouter.ParseFakeFaults(cfg.FakeFaults(), environment)
	if err != nil {
		return nil, err
	}
	timeout := modelrouter.WithAttemptTimeout(cfg.AttemptTimeout())
	switch cfg.Mode() {
	case modelrouter.ModeFake:
		if !modelrouter.TestOnlyEnvironment(environment) {
			return nil, fmt.Errorf("modelrouter: MODELROUTER_MODE fake is refused in environment %q, it is for local and test only",
				environment)
		}
		scripts, err := modelrouter.LoadFakeScripts(cfg.FakeScriptsDir())
		if err != nil {
			return nil, err
		}
		primary, err := modelrouter.NewFakeProvider(modelrouter.ProviderFake, scripts, faults)
		if err != nil {
			return nil, err
		}
		secondary, err := modelrouter.NewFakeProvider(modelrouter.ProviderFakeSecondary, scripts, faults)
		if err != nil {
			return nil, err
		}
		return modelrouter.NewRouter(primary, secondary, metrics, timeout), nil
	case modelrouter.ModeDefault:
		if cfg.Secondary() != "" && cfg.Secondary() == cfg.Primary() {
			return nil, fmt.Errorf("modelrouter: MODELROUTER_PRIMARY and MODELROUTER_SECONDARY both name %q", cfg.Primary())
		}
		primary, err := liveProvider("MODELROUTER_PRIMARY", cfg.Primary(), cfg, store)
		if err != nil {
			return nil, err
		}
		var secondary modelrouter.ModelProvider
		if cfg.Secondary() != "" {
			if secondary, err = liveProvider("MODELROUTER_SECONDARY", cfg.Secondary(), cfg, store); err != nil {
				return nil, err
			}
		}
		limiter := modelrouter.NewTokenLimiter(cfg.PrimaryTokensPerMinute(), nil)
		return modelrouter.NewRouter(primary, secondary, metrics, timeout, modelrouter.WithPrimaryTokenLimit(limiter)), nil
	default:
		return nil, fmt.Errorf("modelrouter: MODELROUTER_MODE is %q, want one of %v", cfg.Mode(), modelrouter.Modes)
	}
}

// liveProvider builds the live provider that key names. The fake providers are never built here.
func liveProvider(key, name string, cfg *config.ModelRouterConfig, store modelrouter.SecretStore) (
	modelrouter.ModelProvider, error) {
	switch name {
	case modelrouter.ProviderAnthropic:
		return modelrouter.NewAnthropicProvider(cfg.AnthropicURL(), cfg.AnthropicModelLarge(),
			cfg.AnthropicModelSmall(), modelrouter.TierPrices{
				LargeIn: cfg.AnthropicPriceLargeIn(), LargeOut: cfg.AnthropicPriceLargeOut(),
				SmallIn: cfg.AnthropicPriceSmallIn(), SmallOut: cfg.AnthropicPriceSmallOut(),
			}, store, nil), nil
	case modelrouter.ProviderLMStudio:
		return modelrouter.NewLMStudioProvider(cfg.LMStudioURL(), cfg.LMStudioModel(), nil), nil
	default:
		return nil, fmt.Errorf("modelrouter: %s names provider %q, want one of %v", key, name,
			modelrouter.LiveProviderNames)
	}
}
