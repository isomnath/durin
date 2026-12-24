package dependencies

import (
	"time"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/gateway"
	"github.com/isomnath/durin/obs"
	"github.com/isomnath/durin/temporal/activities"
	"github.com/isomnath/durin/temporal/orchestrator"
)

// Services holds the business logic, built from clients and repositories: the gateway, the refund
// service behind the refund API, and the workflow activities with the worker that runs them.
type Services struct {
	Gateway    *gateway.Service
	Redactor   *gateway.Scrubber
	Refunds    *orchestrator.RefundService
	Activities *activities.Activities
	Worker     *orchestrator.Worker
}

func initializeServices(cfg *config.GatewayConfig, orchestrationCfg *config.OrchestrationConfig, clients *Clients,
	repos *Repositories, metrics *obs.Metrics) *Services {
	scrubber := gateway.NewScrubber(clients.Secrets)
	service := gateway.NewService(gateway.ServiceDeps{
		Verifier:           gateway.NewVerifier(clients.TokenReviewer, repos.Registry, cfg.AgentNamespace()),
		Registry:           repos.Registry,
		Policies:           repos.Policies,
		Budgets:            repos.Budgets,
		Auditor:            repos.Audit,
		Injector:           gateway.NewInjector(clients.Secrets),
		Scrubber:           scrubber,
		Steps:              repos.Steps,
		Router:             clients.Router,
		Orchestrator:       clients.Orchestrator,
		RunTool:            clients.RunTool,
		Releaser:           clients.Launcher,
		Metrics:            metrics,
		AgentNamespace:     cfg.AgentNamespace(),
		ModelReserveTokens: cfg.ModelReserveTokens(),
		RequirePeer:        cfg.RequirePeer(),
		Now:                time.Now,
	})
	acts := activities.NewActivities(clients.Launcher, service, metrics)
	metrics.SetRefundConcurrencyLimit(orchestrationCfg.MaxConcurrentRefunds())
	return &Services{
		Gateway:  service,
		Redactor: scrubber,
		Refunds: orchestrator.NewRefundService(clients.Workflows, service, metrics, orchestrator.RefundServiceConfig{
			Namespace:       orchestrationCfg.TemporalNamespace(),
			TaskQueue:       orchestrationCfg.TemporalTaskQueue(),
			ChildRunTimeout: orchestrationCfg.SpawnTimeout(),
		}),
		Activities: acts,
		Worker: orchestrator.NewWorker(clients.Temporal, orchestrationCfg.TemporalTaskQueue(),
			orchestrationCfg.MaxConcurrentRefunds(), acts, metrics),
	}
}
