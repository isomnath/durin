package gateway

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/isomnath/durin/contracts"
)

// Seed is a list of agents a test registers directly, without a workflow launching their pods. It is
// test support: nothing in durin loads a seed. It carries identities and lowering overrides, never tools.
type Seed struct {
	Agents []SeedAgent `yaml:"agents"`
}

// SeedAgent is one seeded agent. ServiceAccount is the bare SA name in the agent namespace. The three
// overrides are optional and may only lower the policy value.
type SeedAgent struct {
	ServiceAccount  string `yaml:"service_account"`
	AgentID         string `yaml:"agent_id"`
	Role            string `yaml:"role"`
	UserID          string `yaml:"user_id"`
	Tenant          string `yaml:"tenant"`
	WorkflowID      string `yaml:"workflow_id"`
	TokenBudget     *int   `yaml:"token_budget"`
	MaxToolCalls    *int   `yaml:"max_tool_calls"`
	GrantTTLSeconds *int   `yaml:"grant_ttl_seconds"`
}

// ParseSeed decodes one seed document.
func ParseSeed(raw []byte) (Seed, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	var seed Seed
	if err := decoder.Decode(&seed); err != nil {
		return Seed{}, fmt.Errorf("gateway: parse registry seed: %w", err)
	}
	return seed, nil
}

// narrowSeedGrant applies a seed agent's overrides to the grant built from the policy. A TTL override
// sets the expiry to now plus the TTL, which NarrowGrant accepts only when it is not later than the
// policy's expiry. NarrowGrant rejects any override that raises a value.
func narrowSeedGrant(agent SeedAgent, grant contracts.Grant, now time.Time) (contracts.Grant, error) {
	if agent.TokenBudget != nil {
		grant.TokenBudget = *agent.TokenBudget
	}
	if agent.MaxToolCalls != nil {
		grant.MaxToolCalls = *agent.MaxToolCalls
	}
	if agent.GrantTTLSeconds != nil {
		if *agent.GrantTTLSeconds < 1 {
			return contracts.Grant{}, fmt.Errorf("gateway: seed agent %s grant_ttl_seconds must be at least 1", agent.AgentID)
		}
		grant.ExpiresAt = now.UTC().Add(time.Duration(*agent.GrantTTLSeconds) * time.Second)
	}
	return grant, nil
}

func seedIdentity(agent SeedAgent) contracts.AgentIdentity {
	return contracts.AgentIdentity{
		AgentID:    agent.AgentID,
		Role:       agent.Role,
		UserID:     agent.UserID,
		Tenant:     agent.Tenant,
		WorkflowID: agent.WorkflowID,
	}
}

// checkSeedAgent rejects a seed row without a usable service account or agent ID.
func checkSeedAgent(agent SeedAgent) error {
	if agent.ServiceAccount == "" || strings.ContainsAny(agent.ServiceAccount, ":/ ") {
		return fmt.Errorf("gateway: seed agent %q has no valid service_account", agent.AgentID)
	}
	if agent.AgentID == "" {
		return fmt.Errorf("gateway: seed service account %s has no agent_id", agent.ServiceAccount)
	}
	return nil
}

// ApplySeed registers every seed agent through the same path as a real root agent: GrantForRoot from
// the real policy, NarrowGrant with the overrides, then admit (Budget.Open and Register). The first
// failure stops it.
func (s *Service) ApplySeed(ctx context.Context, seed Seed) error {
	seen := map[string]bool{}
	for _, agent := range seed.Agents {
		if err := checkSeedAgent(agent); err != nil {
			return err
		}
		if seen[agent.ServiceAccount] {
			return fmt.Errorf("gateway: seed service account %s is listed twice", agent.ServiceAccount)
		}
		seen[agent.ServiceAccount] = true
		id := seedIdentity(agent)
		grant, err := s.policies.GrantForRoot(ctx, id)
		if err != nil {
			return fmt.Errorf("gateway: seed agent %s: %w", agent.AgentID, err)
		}
		narrowed, err := narrowSeedGrant(agent, grant, s.now())
		if err != nil {
			return err
		}
		if err := s.policies.NarrowGrant(ctx, narrowed); err != nil {
			return fmt.Errorf("gateway: seed agent %s: %w", agent.AgentID, err)
		}
		if err := s.admit(ctx, ServiceAccountUsername(s.namespace, agent.ServiceAccount), narrowed); err != nil {
			return fmt.Errorf("gateway: seed agent %s: %w", agent.AgentID, err)
		}
	}
	return nil
}
