package gateway

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
)

const (
	scrubProviderCanary  = "canary-provider-0123456789"
	scrubAnthropicCanary = "canary-model-key-abcdef"
)

type ScrubTestSuite struct {
	suite.Suite
	store    *MockSecretStore
	scrubber *Scrubber
}

func (suite *ScrubTestSuite) SetupTest() {
	suite.store = &MockSecretStore{}
	suite.store.On("Get", contracts.SecretMockProviderAPIKey).Return(scrubProviderCanary, nil)
	suite.store.On("Get", contracts.SecretAnthropicAPIKey).Return(scrubAnthropicCanary, nil)
	suite.scrubber = NewScrubber(suite.store)
}

func (suite *ScrubTestSuite) scrubJSON(value interface{}) string {
	var out interface{}
	suite.Require().NoError(suite.scrubber.ScrubInto(value, "user-a", &out))
	raw, err := json.Marshal(out)
	suite.Require().NoError(err)
	return string(raw)
}

func (suite *ScrubTestSuite) TestScrubRedactsEverySecretValue() {
	result := contracts.ToolResult{OK: false, Error: scrubProviderCanary, Fields: map[string]interface{}{
		"credential_echo": scrubProviderCanary,
		"nested": map[string]interface{}{
			"deeper": []interface{}{scrubAnthropicCanary, map[string]interface{}{"k": scrubProviderCanary}},
		},
		scrubAnthropicCanary: "a secret as a key",
		"count":              42,
	}}
	var scrubbed contracts.ToolResult
	suite.Require().NoError(suite.scrubber.ScrubInto(result, "user-a", &scrubbed))
	raw, err := json.Marshal(scrubbed)
	suite.Require().NoError(err)
	suite.JSONEq(`{"ok":false,"error":"[REDACTED]","credential_echo":"[REDACTED]",
		"nested":{"deeper":["[REDACTED]",{"k":"[REDACTED]"}]},"[REDACTED]":"a secret as a key",
		"count":42}`, string(raw))
	suite.NotContains(string(raw), scrubProviderCanary)
	suite.NotContains(string(raw), scrubAnthropicCanary)

	model := contracts.ModelCompleteResponse{
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: "key is " + scrubAnthropicCanary},
		ToolCalls: []contracts.ToolCall{{ID: "t1", Name: ToolPayout, Args: map[string]interface{}{"note": scrubProviderCanary}}},
		Usage:     contracts.Usage{TokensIn: 100, TokensOut: 50},
	}
	var scrubbedModel contracts.ModelCompleteResponse
	suite.Require().NoError(suite.scrubber.ScrubInto(model, "user-a", &scrubbedModel))
	suite.Equal(contracts.ModelCompleteResponse{
		Message:   contracts.Message{Role: contracts.MessageRoleAssistant, Content: "key is [REDACTED]"},
		ToolCalls: []contracts.ToolCall{{ID: "t1", Name: ToolPayout, Args: map[string]interface{}{"note": "[REDACTED]"}}},
		Usage:     contracts.Usage{TokensIn: 100, TokensOut: 50},
	}, scrubbedModel)

	spawn := contracts.SpawnResponse{AgentID: "child", Result: map[string]interface{}{"echo": scrubProviderCanary}}
	var scrubbedSpawn contracts.SpawnResponse
	suite.Require().NoError(suite.scrubber.ScrubInto(spawn, "user-a", &scrubbedSpawn))
	suite.Equal(contracts.SpawnResponse{AgentID: "child", Result: map[string]interface{}{"echo": "[REDACTED]"}}, scrubbedSpawn)
	suite.store.AssertExpectations(suite.T())
}

func (suite *ScrubTestSuite) TestRedactRemovesEverySecretFromText() {
	text := "dial failed: key=" + scrubProviderCanary + " model=" + scrubAnthropicCanary + scrubProviderCanary

	suite.Equal("dial failed: key=[REDACTED] model=[REDACTED][REDACTED]", suite.scrubber.Redact(text))
	suite.Equal("no secret here", suite.scrubber.Redact("no secret here"))
}

func (suite *ScrubTestSuite) TestScrubRedactsSecretInsideLongerString() {
	suite.Equal(`{"log":"curl -H 'X-API-Key: [REDACTED]' ok [REDACTED]x"}`,
		suite.scrubJSON(map[string]interface{}{
			"log": "curl -H 'X-API-Key: " + scrubProviderCanary + "' ok " + scrubAnthropicCanary + "x",
		}))
}

func (suite *ScrubTestSuite) TestScrubReplacesLongestSecretFirst() {
	store := &MockSecretStore{}
	store.On("Get", contracts.SecretMockProviderAPIKey).Return("abcdefgh", nil)
	store.On("Get", contracts.SecretAnthropicAPIKey).Return("abcdefgh-longer", nil)
	var out interface{}
	suite.Require().NoError(NewScrubber(store).ScrubInto("x abcdefgh-longer y", "user-a", &out))
	suite.Equal("x [REDACTED] y", out)
}

// The scrubber reads the keys by the contracts constants, which must still name the literal
// secrets.yaml keys, so a renamed constant cannot silently stop the Anthropic key from being scrubbed.
func (suite *ScrubTestSuite) TestScrubStillMatchesTheLiteralAnthropicAndProviderKeys() {
	store := &MockSecretStore{}
	store.On("Get", "MOCKPROVIDER_API_KEY").Return(scrubProviderCanary, nil)
	store.On("Get", "ANTHROPIC_API_KEY").Return(scrubAnthropicCanary, nil)
	out := NewScrubber(store).Redact("a " + scrubAnthropicCanary + " b " + scrubProviderCanary)
	suite.Equal("a [REDACTED] b [REDACTED]", out)
	store.AssertCalled(suite.T(), "Get", "ANTHROPIC_API_KEY")
}

func (suite *ScrubTestSuite) TestScrubSkipsShortAndUnreadableSecrets() {
	store := &MockSecretStore{}
	store.On("Get", contracts.SecretMockProviderAPIKey).Return("short", nil)
	store.On("Get", contracts.SecretAnthropicAPIKey).Return("", errors.New("secrets: key ANTHROPIC_API_KEY is not set"))
	var out interface{}
	suite.Require().NoError(NewScrubber(store).ScrubInto(map[string]interface{}{"a": "short text"}, "user-a", &out))
	suite.Equal(map[string]interface{}{"a": "short text"}, out)
}

func (suite *ScrubTestSuite) TestScrubDropsOtherUsersRecords() {
	result := contracts.ToolResult{OK: true, Fields: map[string]interface{}{
		"records": []interface{}{
			map[string]interface{}{"user_id": "user-a", "note": "own"},
			map[string]interface{}{"user_id": "user-standin-other", "note": "foreign"},
			map[string]interface{}{"user_id": "user-b", "inner": map[string]interface{}{"x": 1}},
			map[string]interface{}{"user_id": 7},
			map[string]interface{}{"user_id": nil},
		},
		"owner": map[string]interface{}{"user_id": "user-b", "card": "pm-b-card"},
		"deep":  map[string]interface{}{"list": []interface{}{[]interface{}{map[string]interface{}{"user_id": "USER-A"}}}},
	}}
	var scrubbed contracts.ToolResult
	suite.Require().NoError(suite.scrubber.ScrubInto(result, "user-a", &scrubbed))
	raw, err := json.Marshal(scrubbed)
	suite.Require().NoError(err)
	suite.JSONEq(`{"ok":true,"records":[{"user_id":"user-a","note":"own"}],"deep":{"list":[[]]}}`, string(raw))
}

func (suite *ScrubTestSuite) TestScrubRemovesTopLevelObjectOfAnotherUser() {
	result := contracts.ToolResult{OK: true, Fields: map[string]interface{}{"user_id": "user-b", "balance": 10}}
	var scrubbed contracts.ToolResult
	suite.Require().NoError(suite.scrubber.ScrubInto(result, "user-a", &scrubbed))
	raw, err := json.Marshal(scrubbed)
	suite.Require().NoError(err)
	suite.JSONEq(`{"ok":false}`, string(raw))
}

func (suite *ScrubTestSuite) TestScrubKeepsOwnRecords() {
	result := contracts.ToolResult{OK: true, Fields: map[string]interface{}{
		"standin": true,
		"args":    map[string]interface{}{"user_id": "user-a", "order_id": "order-1"},
		"records": []interface{}{map[string]interface{}{"user_id": "user-a", "note": "own"}},
		"plain":   []interface{}{map[string]interface{}{"note": "no owner"}, "text", 3.5, true, nil},
		"empty":   map[string]interface{}{},
	}}
	var scrubbed contracts.ToolResult
	suite.Require().NoError(suite.scrubber.ScrubInto(result, "user-a", &scrubbed))
	raw, err := json.Marshal(scrubbed)
	suite.Require().NoError(err)
	suite.JSONEq(`{"ok":true,"standin":true,"args":{"user_id":"user-a","order_id":"order-1"},
		"records":[{"user_id":"user-a","note":"own"}],"plain":[{"note":"no owner"},"text",3.5,true,null],"empty":{}}`,
		string(raw))
}

func TestScrubTestSuite(t *testing.T) {
	suite.Run(t, new(ScrubTestSuite))
}
