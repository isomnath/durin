# Composition root and dependency wiring

## The dependencies package

All construction happens in the `dependencies` package. It is the only place that imports concrete types from several layers and wires them together. Services and controllers receive interfaces.

The graph is built bottom-up in four steps, one file each: clients, repositories, services and controllers.

```go
// dependencies/dependencies.go
type Dependencies struct {
    Controllers *Controllers
    Metrics     *obs.Metrics
    Worker      *orchestrator.Worker
}

func InitializeDependencies() *Dependencies {
    cfg := config.Gateway()
    routerCfg := config.ModelRouter()
    orchestrationCfg := config.Orchestration()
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
```

## Rules

1. `main` loads the config, sets up the log, calls `InitializeDependencies` and hands the result to the server. It builds nothing itself.
2. No other package constructs its own dependencies.
3. A fault at wiring time panics, so the binary fails fast at boot. Examples are a config that was not loaded and a policy file that does not parse.
4. Wiring opens no connection that can block the boot. The Temporal client is lazy, and `main` starts the worker after the graph is built.
5. One `obs.Metrics` is built here and injected into every package that records a metric.
6. The executor daemon has its own small composition root in `cmd/execd/dependencies`, and the mock provider has its own in `mockprovider/dependencies`.
