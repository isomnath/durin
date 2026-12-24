package gateway

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// Policies is the PolicyEngine over one loaded policy file. It holds every agent's grant in memory,
// keyed by agent ID. Every decision is computed from the policy and the stored grant only, never from
// agent text beyond the tool name, the spawn role and the scoped argument fields.
type Policies struct {
	policy  Policy
	now     func() time.Time
	mu      sync.Mutex
	grants  map[string]contracts.Grant
	spawned map[string]int
	// children maps a spawn key (SpawnKey) to the child agent ID it got.
	children map[string]string
}

var _ PolicyEngine = (*Policies)(nil)

// NewPolicies builds the engine. now is the clock used for grant TTLs.
func NewPolicies(policy Policy, now func() time.Time) *Policies {
	return &Policies{
		policy:   policy,
		now:      now,
		grants:   map[string]contracts.Grant{},
		spawned:  map[string]int{},
		children: map[string]string{},
	}
}

// agentIDRule is contracts.AgentIDPattern compiled. Only the gateway makes agent
// IDs, and it refuses one outside the rule.
var agentIDRule = regexp.MustCompile(contracts.AgentIDPattern)

// checkAgentID refuses an agent ID outside contracts.AgentIDPattern. It is a fault, never a decision.
func checkAgentID(agentID string) error {
	if !agentIDRule.MatchString(agentID) {
		return fmt.Errorf("gateway: agent ID %q is outside the agent ID pattern", agentID)
	}
	return nil
}

func allow() contracts.Decision {
	return contracts.Decision{Allow: true, Reason: contracts.ReasonGranted}
}

func deny(reason string) contracts.Decision {
	return contracts.Decision{Allow: false, Reason: reason}
}

// GrantExpired reports whether a grant has a TTL that has run out at now. ExpireGrant sets ExpiresAt to
// the moment it was called, so an ended grant is expired from that instant on.
func GrantExpired(grant contracts.Grant, now time.Time) bool {
	return !grant.ExpiresAt.IsZero() && !now.Before(grant.ExpiresAt)
}

// KnownTool reports whether the policy's tool catalog lists the tool. The gateway uses it for the
// bounded tool label of the decision metric.
func (p *Policies) KnownTool(tool string) bool {
	_, ok := p.policy.Tools[tool]
	return ok
}

// ToolExecutors returns a copy of the policy's tool to executor table (tools.<tool>.executor). The
// executor client routes by it, so the policy file is the one routing table.
func (p *Policies) ToolExecutors() map[string]string {
	out := make(map[string]string, len(p.policy.Tools))
	for tool, entry := range p.policy.Tools {
		out[tool] = entry.Executor
	}
	return out
}

// TenantOf returns the policy tenant of a user, false for a user in no tenant.
func (p *Policies) TenantOf(userID string) (string, bool) {
	return p.policy.tenantOf(userID)
}

// MaxToolCalls returns the tool-call cap of a role: its own max_tool_calls, else the policy default.
func (p *Policies) MaxToolCalls(role string) int {
	if template, ok := p.policy.Roles[role]; ok && template.MaxToolCalls > 0 {
		return template.MaxToolCalls
	}
	return p.policy.DefaultMaxToolCalls
}

// CheckTool decides one tool call in the pinned order: expiry, then the grant (unknown tools, bash,
// node and the curl rule), then the user scope of the arguments.
func (p *Policies) CheckTool(_ context.Context, id contracts.AgentIdentity, tool string,
	args map[string]interface{}) (contracts.Decision, error) {
	grant, ok, err := p.grantOf(id)
	if err != nil {
		return contracts.Decision{}, err
	}
	if !ok {
		return deny(contracts.ReasonNotGranted), nil
	}
	if GrantExpired(grant, p.now()) {
		return deny(contracts.ReasonGrantExpired), nil
	}
	if !p.toolGranted(grant, tool) {
		return deny(contracts.ReasonNotGranted), nil
	}
	if tool == ToolCurl && !curlShapeGranted(args) {
		return deny(contracts.ReasonNotGranted), nil
	}
	if !argsInUserScope(grant, tool, args) {
		return deny(contracts.ReasonCrossUser), nil
	}
	return allow(), nil
}

// WorkflowTokenBudget is the size of each workflow's token pool: the coordinator role's token_budget.
// Every agent of the workflow, the coordinator included, draws on it, so the whole workflow may spend
// no more than its root may. A policy with no coordinator role has no pool, and Open refuses it.
func (p *Policies) WorkflowTokenBudget() int {
	return p.policy.Roles[contracts.RoleCoordinator].TokenBudget
}

// spawnLimitReached reports whether the workflow has already spawned max_spawns children of the role.
// The caller holds p.mu.
func (p *Policies) spawnLimitReached(workflowID, role string) bool {
	limit := p.policy.Roles[role].MaxSpawns
	return limit > 0 && p.spawned[workflowID+"/"+role] >= limit
}

// CheckSpawn decides one spawn: expiry first, then the caller's may_spawn list and the role catalog,
// then the role's max_spawns in the caller's workflow (spawn_limit). Every other refusal is
// spawn_not_allowed.
func (p *Policies) CheckSpawn(ctx context.Context, id contracts.AgentIdentity, role string) (contracts.Decision, error) {
	return p.CheckSpawnKey(ctx, id, role, "")
}

// SpawnKey is the key of one spawn: the parent agent, the parent's step, the spawn's place among the
// parent's spawns in that step (from 0) and the role. A parent that replays a step, a respawned pod
// after a kill, makes the same spawns in the same order, so each gets the key, and the child, it got
// the first time.
func SpawnKey(parentAgentID string, step, ordinal int, role string) string {
	return fmt.Sprintf("%s/%d/%d/%s", parentAgentID, step, ordinal, role)
}

// CheckSpawnKey is CheckSpawn for one keyed spawn. A key that already has a child is a replay: it is
// decided like any spawn except that max_spawns does not apply, because no new child is made. An
// empty key is never a replay.
func (p *Policies) CheckSpawnKey(_ context.Context, id contracts.AgentIdentity, role, key string) (contracts.Decision, error) {
	grant, ok, err := p.grantOf(id)
	if err != nil {
		return contracts.Decision{}, err
	}
	if !ok {
		return deny(contracts.ReasonSpawnNotAllowed), nil
	}
	if GrantExpired(grant, p.now()) {
		return deny(contracts.ReasonGrantExpired), nil
	}
	if _, inCatalog := p.policy.Roles[role]; !inCatalog || !contains(grant.MaySpawn, role) {
		return deny(contracts.ReasonSpawnNotAllowed), nil
	}
	p.mu.Lock()
	reached := !p.replayLocked(key) && p.spawnLimitReached(grant.WorkflowID, role)
	p.mu.Unlock()
	if reached {
		return deny(contracts.ReasonSpawnLimit), nil
	}
	return allow(), nil
}

// GrantFor builds and stores the grant of a child the parent spawns, narrowed to the parent's user,
// tenant and workflow. The child ID is <workflow_id>-<role>-<n>, n counting spawns of that role in that
// workflow from 1. It refuses a parent whose grant may not spawn the role, a role whose max_spawns the
// workflow has reached, and a child ID outside contracts.AgentIDPattern. A refusal stores nothing
// and does not advance the counter. The max_spawns check and the count are one step under p.mu, so of
// spawns that all passed CheckSpawn at once only max_spawns get a grant. The rest get an error wrapping
// errs.ErrSpawnLimit, which Spawn audits as the spawn_limit deny.
func (p *Policies) GrantFor(ctx context.Context, parent contracts.AgentIdentity, role string) (contracts.Grant, error) {
	return p.GrantForKey(ctx, parent, role, "")
}

// ForgetSpawnKey drops the child of one spawn key, so the next spawn with the key makes a new child. The
// child's grant and its count against max_spawns stay.
func (p *Policies) ForgetSpawnKey(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.children, key)
}

// replayLocked reports whether key already has a child with a stored grant. The caller holds p.mu.
func (p *Policies) replayLocked(key string) bool {
	if key == "" {
		return false
	}
	childID, ok := p.children[key]
	if !ok {
		return false
	}
	_, stored := p.grants[childID]
	return stored
}

// GrantForKey is GrantFor for one keyed spawn. A key that already has a child returns that child's
// stored grant unchanged, the same agent ID, and counts nothing against max_spawns. Any other key
// makes a new child as GrantFor does and remembers it under the key.
func (p *Policies) GrantForKey(_ context.Context, parent contracts.AgentIdentity, role, key string) (contracts.Grant, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	parentGrant, ok := p.grants[parent.AgentID]
	if !ok {
		return contracts.Grant{}, fmt.Errorf("gateway: no grant for parent agent %s", parent.AgentID)
	}
	if identityOf(parentGrant) != parent {
		return contracts.Grant{}, fmt.Errorf("gateway: grant of agent %s does not match its identity", parent.AgentID)
	}
	if GrantExpired(parentGrant, p.now()) || !contains(parentGrant.MaySpawn, role) {
		return contracts.Grant{}, fmt.Errorf("gateway: agent %s may not spawn %s", parent.AgentID, role)
	}
	if _, inCatalog := p.policy.Roles[role]; !inCatalog {
		return contracts.Grant{}, fmt.Errorf("gateway: role %s is not in the catalog", role)
	}
	if p.replayLocked(key) {
		return copyGrant(p.grants[p.children[key]]), nil
	}
	if p.spawnLimitReached(parentGrant.WorkflowID, role) {
		return contracts.Grant{}, fmt.Errorf("%w: workflow %s reached max_spawns of %s", errs.ErrSpawnLimit,
			parentGrant.WorkflowID, role)
	}
	counterKey := parentGrant.WorkflowID + "/" + role
	n := p.spawned[counterKey] + 1
	childID := contracts.ChildAgentID(parentGrant.WorkflowID, role, n)
	if err := checkAgentID(childID); err != nil {
		return contracts.Grant{}, err
	}
	p.spawned[counterKey] = n
	if _, exists := p.grants[childID]; exists {
		return contracts.Grant{}, fmt.Errorf("gateway: agent %s already has a grant", childID)
	}
	grant := p.buildGrant(contracts.AgentIdentity{
		AgentID:    childID,
		Role:       role,
		UserID:     parentGrant.UserID,
		Tenant:     parentGrant.Tenant,
		WorkflowID: parentGrant.WorkflowID,
	})
	p.grants[childID] = grant
	if key != "" {
		p.children[key] = childID
	}
	return copyGrant(grant), nil
}

// GrantForRoot builds and stores the grant of an agent with no parent. It checks the role, that the user
// is in the tenant, and that the workflow ID is refund-<user>-<order>. A second call for the same agent
// returns the stored grant unchanged, so it never refreshes a TTL or revives an ended grant.
func (p *Policies) GrantForRoot(_ context.Context, id contracts.AgentIdentity) (contracts.Grant, error) {
	if id.AgentID == "" {
		return contracts.Grant{}, fmt.Errorf("gateway: root grant needs an agent ID")
	}
	if _, ok := p.policy.Roles[id.Role]; !ok {
		return contracts.Grant{}, fmt.Errorf("gateway: role %s is not in the catalog", id.Role)
	}
	if tenant, ok := p.policy.tenantOf(id.UserID); !ok || tenant != id.Tenant {
		return contracts.Grant{}, fmt.Errorf("gateway: user %s is not in tenant %s", id.UserID, id.Tenant)
	}
	prefix := "refund-" + id.UserID + "-"
	if !strings.HasPrefix(id.WorkflowID, prefix) || len(id.WorkflowID) == len(prefix) {
		return contracts.Grant{}, fmt.Errorf("gateway: workflow %s is not a refund of user %s", id.WorkflowID, id.UserID)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if existing, ok := p.grants[id.AgentID]; ok {
		if identityOf(existing) != id {
			return contracts.Grant{}, fmt.Errorf("gateway: agent %s already has a grant for another identity", id.AgentID)
		}
		return copyGrant(existing), nil
	}
	grant := p.buildGrant(id)
	p.grants[id.AgentID] = grant
	return copyGrant(grant), nil
}

// WorkflowAgents returns the IDs of the workflow's own agents with a stored grant, sorted: the agents
// whose ID is <workflow_id>-<suffix> and whose grant names the workflow. Seeded agents that
// only share the workflow ID are not among them.
func (p *Policies) WorkflowAgents(workflowID string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.workflowAgents(workflowID)
}

func (p *Policies) workflowAgents(workflowID string) []string {
	agentIDs := []string{}
	for agentID, grant := range p.grants {
		if grant.WorkflowID == workflowID && strings.HasPrefix(agentID, workflowID+"-") {
			agentIDs = append(agentIDs, agentID)
		}
	}
	sort.Strings(agentIDs)
	return agentIDs
}

// ForgetWorkflow drops the grants of the workflow's own agents (WorkflowAgents) and the workflow's spawn
// counts, for a rerun, and returns the agent IDs it dropped.
func (p *Policies) ForgetWorkflow(workflowID string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	agentIDs := p.workflowAgents(workflowID)
	for _, agentID := range agentIDs {
		delete(p.grants, agentID)
	}
	for key := range p.spawned {
		if strings.HasPrefix(key, workflowID+"/") {
			delete(p.spawned, key)
		}
	}
	forget := map[string]bool{}
	for _, agentID := range agentIDs {
		forget[agentID] = true
	}
	for key := range p.children {
		if parent, _, _ := strings.Cut(key, "/"); forget[parent] {
			delete(p.children, key)
		}
	}
	return agentIDs
}

// Grant returns an agent's current grant.
func (p *Policies) Grant(_ context.Context, agentID string) (contracts.Grant, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	grant, ok := p.grants[agentID]
	if !ok {
		return contracts.Grant{}, fmt.Errorf("gateway: %w %s", errs.ErrGrantNotFound, agentID)
	}
	return copyGrant(grant), nil
}

// ExpireGrant ends an agent's grant at once.
func (p *Policies) ExpireGrant(_ context.Context, agentID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	grant, ok := p.grants[agentID]
	if !ok {
		return fmt.Errorf("gateway: %w %s", errs.ErrGrantNotFound, agentID)
	}
	now := p.now().UTC()
	if grant.ExpiresAt.IsZero() || grant.ExpiresAt.After(now) {
		grant.ExpiresAt = now
	}
	p.grants[agentID] = grant
	return nil
}

// NarrowGrant replaces a stored grant with a narrower one: a lower or equal token budget and tool-call
// cap, and an earlier or equal expiry. Identity, tier, tools, may_spawn and ends_on must not change.
// ApplySeed uses it to apply a seed agent's lowering overrides. Anything that widens is an error.
func (p *Policies) NarrowGrant(_ context.Context, narrowed contracts.Grant) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	stored, ok := p.grants[narrowed.AgentID]
	if !ok {
		return fmt.Errorf("gateway: %w %s", errs.ErrGrantNotFound, narrowed.AgentID)
	}
	if identityOf(stored) != identityOf(narrowed) || stored.Tier != narrowed.Tier || stored.EndsOn != narrowed.EndsOn ||
		!sameList(stored.Tools, narrowed.Tools) || !sameList(stored.MaySpawn, narrowed.MaySpawn) {
		return fmt.Errorf("gateway: narrowing agent %s may only change limits", narrowed.AgentID)
	}
	if narrowed.TokenBudget < 1 || narrowed.TokenBudget > stored.TokenBudget {
		return fmt.Errorf("gateway: token budget of agent %s may only be lowered", narrowed.AgentID)
	}
	if narrowed.MaxToolCalls < 1 || narrowed.MaxToolCalls > stored.MaxToolCalls {
		return fmt.Errorf("gateway: tool-call cap of agent %s may only be lowered", narrowed.AgentID)
	}
	if narrowed.ExpiresAt.IsZero() && !stored.ExpiresAt.IsZero() ||
		!stored.ExpiresAt.IsZero() && narrowed.ExpiresAt.After(stored.ExpiresAt) {
		return fmt.Errorf("gateway: grant TTL of agent %s may only be shortened", narrowed.AgentID)
	}
	p.grants[narrowed.AgentID] = copyGrant(narrowed)
	return nil
}

// grantOf returns the stored grant of a verified identity. A grant whose identity differs from the
// verified one is a fault, never a decision.
func (p *Policies) grantOf(id contracts.AgentIdentity) (contracts.Grant, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	grant, ok := p.grants[id.AgentID]
	if !ok {
		return contracts.Grant{}, false, nil
	}
	if identityOf(grant) != id {
		return contracts.Grant{}, false, fmt.Errorf("gateway: grant of agent %s does not match its identity", id.AgentID)
	}
	return copyGrant(grant), true, nil
}

// ListsTool reports whether the stored grant of a verified identity lists tool. It decides nothing: it
// only picks the body check that applies before the cap. A missing or mismatched grant lists
// nothing, so the call goes on to the cap and CheckTool.
func (p *Policies) ListsTool(id contracts.AgentIdentity, tool string) bool {
	grant, ok, err := p.grantOf(id)
	if err != nil || !ok {
		return false
	}
	return p.toolGranted(grant, tool)
}

func (p *Policies) toolGranted(grant contracts.Grant, tool string) bool {
	if neverGranted[tool] || !p.KnownTool(tool) {
		return false
	}
	return contains(grant.Tools, tool)
}

func (p *Policies) buildGrant(id contracts.AgentIdentity) contracts.Grant {
	template := p.policy.Roles[id.Role]
	grant := contracts.Grant{
		AgentID:      id.AgentID,
		Role:         id.Role,
		UserID:       id.UserID,
		Tenant:       id.Tenant,
		WorkflowID:   id.WorkflowID,
		Tier:         template.Tier,
		Tools:        append([]string{}, template.Tools...),
		MaySpawn:     append([]string{}, template.MaySpawn...),
		TokenBudget:  template.TokenBudget,
		MaxToolCalls: p.MaxToolCalls(id.Role),
		EndsOn:       template.EndsOn,
	}
	if template.GrantTTLSeconds > 0 {
		grant.ExpiresAt = p.now().UTC().Add(time.Duration(template.GrantTTLSeconds) * time.Second)
	}
	return grant
}

func identityOf(grant contracts.Grant) contracts.AgentIdentity {
	return contracts.AgentIdentity{
		AgentID:    grant.AgentID,
		Role:       grant.Role,
		UserID:     grant.UserID,
		Tenant:     grant.Tenant,
		WorkflowID: grant.WorkflowID,
	}
}

func copyGrant(grant contracts.Grant) contracts.Grant {
	grant.Tools = append([]string{}, grant.Tools...)
	grant.MaySpawn = append([]string{}, grant.MaySpawn...)
	return grant
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
