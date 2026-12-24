// Command execd is the daemon inside each executor pod (exec-scripts, exec-cli, exec-egress). It runs
// one allowlisted tool per request with a fixed argv and no shell, in the agent's own folder, with a
// timeout and an output cap (api/execd-api.yaml). It holds no secret.
package main

import (
	"github.com/isomnath/durin/cmd/execd/dependencies"
	"github.com/isomnath/durin/cmd/execd/server"
	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/log"
)

func main() {
	config.LoadBaseConfig()
	config.LoadExecutorConfig()
	log.Setup()
	dep, err := dependencies.InitializeDependencies(config.Executor())
	if err != nil {
		log.Log.Fatalf("execd boot failed: %v", err)
	}
	router := server.InitializeRouter(dep.Controllers.Run)
	server.StartServer(router)
}
