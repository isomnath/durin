package main

import (
	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/dependencies"
	"github.com/isomnath/durin/log"
	"github.com/isomnath/durin/server"
)

func main() {
	config.LoadBaseConfig()
	config.LoadGatewayConfig()
	config.LoadModelRouterConfig()
	config.LoadOrchestrationConfig()
	log.Setup()

	dep := dependencies.InitializeDependencies()
	routers := server.InitializeRouter(dep)
	// The worker starts once Temporal answers. StartServer returns after the one waitForShutdown has shut
	// the three listeners down, then the worker stops.
	dep.Worker.Start()
	server.StartServer(routers)
	dep.Worker.Stop()
}
