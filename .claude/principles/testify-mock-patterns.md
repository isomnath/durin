# Hand-written testify mocks

Mocks in this repository are written by hand with `testify/mock`. No mock generator is used, so a mock is ordinary code that a reader can follow and a reviewer can check.

## Where mocks live

Each interface is declared in the package that consumes it. The mock for that interface lives in a `mocks.go` or `*_mocks.go` file in the same package. A mock is never shared across packages, because each consumer declares only the methods it needs.

## How to write a mock

A mock embeds `mock.Mock`, records the call with `Called`, and returns the configured values.

```go
// gateway/mocks.go
package gateway

import (
    "context"

    "github.com/stretchr/testify/mock"
)

// MockSecretStore is a hand-written testify mock of SecretStore.
type MockSecretStore struct {
    mock.Mock
}

// Get records the call and returns the stubbed value and error.
func (m *MockSecretStore) Get(key string) (string, error) {
    args := m.Called(key)
    return args.String(0), args.Error(1)
}

// MockTokenReviewer is a hand-written testify mock of TokenReviewer.
type MockTokenReviewer struct {
    mock.Mock
}

// Review records the call and returns the stubbed username and error.
func (m *MockTokenReviewer) Review(ctx context.Context, token string) (string, error) {
    args := m.Called(ctx, token)
    return args.String(0), args.Error(1)
}
```

When a method returns a pointer or an interface, guard the type assertion so that a nil return does not panic.

## How to use a mock in a suite

Create fresh mocks in `SetupTest`, so that no expectation leaks between tests. Assert expectations in `TearDownTest`, so that a call that never happened fails the test.

```go
func (suite *VerifierTestSuite) SetupTest() {
    suite.reviewer = new(MockTokenReviewer)
}

func (suite *VerifierTestSuite) TearDownTest() {
    suite.reviewer.AssertExpectations(suite.T())
}
```

## Rules

1. Bound every expectation with `Once` or `Times`, so that an unexpected extra call fails the test.
2. Prefer exact arguments. Use `mock.Anything` only for values the test cannot know, such as a context or a generated ID.
3. Use `mock.MatchedBy` to assert on the fields of a struct argument instead of accepting anything.
4. Use `AssertNotCalled` to prove that a denied or failed path caused no side effect.
5. Simulate failures by returning errors from the mock. Every error branch of the code under test needs one such test.
6. Mock only the interfaces at a package boundary. Do not mock a type that the package under test owns.
7. A mock contains no logic. If a test needs behavior, such as a call counter or a scripted sequence, write a small fake instead and name it as a fake.
