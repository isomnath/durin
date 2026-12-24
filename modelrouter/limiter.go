package modelrouter

import (
	"sync"
	"time"
)

// tokenWindow is the span the primary's token limit counts over.
const tokenWindow = time.Minute

// usage is the tokens one served call added to the window.
type usage struct {
	at     time.Time
	tokens int
}

// TokenLimiter counts the tokens the primary provider served in the last minute, as a rolling window. The
// router asks it before each call whether the primary still has room. It lives in memory, so the count is
// per durin process and starts at zero on a restart.
type TokenLimiter struct {
	mu     sync.Mutex
	limit  int
	now    func() time.Time
	served []usage
	total  int
	// held is the estimated input of the calls the primary is serving right now.
	held int
}

// NewTokenLimiter builds a limiter of limit tokens per minute. A limit of zero or less means no limit.
// A nil now uses time.Now.
func NewTokenLimiter(limit int, now func() time.Time) *TokenLimiter {
	if now == nil {
		now = time.Now
	}
	if limit < 0 {
		limit = 0
	}
	return &TokenLimiter{limit: limit, now: now}
}

// Limit returns the tokens per minute, zero when there is no limit.
func (limiter *TokenLimiter) Limit() int {
	return limiter.limit
}

// Reserve reports whether a call of about estimate input tokens still fits the last minute's limit, and
// when it does it holds the estimate until Settle. The hold is what keeps calls that arrive together from
// all passing the check before any of them is counted. With no limit it is always true.
func (limiter *TokenLimiter) Reserve(estimate int) bool {
	if limiter.limit == 0 {
		return true
	}
	if estimate < 0 {
		estimate = 0
	}
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	limiter.expire()
	if limiter.total+limiter.held+estimate > limiter.limit {
		return false
	}
	limiter.held += estimate
	return true
}

// Settle ends the hold of a reserved call and counts the tokens the primary really served, zero when the
// call failed. The estimate must be the one given to Reserve.
func (limiter *TokenLimiter) Settle(estimate, served int) {
	if limiter.limit == 0 {
		limiter.Add(served)
		return
	}
	if estimate < 0 {
		estimate = 0
	}
	limiter.mu.Lock()
	limiter.held -= estimate
	if limiter.held < 0 {
		limiter.held = 0
	}
	limiter.mu.Unlock()
	limiter.Add(served)
}

// Add counts tokens the primary just served and returns the window's total.
func (limiter *TokenLimiter) Add(tokens int) int {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	limiter.expire()
	if tokens > 0 {
		limiter.served = append(limiter.served, usage{at: limiter.now(), tokens: tokens})
		limiter.total += tokens
	}
	return limiter.total
}

// Used returns the tokens the primary served in the last minute.
func (limiter *TokenLimiter) Used() int {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	limiter.expire()
	return limiter.total
}

// expire drops every entry older than the window. The caller holds the lock.
func (limiter *TokenLimiter) expire() {
	cutoff := limiter.now().Add(-tokenWindow)
	drop := 0
	for drop < len(limiter.served) && !limiter.served[drop].at.After(cutoff) {
		limiter.total -= limiter.served[drop].tokens
		drop++
	}
	if drop > 0 {
		limiter.served = append(limiter.served[:0], limiter.served[drop:]...)
	}
}
