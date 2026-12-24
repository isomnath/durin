# TDD with testify patterns

## Suite-based testing

Every unit gets a testify suite. A suite gives structured setup and teardown, shared fixtures and logical grouping. The suite type is named `XxxTestSuite`, the receiver is named `suite`, and each suite has exactly one `suite.Run` entry point.

```go
type RefundControllerTestSuite struct {
    suite.Suite
    service    *MockRefundService
    controller *RefundController
}

func (suite *RefundControllerTestSuite) SetupTest() {
    suite.service = new(MockRefundService)
    suite.controller = NewRefundController(suite.service, noopRedactor{})
}

func (suite *RefundControllerTestSuite) TearDownTest() {
    suite.service.AssertExpectations(suite.T())
}

func TestRefundControllerTestSuite(t *testing.T) {
    suite.Run(t, new(RefundControllerTestSuite))
}
```

The type names in this example are illustrative.

## Test naming

A test name is a sentence in camel case that states the behavior, with no underscores.

```go
func (suite *UnmarshalRequestTestSuite) TestBodyOfExactlyTheCapDecodes() { ... }
func (suite *UnmarshalRequestTestSuite) TestBodyOneByteOverTheCapFailsAsInvalidRequestBody() { ... }
```

## Table-driven tests

Use a table when one function has many input variations. Each case has a name, and each runs through `suite.Run`, so that a failure names its case.

```go
func (suite *PatternTestSuite) TestOrderIDPattern() {
    cases := []struct {
        name  string
        value string
        want  bool
    }{
        {"plain", "order-1", true},
        {"upper case", "ORDER-1", false},
        {"empty suffix", "order-", false},
    }
    for _, tc := range cases {
        suite.Run(tc.name, func() {
            suite.Equal(tc.want, orderIDRule.MatchString(tc.value))
        })
    }
}
```

## Hand-written testify mocks

Mocks are written by hand with `testify/mock` and live in a `mocks.go` or `*_mocks.go` file of the package that declares the interface. No generator is used. The full pattern is in `testify-mock-patterns.md`.

## Mock setup

Set an expectation with `On`, bound it with `Once`, and assert all expectations in `TearDownTest`.

```go
suite.service.On("Status", mock.Anything, "refund-user-a-order-1").
    Return(contracts.RefundStatusResponse{}, errs.ErrRefundNotFound).Once()
```

## Error paths

Every error branch needs a test. Simulate the failure by returning an error from a mock, and assert the answer the caller sees.

## Guard clauses and deny paths

Every guard gets its own test. A safety claim needs a test that attempts the forbidden action and asserts the refusal, the reason and the audit line. Use `AssertNotCalled` to prove that a refused path had no side effect.

## Assertions

Prefer a specific assertion to a generic one, so that the failure message says what differed.

```go
// Good: the failure message shows both values.
suite.Equal(contracts.ReasonToolCallLimit, denial.Reason)
suite.ErrorIs(err, errs.ErrToolCallLimit)

// Avoid: the failure message says only "should be true".
suite.True(denial.Reason == contracts.ReasonToolCallLimit)
```

Use `suite.Require()` for a precondition whose failure makes the rest of the test meaningless.

## Coverage

`make test-cover-report` prints the total coverage, and `make test-cover-html` writes the report to `out/coverage.html`. Cover every guard and every error branch of the service logic.
