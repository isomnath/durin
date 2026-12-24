package gateway

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

// TokenBudgets is the in-memory Budget: one account per agent ID and one pool per workflow ID, behind
// one lock. Every reserve draws on both the agent's account and its workflow's pool, so spawning more
// children does not multiply what one workflow may spend. A reserve holds min(asked, remaining) tokens,
// where remaining is the smaller of the two, settle replaces the hold with the real usage in both, and
// an agent or a workflow with nothing remaining is refused. A durin restart resets
// every account and pool (known gap).
type TokenBudgets struct {
	mu           sync.Mutex
	accounts     map[string]*budgetAccount
	pools        map[string]*budgetAccount
	reservations map[string]string
	sequence     atomic.Uint64
}

// budgetAccount is one agent's budget or one workflow's pool. used is the settled usage, holds the open
// reservations. workflowID names the pool an agent account draws on, empty for a pool.
type budgetAccount struct {
	budget     int
	used       int
	holds      map[string]int
	workflowID string
}

var _ Budget = (*TokenBudgets)(nil)

// NewTokenBudgets builds an empty budget store.
func NewTokenBudgets() *TokenBudgets {
	return &TokenBudgets{
		accounts:     map[string]*budgetAccount{},
		pools:        map[string]*budgetAccount{},
		reservations: map[string]string{},
	}
}

// Open sets an agent's budget and opens its workflow's pool with poolBudget. Both are idempotent: a
// second Open for the same agent changes nothing, so a respawned pod keeps what its agent ID already
// used and never gets a fresh or larger allowance, and a pool keeps the size and usage it was opened
// with whichever agent of the workflow opens it again.
func (b *TokenBudgets) Open(_ context.Context, agentID, workflowID string, budget, poolBudget int) error {
	if budget < 1 {
		return fmt.Errorf("gateway: budget of agent %s must be at least 1", agentID)
	}
	if workflowID == "" || poolBudget < 1 {
		return fmt.Errorf("gateway: agent %s needs a workflow pool of at least 1 token", agentID)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.pools[workflowID]; !ok {
		b.pools[workflowID] = &budgetAccount{budget: poolBudget, holds: map[string]int{}}
	}
	if _, ok := b.accounts[agentID]; !ok {
		b.accounts[agentID] = &budgetAccount{budget: budget, holds: map[string]int{}, workflowID: workflowID}
	}
	return nil
}

// Reserve holds min(tokens, remaining) for one model call, where remaining is the smaller of the
// agent's and the workflow pool's budget minus settled usage minus open holds. It refuses with
// errs.ErrBudgetExhausted when remaining is 0 or less, and for an agent that has no budget open.
func (b *TokenBudgets) Reserve(_ context.Context, agentID string, tokens int) (string, error) {
	if tokens < 1 {
		return "", fmt.Errorf("gateway: reserve for agent %s must ask for at least 1 token", agentID)
	}
	reservationID, _, _, err := b.reserve(agentID, 0, tokens)
	return reservationID, err
}

// reserve holds one model call: the input estimate plus up to maxTokens of output, in the agent's
// account and in its workflow's pool. It refuses with errs.ErrBudgetExhausted when the estimate does
// not leave at least one output token in what remains. The hold is min(estimate + maxTokens,
// remaining) and allowance is the hold minus the estimate, the MaxTokens the router gets.
func (b *TokenBudgets) reserve(agentID string, estimate, maxTokens int) (string, int, int, error) {
	if maxTokens < 1 || estimate < 0 {
		return "", 0, 0, fmt.Errorf("gateway: reserve for agent %s must ask for at least 1 output token", agentID)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	account := b.accounts[agentID]
	if account == nil {
		return "", 0, 0, fmt.Errorf("%w: no budget open for agent %s", errs.ErrBudgetExhausted, agentID)
	}
	pool := b.pools[account.workflowID]
	if pool == nil {
		return "", 0, 0, fmt.Errorf("%w: no pool open for workflow %s", errs.ErrBudgetExhausted, account.workflowID)
	}
	remaining := account.remaining()
	if fromPool := pool.remaining(); fromPool < remaining {
		remaining = fromPool
	}
	if remaining <= estimate {
		return "", 0, 0, fmt.Errorf("%w: agent %s", errs.ErrBudgetExhausted, agentID)
	}
	hold := estimate + maxTokens
	if remaining < hold {
		hold = remaining
	}
	reservationID := fmt.Sprintf("%s#%d", agentID, b.sequence.Add(1))
	account.holds[reservationID] = hold
	pool.holds[reservationID] = hold
	b.reservations[reservationID] = agentID
	return reservationID, hold, hold - estimate, nil
}

// Settle replaces a reservation's hold with the call's real usage, tokens_in plus tokens_out. Usage may
// exceed the hold, so used may pass the budget, and the next Reserve is refused. Negative counts from a
// provider are charged as 0. Settling an unknown or already settled reservation is an error.
func (b *TokenBudgets) Settle(_ context.Context, reservationID string, usage contracts.Usage) error {
	return b.settle(reservationID, nonNegative(usage.TokensIn)+nonNegative(usage.TokensOut))
}

// settle replaces a reservation's hold with charged tokens, in the agent's account and its pool.
func (b *TokenBudgets) settle(reservationID string, charged int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	agentID, ok := b.reservations[reservationID]
	delete(b.reservations, reservationID)
	account := b.accounts[agentID]
	if !ok || account == nil {
		return fmt.Errorf("gateway: unknown reservation %s", reservationID)
	}
	charged = nonNegative(charged)
	delete(account.holds, reservationID)
	account.used += charged
	if pool := b.pools[account.workflowID]; pool != nil {
		delete(pool.holds, reservationID)
		pool.used += charged
	}
	return nil
}

// Remaining returns an agent's committed tokens (settled usage plus open holds) and its budget, so
// budget minus used is what the agent's own account still allows.
func (b *TokenBudgets) Remaining(_ context.Context, agentID string) (int, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	account := b.accounts[agentID]
	if account == nil {
		return 0, 0, fmt.Errorf("gateway: no budget open for agent %s", agentID)
	}
	return account.used + account.held(), account.budget, nil
}

// ForgetWorkflow drops the agents' accounts, their open reservations and the workflow's pool (a rerun
// of the workflow). Accounts of other agents that draw on the pool, such as seeded agents, stay
// and draw on the pool the next Open of the workflow opens.
func (b *TokenBudgets) ForgetWorkflow(_ context.Context, workflowID string, agentIDs []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	forget := map[string]bool{}
	for _, agentID := range agentIDs {
		forget[agentID] = true
		delete(b.accounts, agentID)
	}
	for reservationID, agentID := range b.reservations {
		if forget[agentID] {
			delete(b.reservations, reservationID)
		}
	}
	delete(b.pools, workflowID)
}

// PoolRemaining returns a workflow pool's committed tokens and its size.
func (b *TokenBudgets) PoolRemaining(_ context.Context, workflowID string) (int, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	pool := b.pools[workflowID]
	if pool == nil {
		return 0, 0, fmt.Errorf("gateway: no pool open for workflow %s", workflowID)
	}
	return pool.used + pool.held(), pool.budget, nil
}

// remaining is the budget minus settled usage minus open holds. The caller holds b.mu.
func (account *budgetAccount) remaining() int {
	return account.budget - account.used - account.held()
}

// held sums the open holds. The caller holds b.mu.
func (account *budgetAccount) held() int {
	total := 0
	for _, hold := range account.holds {
		total += hold
	}
	return total
}

func nonNegative(value int) int {
	if value < 0 {
		return 0
	}
	return value
}
