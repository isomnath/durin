// Package dependencies builds the mock provider's object graph by constructor injection:
// initializeControllers(initializeServices(initializeRepositories())).
package dependencies

import (
	"net/http"

	"github.com/isomnath/durin/mockprovider/config"
	"github.com/isomnath/durin/mockprovider/controllers"
	"github.com/isomnath/durin/mockprovider/metrics"
	"github.com/isomnath/durin/mockprovider/store"
)

// Controllers are the HTTP controllers the router registers.
type Controllers struct {
	PaymentMethods *controllers.PaymentMethodsController
	Payouts        *controllers.PayoutsController
}

// Dependencies is everything the router needs.
type Dependencies struct {
	Controllers Controllers
	Metrics     http.Handler
}

// Repositories hold state. The payment store is the only one.
type Repositories struct {
	Store *store.Store
}

// Services are what the controllers call. The provider has no logic beyond the store, so the
// services are the store and the payout metric.
type Services struct {
	Store   *store.Store
	Metrics *metrics.Metrics
}

// InitializeDependencies builds the graph. Call after config.LoadBaseConfig and LoadProviderConfig.
func InitializeDependencies() *Dependencies {
	services := initializeServices(initializeRepositories())
	return &Dependencies{
		Controllers: initializeControllers(services, config.GetAPIKey()),
		Metrics:     services.Metrics.Handler(),
	}
}

func initializeRepositories() Repositories {
	return Repositories{Store: store.NewStore()}
}

func initializeServices(repositories Repositories) Services {
	return Services{Store: repositories.Store, Metrics: metrics.NewMetrics()}
}

func initializeControllers(services Services, apiKey string) Controllers {
	return Controllers{
		PaymentMethods: controllers.NewPaymentMethodsController(services.Store, apiKey),
		Payouts:        controllers.NewPayoutsController(services.Store, services.Metrics, apiKey),
	}
}
