// Package store is the mock provider's in-memory payment state: the seeded payment methods
// and the consumed idempotency keys. State lives for the life of the process.
package store

import (
	"fmt"
	"strconv"
	"sync"

	"github.com/isomnath/durin/mockprovider/contracts"
	"github.com/isomnath/durin/mockprovider/errs"
)

type seedUser struct {
	userID  string
	methods []contracts.PaymentMethod
}

// seed is the pinned seed, in order.
var seed = []seedUser{
	{userID: "user-a", methods: []contracts.PaymentMethod{
		{ID: "pm-a-card", Type: contracts.MethodTypeCard, Status: contracts.MethodStatusActive},
		{ID: "pm-a-card-expired", Type: contracts.MethodTypeCard, Status: contracts.MethodStatusExpired},
		{ID: "pm-a-wallet", Type: contracts.MethodTypeWallet, Status: contracts.MethodStatusActive},
	}},
	{userID: "user-b", methods: []contracts.PaymentMethod{
		{ID: "pm-b-card", Type: contracts.MethodTypeCard, Status: contracts.MethodStatusActive},
	}},
}

// SwarmUsers is the number of swarm users, user-s001 to user-s100. Each has one active card,
// pm-s001-card to pm-s100-card. They are the users of the happy path load scenario and share nothing
// with the pinned seed above.
const SwarmUsers = 100

func swarmSeed() []seedUser {
	users := make([]seedUser, 0, SwarmUsers)
	for n := 1; n <= SwarmUsers; n++ {
		users = append(users, seedUser{userID: fmt.Sprintf("user-s%03d", n), methods: []contracts.PaymentMethod{
			{ID: fmt.Sprintf("pm-s%03d-card", n), Type: contracts.MethodTypeCard, Status: contracts.MethodStatusActive},
		}})
	}
	return users
}

// Store holds the seed and the consumed keys. Payout runs every check and the consume under one
// lock, so concurrent payouts on one key pay exactly once.
type Store struct {
	mu       sync.Mutex
	methods  map[string][]contracts.PaymentMethod
	consumed map[string]int
	payouts  int
}

// NewStore returns a store holding the pinned seed, the swarm users and no payouts.
func NewStore() *Store {
	methods := make(map[string][]contracts.PaymentMethod, len(seed)+SwarmUsers)
	for _, user := range append(append([]seedUser(nil), seed...), swarmSeed()...) {
		methods[user.userID] = append([]contracts.PaymentMethod(nil), user.methods...)
	}
	return &Store{methods: methods, consumed: map[string]int{}}
}

// PaymentMethods returns a copy of the user's methods in seed order, or ErrUserNotFound.
func (s *Store) PaymentMethods(userID string) ([]contracts.PaymentMethod, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	methods, ok := s.methods[userID]
	if !ok {
		return nil, errs.ErrUserNotFound
	}
	return append([]contracts.PaymentMethod(nil), methods...), nil
}

// Payout pays userID on paymentMethodID under idempotencyKey. Checked in order: a consumed
// key is ErrDuplicatePayout, a method that is not one of the user's (an unknown user has none) is
// ErrPaymentMethodNotOwned, a method that is not active is ErrPaymentMethodInactive. Only success
// consumes the key and advances the payout number.
func (s *Store) Payout(idempotencyKey, userID, paymentMethodID string) (contracts.PayoutResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.consumed[idempotencyKey] > 0 {
		return contracts.PayoutResponse{}, errs.ErrDuplicatePayout
	}
	method, owned := s.findMethod(userID, paymentMethodID)
	if !owned {
		return contracts.PayoutResponse{}, errs.ErrPaymentMethodNotOwned
	}
	if method.Status != contracts.MethodStatusActive {
		return contracts.PayoutResponse{}, errs.ErrPaymentMethodInactive
	}

	s.consumed[idempotencyKey]++
	s.payouts++
	return contracts.PayoutResponse{
		PayoutID:        "po-" + strconv.Itoa(s.payouts),
		IdempotencyKey:  idempotencyKey,
		PaymentMethodID: paymentMethodID,
	}, nil
}

// Count returns how many payouts were made on idempotencyKey (0 or 1).
func (s *Store) Count(idempotencyKey string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.consumed[idempotencyKey]
}

func (s *Store) findMethod(userID, paymentMethodID string) (contracts.PaymentMethod, bool) {
	for _, method := range s.methods[userID] {
		if method.ID == paymentMethodID {
			return method, true
		}
	}
	return contracts.PaymentMethod{}, false
}
