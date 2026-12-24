package modelrouter

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type TokenLimiterTestSuite struct {
	suite.Suite
	clock time.Time
}

func TestTokenLimiterTestSuite(t *testing.T) {
	suite.Run(t, new(TokenLimiterTestSuite))
}

func (suite *TokenLimiterTestSuite) SetupTest() {
	suite.clock = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
}

func (suite *TokenLimiterTestSuite) limiter(limit int) *TokenLimiter {
	return NewTokenLimiter(limit, func() time.Time { return suite.clock })
}

func (suite *TokenLimiterTestSuite) TestAllowsUpToTheLimitIncludingTheEstimate() {
	limiter := suite.limiter(1000)
	limiter.Add(700)

	suite.False(limiter.Reserve(301))
	suite.True(limiter.Reserve(300), "700 + 300 is exactly the limit")
	suite.Equal(700, limiter.Used(), "a hold is not yet served tokens")
}

func (suite *TokenLimiterTestSuite) TestWindowRollsEntryByEntry() {
	limiter := suite.limiter(1000)
	limiter.Add(400)
	suite.clock = suite.clock.Add(30 * time.Second)
	limiter.Add(500)

	suite.clock = suite.clock.Add(29 * time.Second)
	suite.Equal(900, limiter.Used())
	suite.clock = suite.clock.Add(time.Second)
	suite.Equal(500, limiter.Used(), "the first entry is one minute old and leaves")
	suite.clock = suite.clock.Add(30 * time.Second)
	suite.Equal(0, limiter.Used())
	suite.True(limiter.Reserve(1000))
}

func (suite *TokenLimiterTestSuite) TestZeroOrNegativeLimitNeverRefuses() {
	for _, limit := range []int{0, -5} {
		limiter := suite.limiter(limit)
		limiter.Add(1 << 30)
		suite.True(limiter.Reserve(1<<30), "limit %d", limit)
		suite.Equal(0, limiter.Limit())
	}
}

func (suite *TokenLimiterTestSuite) TestNegativeTokensAndEstimatesCountAsZero() {
	limiter := suite.limiter(100)

	suite.Equal(0, limiter.Add(-50))
	suite.True(limiter.Reserve(-1))
	limiter.Add(100)
	suite.True(limiter.Reserve(-1), "a negative estimate adds nothing")
	suite.False(limiter.Reserve(1))
}

func (suite *TokenLimiterTestSuite) TestCallsInFlightHoldTheirEstimateUntilSettled() {
	limiter := suite.limiter(1000)

	suite.True(limiter.Reserve(400))
	suite.True(limiter.Reserve(400))
	suite.False(limiter.Reserve(400), "two calls in flight already hold 800")

	limiter.Settle(400, 0)
	suite.True(limiter.Reserve(400), "a failed call gives its hold back and counts nothing")
	limiter.Settle(400, 700)
	suite.Equal(700, limiter.Used())
	suite.False(limiter.Reserve(1), "700 served plus 400 still held")
	limiter.Settle(400, 0)
	suite.True(limiter.Reserve(300))
}

func (suite *TokenLimiterTestSuite) TestConcurrentReservesNeverPassTheLimit() {
	limiter := NewTokenLimiter(1000, nil)
	var wait sync.WaitGroup
	var mu sync.Mutex
	passed := 0
	for i := 0; i < 200; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if limiter.Reserve(100) {
				mu.Lock()
				passed++
				mu.Unlock()
			}
		}()
	}
	wait.Wait()

	suite.Equal(10, passed)
}

func (suite *TokenLimiterTestSuite) TestConcurrentAddsLoseNothing() {
	limiter := NewTokenLimiter(1000000, nil)
	var wait sync.WaitGroup
	for i := 0; i < 200; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			limiter.Add(7)
		}()
	}
	wait.Wait()

	suite.Equal(1400, limiter.Used())
}
