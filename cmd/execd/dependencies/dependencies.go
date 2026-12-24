// Package dependencies builds execd's object graph by constructor injection, in this order:
// clients at the bottom (the tool table and the process runner), then the run service, then the
// controller.
package dependencies

import (
	"github.com/isomnath/durin/cmd/execd/controllers"
	"github.com/isomnath/durin/cmd/execd/runner"
	"github.com/isomnath/durin/config"
)

// Controllers are execd's HTTP controllers.
type Controllers struct {
	Run *controllers.RunController
}

// Dependencies is everything the router needs.
type Dependencies struct {
	Controllers Controllers
}

type services struct {
	run *runner.Service
}

type clients struct {
	allowlist *runner.Allowlist
	workdirs  *runner.WorkDirs
	process   *runner.Process
}

// InitializeDependencies builds execd from the loaded executor config. An unknown EXECUTOR_KIND is an
// error, which fails boot.
func InitializeDependencies(cfg *config.ExecutorConfig) (*Dependencies, error) {
	c, err := initializeClients(cfg)
	if err != nil {
		return nil, err
	}
	return &Dependencies{Controllers: initializeControllers(initializeServices(c))}, nil
}

func initializeClients(cfg *config.ExecutorConfig) (clients, error) {
	table := runner.Tools(runner.ToolOptions{
		MockProviderURL: cfg.MockProviderURL(),
		MaxTimeSeconds:  runner.CurlMaxTimeSeconds(cfg.RunTimeout()),
		ReceiptDir:      cfg.ReceiptDir(),
	})
	allowlist, err := runner.NewAllowlist(cfg.Kind(), table)
	if err != nil {
		return clients{}, err
	}
	return clients{
		allowlist: allowlist,
		workdirs:  runner.NewWorkDirs(cfg.WorkDir()),
		process:   runner.NewProcess(cfg.RunTimeout(), cfg.OutputLimitBytes()),
	}, nil
}

func initializeServices(c clients) services {
	return services{run: runner.NewService(c.allowlist, c.workdirs, c.process)}
}

func initializeControllers(s services) Controllers {
	return Controllers{Run: controllers.NewRunController(s.run)}
}
