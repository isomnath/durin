package gateway

import (
	"context"
	"sync"

	"github.com/isomnath/durin/contracts"
)

// ToolCallCounter is the per-agent tool-call cap counter. It is keyed by agent ID in
// memory, so a respawned pod with the same agent ID keeps its count. Every attempt counts, allowed or
// denied. A durin restart resets it (known gap).
type ToolCallCounter struct {
	mu     sync.Mutex
	counts map[string]int
}

// NewToolCallCounter builds an empty counter.
func NewToolCallCounter() *ToolCallCounter {
	return &ToolCallCounter{counts: map[string]int{}}
}

// Next counts one more attempt by the agent and returns its new total.
func (c *ToolCallCounter) Next(agentID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[agentID]++
	return c.counts[agentID]
}

// Forget drops the counts of the agent IDs (a rerun of their workflow).
func (c *ToolCallCounter) Forget(agentIDs []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, agentID := range agentIDs {
		delete(c.counts, agentID)
	}
}

// Count returns the agent's attempts so far.
func (c *ToolCallCounter) Count(agentID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[agentID]
}

// toolCallCap is the agent's cap: its grant's MaxToolCalls (the role value or the policy default,
// possibly lowered by the seed), else the role's cap from the policy when no grant is stored.
func (s *Service) toolCallCap(ctx context.Context, id contracts.AgentIdentity) int {
	if grant, err := s.policies.Grant(ctx, id.AgentID); err == nil && grant.MaxToolCalls > 0 {
		return grant.MaxToolCalls
	}
	return s.policies.MaxToolCalls(id.Role)
}
