package gateway

import (
	"context"
	"fmt"
	"sync"

	"github.com/isomnath/durin/contracts"
)

// Registry is the in-memory AgentRegistry, keyed by the service account username from TokenReview.
// A durin restart empties it (known gap, like the budget and cap counters).
type Registry struct {
	mu     sync.RWMutex
	agents map[string]contracts.AgentIdentity
}

var _ AgentRegistry = (*Registry)(nil)

// NewRegistry builds an empty registry.
func NewRegistry() *Registry {
	return &Registry{agents: map[string]contracts.AgentIdentity{}}
}

// Register maps a service account to an agent identity. Registering the same identity again is a no-op
// (a respawned pod). A service account already registered for another identity is an error.
func (r *Registry) Register(_ context.Context, serviceAccount string, id contracts.AgentIdentity) error {
	if serviceAccount == "" || id.AgentID == "" {
		return fmt.Errorf("gateway: register needs a service account and an agent ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, ok := r.agents[serviceAccount]; ok && existing != id {
		return fmt.Errorf("gateway: service account %s is registered for agent %s", serviceAccount, existing.AgentID)
	}
	r.agents[serviceAccount] = id
	return nil
}

// ForgetAgents drops every entry registered for one of the agent IDs.
func (r *Registry) ForgetAgents(_ context.Context, agentIDs []string) {
	forget := map[string]bool{}
	for _, agentID := range agentIDs {
		forget[agentID] = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for serviceAccount, id := range r.agents {
		if forget[id.AgentID] {
			delete(r.agents, serviceAccount)
		}
	}
}

// Lookup returns the identity registered for a service account.
func (r *Registry) Lookup(_ context.Context, serviceAccount string) (contracts.AgentIdentity, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.agents[serviceAccount]
	if !ok {
		return contracts.AgentIdentity{}, fmt.Errorf("gateway: service account %s is not registered", serviceAccount)
	}
	return id, nil
}
