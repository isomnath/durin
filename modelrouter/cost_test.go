package modelrouter

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

type CostTestSuite struct {
	suite.Suite
	ctx    context.Context
	prices TierPrices
	answer string
	server *httptest.Server
	store  *MockSecretStore
	req    contracts.ModelRequest
}

func (suite *CostTestSuite) SetupTest() {
	setupTestLog(suite.T())
	suite.ctx = context.Background()
	// Test prices: large 2 and 10, small 0.10 and 0.50 USD per million tokens.
	suite.prices = TierPrices{LargeIn: 2, LargeOut: 10, SmallIn: 0.10, SmallOut: 0.50}
	suite.answer = anthropicTestAnswer
	suite.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write([]byte(suite.answer))
	}))
	suite.store = &MockSecretStore{}
	suite.store.On("Get", contracts.SecretAnthropicAPIKey).Return(testAnthropicKey, nil)
	suite.req = contracts.ModelRequest{
		AgentID:   "cost-1",
		Role:      "coordinator",
		Tier:      contracts.TierLarge,
		MaxTokens: 1024,
		Messages:  []contracts.Message{{Role: contracts.MessageRoleUser, Content: "refund order-1"}},
		Tools:     []contracts.ToolSpec{},
	}
}

func (suite *CostTestSuite) TearDownTest() {
	suite.server.Close()
}

func (suite *CostTestSuite) TestAnthropicCostUsesTierPrices() {
	million := contracts.Usage{TokensIn: 1_000_000, TokensOut: 1_000_000}
	suite.InDelta(12.0, suite.prices.Cost(contracts.TierLarge, million), 1e-12)
	suite.InDelta(0.60, suite.prices.Cost(contracts.TierSmall, million), 1e-12)
	suite.InDelta(2.0, suite.prices.Cost(contracts.TierLarge, contracts.Usage{TokensIn: 1_000_000}), 1e-12)
	suite.InDelta(0.50, suite.prices.Cost(contracts.TierSmall, contracts.Usage{TokensOut: 1_000_000}), 1e-12)
	suite.Equal(0.0, suite.prices.Cost("huge", million))

	provider := NewAnthropicProvider(suite.server.URL, "model-large-x", "model-small-y", suite.prices, suite.store, nil)
	large, err := provider.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)
	suite.req.Tier = contracts.TierSmall
	small, err := provider.Complete(suite.ctx, suite.req)
	suite.Require().NoError(err)

	// The answer reports 321 input and 45 output tokens.
	suite.Equal(321, large.Usage.TokensIn)
	suite.Equal(45, large.Usage.TokensOut)
	suite.InDelta(321*2.0/1e6+45*10.0/1e6, large.Usage.CostUSD, 1e-15)
	suite.InDelta(0.001092, large.Usage.CostUSD, 1e-15)
	suite.InDelta(321*0.10/1e6+45*0.50/1e6, small.Usage.CostUSD, 1e-15)
	suite.InDelta(0.0000546, small.Usage.CostUSD, 1e-15)
}

func (suite *CostTestSuite) TestCostIsRoundedToTenDecimals() {
	small := suite.prices.Cost(contracts.TierSmall, contracts.Usage{TokensIn: 16, TokensOut: 4})
	suite.Equal(0.0000036, small)
	suite.Equal("0.0000036", strconv.FormatFloat(small, 'f', -1, 64))

	large := suite.prices.Cost(contracts.TierLarge, contracts.Usage{TokensIn: 3, TokensOut: 1})
	suite.Equal(0.000016, large)
	tiny := TierPrices{SmallIn: 0.00006}
	suite.Equal(0.0000000001, tiny.Cost(contracts.TierSmall, contracts.Usage{TokensIn: 1}),
		"0.00000000006 rounds to the tenth decimal")
}

func (suite *CostTestSuite) TestLocalAndFakeCostZero() {
	suite.answer = openAITestAnswer
	lmstudio := NewLMStudioProvider(suite.server.URL+"/v1", "qwen/qwen3-30b-a3b-2507", nil)
	fake, err := NewFakeProvider(ProviderFake, nil, nil)
	suite.Require().NoError(err)
	secondary, err := NewFakeProvider(ProviderFakeSecondary, nil, nil)
	suite.Require().NoError(err)

	for _, provider := range []ModelProvider{lmstudio, fake, secondary} {
		for _, tier := range []string{contracts.TierLarge, contracts.TierSmall} {
			suite.req.Tier = tier
			resp, err := provider.Complete(suite.ctx, suite.req)

			suite.Require().NoError(err, provider.Name())
			suite.Positive(resp.Usage.TokensIn, provider.Name())
			suite.Equal(0.0, resp.Usage.CostUSD, provider.Name()+" "+tier)
		}
	}
}

func TestCostTestSuite(t *testing.T) {
	suite.Run(t, new(CostTestSuite))
}
