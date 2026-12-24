package dependencies

import (
	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/orchestrator"
)

// Dependencies is the object graph handed to the router. It is built bottom-up through
// constructor injection: clients -> repositories -> services -> controllers. The policy is loaded with
// the repositories first, because the executor client routes by its tool to executor table.
// Worker is the Temporal worker. main starts it after the graph is built and stops it at shutdown.
type Dependencies struct {
	Controllers *Controllers
	Metrics     *obs.Metrics
	Worker      *orchestrator.Worker
}

// InitializeDependencies builds the graph from the loaded config. Call after config.LoadGatewayConfig,
// config.LoadModelRouterConfig, config.LoadOrchestrationConfig and log.Setup. A bad policy or secrets
// file, a bad model router config, an executor without a URL, or fake mode or fake faults in an
// APP_ENVIRONMENT other than local or test, panics, so durin fails fast at boot. Nothing here connects to
// Temporal: the client is lazy and the worker is not started.
func InitializeDependencies() *Dependencies {
	cfg := config.Gateway()
	if cfg == nil {
		panic("dependencies: gateway config not loaded, call config.LoadGatewayConfig first")
	}
	routerCfg := config.ModelRouter()
	if routerCfg == nil {
		panic("dependencies: model router config not loaded, call config.LoadModelRouterConfig first")
	}
	orchestrationCfg := config.Orchestration()
	if orchestrationCfg == nil {
		panic("dependencies: orchestration config not loaded, call config.LoadOrchestrationConfig first")
	}
	metrics := obs.NewMetrics()
	repos := initializeRepositories(cfg)
	clients := initializeClients(cfg, routerCfg, orchestrationCfg, repos.Policies.ToolExecutors(), metrics)
	services := initializeServices(cfg, orchestrationCfg, clients, repos, metrics)
	return &Dependencies{
		Controllers: initializeControllers(services, repos),
		Metrics:     metrics,
		Worker:      services.Worker,
	}
}
