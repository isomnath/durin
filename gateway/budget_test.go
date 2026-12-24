package gateway

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/errs"
)

type BudgetTestSuite struct {
	suite.Suite
	ctx     context.Context
	budgets *TokenBudgets
}

func (suite *BudgetTestSuite) SetupTest() {
	suite.ctx = context.Background()
	suite.budgets = NewTokenBudgets()
}

func (suite *BudgetTestSuite) remaining(agentID string) (int, int) {
	used, budget, err := suite.budgets.Remaining(suite.ctx, agentID)
	suite.Require().NoError(err)
	return used, budget
}

// open opens an agent alone in its own workflow, with a pool as large as its budget, so the agent's
// own account is the limit.
func (suite *BudgetTestSuite) open(agentID string, budget int) error {
	return suite.budgets.Open(suite.ctx, agentID, "wf-"+agentID, budget, budget)
}

// hold reserves tokens of output with no input estimate and returns the reservation and its hold.
func (suite *BudgetTestSuite) hold(agentID string, tokens int) (string, int, error) {
	reservationID, held, _, err := suite.budgets.reserve(agentID, 0, tokens)
	return reservationID, held, err
}

// call reserves the 1024-token default and settles the stand-in model's 100 in and 50 out.
func (suite *BudgetTestSuite) call(agentID string) error {
	reservationID, err := suite.budgets.Reserve(suite.ctx, agentID, 1024)
	if err != nil {
		return err
	}
	return suite.budgets.Settle(suite.ctx, reservationID, contracts.Usage{TokensIn: 100, TokensOut: 50})
}

func (suite *BudgetTestSuite) TestReserveRefusesWhenSpent() {
	suite.Require().NoError(suite.open("gateway-fixture-budget", 600))
	for i := 1; i <= 4; i++ {
		suite.Require().NoError(suite.call("gateway-fixture-budget"), "call %d", i)
	}
	used, budget := suite.remaining("gateway-fixture-budget")
	suite.Equal(600, used)
	suite.Equal(600, budget)
	for i := 0; i < 2; i++ {
		_, err := suite.budgets.Reserve(suite.ctx, "gateway-fixture-budget", 1024)
		suite.True(errors.Is(err, errs.ErrBudgetExhausted))
		suite.Equal(errs.PublicBudgetExhausted, errs.Public(err))
		status, reason, ok := errs.Classify(err)
		suite.True(ok)
		suite.Equal(contracts.ErrorBudgetExhausted, status)
		suite.Equal(contracts.ReasonBudgetExhausted, reason)
	}
}

func (suite *BudgetTestSuite) TestReserveRefusesWhileHoldsCoverTheBudget() {
	suite.Require().NoError(suite.open("a", 100))
	_, held, err := suite.hold("a", 1024)
	suite.Require().NoError(err)
	suite.Equal(100, held)
	_, err = suite.budgets.Reserve(suite.ctx, "a", 1)
	suite.True(errors.Is(err, errs.ErrBudgetExhausted))
}

func (suite *BudgetTestSuite) TestReserveRefusesAgentWithoutBudget() {
	_, err := suite.budgets.Reserve(suite.ctx, "nobody", 10)
	suite.True(errors.Is(err, errs.ErrBudgetExhausted))
	_, _, err = suite.budgets.Remaining(suite.ctx, "nobody")
	suite.Error(err)
}

func (suite *BudgetTestSuite) TestReserveRejectsNonPositiveRequest() {
	suite.Require().NoError(suite.open("a", 100))
	for _, tokens := range []int{0, -5} {
		_, err := suite.budgets.Reserve(suite.ctx, "a", tokens)
		suite.Error(err)
		suite.False(errors.Is(err, errs.ErrBudgetExhausted))
	}
	suite.Error(suite.open("b", 0))
}

func (suite *BudgetTestSuite) TestReserveCapsAtRemaining() {
	suite.Require().NoError(suite.open("a", 1000))
	first, held, err := suite.hold("a", 1024)
	suite.Require().NoError(err)
	suite.Equal(1000, held)
	used, _ := suite.remaining("a")
	suite.Equal(1000, used)
	suite.Require().NoError(suite.budgets.Settle(suite.ctx, first, contracts.Usage{TokensIn: 100, TokensOut: 50}))

	_, held, err = suite.hold("a", 1024)
	suite.Require().NoError(err)
	suite.Equal(850, held)
	_, held, err = suite.hold("b-missing", 1)
	suite.Error(err)
	suite.Equal(0, held)

	suite.Require().NoError(suite.open("c", 5000))
	_, held, err = suite.hold("c", 1024)
	suite.Require().NoError(err)
	suite.Equal(1024, held)
}

func (suite *BudgetTestSuite) TestSettleChargesActualUsage() {
	suite.Require().NoError(suite.open("a", 1000))
	reservationID, err := suite.budgets.Reserve(suite.ctx, "a", 500)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.budgets.Settle(suite.ctx, reservationID, contracts.Usage{TokensIn: 30, TokensOut: 12, CostUSD: 0.5}))
	used, budget := suite.remaining("a")
	suite.Equal(42, used)
	suite.Equal(1000, budget)

	suite.Error(suite.budgets.Settle(suite.ctx, reservationID, contracts.Usage{TokensIn: 30}))
	suite.Error(suite.budgets.Settle(suite.ctx, "a#999", contracts.Usage{TokensIn: 30}))
	used, _ = suite.remaining("a")
	suite.Equal(42, used)

	// Usage past the hold and the budget is charged in full, so the next reserve is refused.
	over, err := suite.budgets.Reserve(suite.ctx, "a", 10)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.budgets.Settle(suite.ctx, over, contracts.Usage{TokensIn: 900, TokensOut: 100}))
	used, _ = suite.remaining("a")
	suite.Equal(1042, used)
	_, err = suite.budgets.Reserve(suite.ctx, "a", 1)
	suite.True(errors.Is(err, errs.ErrBudgetExhausted))

	// Negative counts are charged as 0.
	suite.Require().NoError(suite.open("n", 100))
	negative, err := suite.budgets.Reserve(suite.ctx, "n", 50)
	suite.Require().NoError(err)
	suite.Require().NoError(suite.budgets.Settle(suite.ctx, negative, contracts.Usage{TokensIn: -500, TokensOut: 5}))
	used, _ = suite.remaining("n")
	suite.Equal(5, used)
}

func (suite *BudgetTestSuite) TestOpenIsIdempotentAcrossRespawn() {
	suite.Require().NoError(suite.open("a", 600))
	suite.Require().NoError(suite.call("a"))
	suite.Require().NoError(suite.call("a"))
	suite.Require().NoError(suite.open("a", 600))
	used, budget := suite.remaining("a")
	suite.Equal(300, used)
	suite.Equal(600, budget)
	suite.Require().NoError(suite.open("a", 5000))
	used, budget = suite.remaining("a")
	suite.Equal(300, used)
	suite.Equal(600, budget)
}

func (suite *BudgetTestSuite) TestConcurrentReservesNeverExceedBudget() {
	agents := []string{"a", "b", "c"}
	for _, agentID := range agents {
		suite.Require().NoError(suite.open(agentID, 10000))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	held := map[string]int{}
	refused := map[string]int{}
	ids := map[string]bool{}
	for i := 0; i < 600; i++ {
		agentID := agents[i%len(agents)]
		wg.Add(1)
		go func() {
			defer wg.Done()
			reservationID, hold, err := suite.hold(agentID, 70)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if errors.Is(err, errs.ErrBudgetExhausted) {
					refused[agentID]++
				}
				return
			}
			held[agentID] += hold
			ids[reservationID] = true
		}()
	}
	wg.Wait()
	for _, agentID := range agents {
		suite.Equal(10000, held[agentID], agentID)
		suite.Equal(200-143, refused[agentID], agentID)
		used, budget := suite.remaining(agentID)
		suite.Equal(budget, used, agentID)
	}
	suite.Len(ids, 3*143)

	// Settling concurrently while reserving keeps every account consistent.
	for reservationID := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			suite.NoError(suite.budgets.Settle(suite.ctx, id, contracts.Usage{TokensIn: 1}))
			_, _ = suite.budgets.Reserve(suite.ctx, "a", 1)
		}(reservationID)
	}
	wg.Wait()
	usedB, _ := suite.remaining("b")
	suite.Equal(143, usedB, fmt.Sprintf("b settled %d reservations", 143))
	usedA, budgetA := suite.remaining("a")
	suite.LessOrEqual(usedA, budgetA)
}

func (suite *BudgetTestSuite) TestSettleWithZeroUsageReleasesHold() {
	suite.Require().NoError(suite.open("agent-a", 600))
	reservationID, held, err := suite.hold("agent-a", 1024)
	suite.Require().NoError(err)
	suite.Equal(600, held)
	used, _ := suite.remaining("agent-a")
	suite.Equal(600, used)

	suite.Require().NoError(suite.budgets.Settle(suite.ctx, reservationID, contracts.Usage{}))

	used, budget := suite.remaining("agent-a")
	suite.Equal(0, used)
	suite.Equal(600, budget)
	_, held, err = suite.hold("agent-a", 1024)
	suite.Require().NoError(err)
	suite.Equal(600, held)
}

func (suite *BudgetTestSuite) TestReserveHoldsTheEstimatePlusOutputAndRefusesAnEstimateThatLeavesNoOutput() {
	suite.Require().NoError(suite.open("a", 1000))
	first, held, allowance, err := suite.budgets.reserve("a", 200, 500)
	suite.Require().NoError(err)
	suite.Equal(700, held)
	suite.Equal(500, allowance)
	_, held, allowance, err = suite.budgets.reserve("a", 200, 500)
	suite.Require().NoError(err)
	suite.Equal(300, held, "the second hold is clipped to what remains")
	suite.Equal(100, allowance)
	suite.Require().NoError(suite.budgets.Settle(suite.ctx, first, contracts.Usage{}))
	_, _, _, err = suite.budgets.reserve("a", 700, 1)
	suite.True(errors.Is(err, errs.ErrBudgetExhausted), "an estimate equal to what remains leaves no output token")
	_, held, allowance, err = suite.budgets.reserve("a", 699, 500)
	suite.Require().NoError(err)
	suite.Equal(700, held)
	suite.Equal(1, allowance)
}

func (suite *BudgetTestSuite) TestEveryReserveAlsoDrawsOnTheWorkflowPool() {
	suite.Require().NoError(suite.budgets.Open(suite.ctx, "root", "wf", 2000, 3000))
	suite.Require().NoError(suite.budgets.Open(suite.ctx, "child-1", "wf", 2000, 99999))
	suite.Require().NoError(suite.budgets.Open(suite.ctx, "child-2", "wf", 2000, 1))
	used, size, err := suite.budgets.PoolRemaining(suite.ctx, "wf")
	suite.Require().NoError(err)
	suite.Equal(0, used)
	suite.Equal(3000, size, "the first Open sizes the pool and later Opens keep it")

	for _, step := range []struct {
		agentID string
		held    int
	}{{"root", 2000}, {"child-1", 1000}} {
		reservationID, held, err := suite.hold(step.agentID, 2000)
		suite.Require().NoError(err)
		suite.Equal(step.held, held, step.agentID)
		suite.Require().NoError(suite.budgets.Settle(suite.ctx, reservationID, contracts.Usage{TokensIn: held}))
	}
	used, _, err = suite.budgets.PoolRemaining(suite.ctx, "wf")
	suite.Require().NoError(err)
	suite.Equal(3000, used)
	childUsed, _ := suite.remaining("child-1")
	suite.Equal(1000, childUsed, "child-1 was clipped by the pool, not by its own budget")

	_, err = suite.budgets.Reserve(suite.ctx, "child-2", 1)
	suite.True(errors.Is(err, errs.ErrBudgetExhausted), "a fresh child of a spent workflow gets nothing")
}

func (suite *BudgetTestSuite) TestSettleReturnsTheUnusedHoldToTheAgentAndThePool() {
	suite.Require().NoError(suite.budgets.Open(suite.ctx, "a", "wf", 1000, 1500))
	reservationID, held, _, err := suite.budgets.reserve("a", 100, 900)
	suite.Require().NoError(err)
	suite.Equal(1000, held)
	poolUsed, _, err := suite.budgets.PoolRemaining(suite.ctx, "wf")
	suite.Require().NoError(err)
	suite.Equal(1000, poolUsed)

	suite.Require().NoError(suite.budgets.Settle(suite.ctx, reservationID, contracts.Usage{TokensIn: 100, TokensOut: 20}))

	used, _ := suite.remaining("a")
	suite.Equal(120, used)
	poolUsed, _, err = suite.budgets.PoolRemaining(suite.ctx, "wf")
	suite.Require().NoError(err)
	suite.Equal(120, poolUsed)
}

func (suite *BudgetTestSuite) TestOpenRefusesAnAgentWithoutAWorkflowPool() {
	suite.Error(suite.budgets.Open(suite.ctx, "a", "", 100, 100))
	suite.Error(suite.budgets.Open(suite.ctx, "a", "wf", 100, 0))
	_, err := suite.budgets.Reserve(suite.ctx, "a", 1)
	suite.True(errors.Is(err, errs.ErrBudgetExhausted))
	_, _, err = suite.budgets.PoolRemaining(suite.ctx, "wf")
	suite.Error(err)
}

func TestBudgetTestSuite(t *testing.T) {
	suite.Run(t, new(BudgetTestSuite))
}
