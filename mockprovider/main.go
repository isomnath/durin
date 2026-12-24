// Command mockprovider is the mock payment provider: seeded payment methods, idempotent
// payouts behind X-API-Key, and durin_mockprovider_payouts_total on /metrics.
package main

import (
	"github.com/isomnath/durin/mockprovider/config"
	"github.com/isomnath/durin/mockprovider/dependencies"
	"github.com/isomnath/durin/mockprovider/log"
	"github.com/isomnath/durin/mockprovider/server"
)

func main() {
	config.LoadBaseConfig()
	config.LoadProviderConfig()
	log.Setup()
	dep := dependencies.InitializeDependencies()
	router := server.InitializeRouter(dep)
	server.StartServer(router)
}
