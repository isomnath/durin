package modelrouter

import (
	"context"

	"github.com/stretchr/testify/mock"

	"github.com/isomnath/durin/contracts"
)

// MockModelProvider is a hand-written testify mock of ModelProvider.
type MockModelProvider struct {
	mock.Mock
}

// Name records the call and returns the stubbed provider name.
func (m *MockModelProvider) Name() string {
	args := m.Called()
	return args.String(0)
}

// Complete records the call and returns the stubbed response and error.
func (m *MockModelProvider) Complete(ctx context.Context, req contracts.ModelRequest) (contracts.ModelResponse, error) {
	args := m.Called(ctx, req)
	return args.Get(0).(contracts.ModelResponse), args.Error(1)
}

// MockSecretStore is a hand-written testify mock of SecretStore.
type MockSecretStore struct {
	mock.Mock
}

// Get records the call and returns the stubbed value and error.
func (m *MockSecretStore) Get(key string) (string, error) {
	args := m.Called(key)
	return args.String(0), args.Error(1)
}

var _ ModelProvider = (*MockModelProvider)(nil)
var _ SecretStore = (*MockSecretStore)(nil)
