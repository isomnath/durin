package dependencies

import (
	"os"
	"time"

	"github.com/isomnath/durin/config"
	"github.com/isomnath/durin/gateway"
)

// Repositories holds the gateway's in-memory stores: grants (the policy engine), the agent registry,
// budgets, step records and the audit ring. A durin restart empties them (known gap).
type Repositories struct {
	Policies *gateway.Policies
	Registry *gateway.Registry
	Budgets  *gateway.TokenBudgets
	Steps    *gateway.Steps
	Audit    *gateway.AuditLog
}

func initializeRepositories(cfg *config.GatewayConfig) *Repositories {
	policy, err := gateway.LoadPolicy(cfg.PolicyFile())
	if err != nil {
		panic(err.Error())
	}
	return &Repositories{
		Policies: gateway.NewPolicies(policy, time.Now),
		Registry: gateway.NewRegistry(),
		Budgets:  gateway.NewTokenBudgets(),
		Steps:    gateway.NewSteps(),
		Audit:    gateway.NewAuditLog(os.Stdout, cfg.AuditRingSize(), time.Now),
	}
}
