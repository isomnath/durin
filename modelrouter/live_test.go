//go:build live

package modelrouter

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"github.com/isomnath/durin/contracts"
	"github.com/isomnath/durin/secrets"
)

// Live models. The Anthropic IDs and the LM Studio model are the ones in config.sample.yaml. In durin
// they come from MODELROUTER_ANTHROPIC_MODEL_LARGE, MODELROUTER_ANTHROPIC_MODEL_SMALL and
// MODELROUTER_LMSTUDIO_MODEL.
const (
	liveAnthropicModelLarge = "claude-sonnet-5-5"
	liveAnthropicModelSmall = "claude-haiku-5-5"
	liveAnthropicURL        = "https://api.anthropic.com"
	liveLMStudioModel       = "qwen/qwen3-30b-a3b-2507"
	liveDummyKey            = "replace-me"
)

// LiveTestSuite makes one small live call each to Anthropic and LM Studio. It runs only with
// -tags live and skips, naming the reason, when the key or the model is absent. It never prints the key.
type LiveTestSuite struct {
	suite.Suite
	secretsFile string
	lmstudioURL string
	request     contracts.ModelRequest
}

func (suite *LiveTestSuite) SetupTest() {
	setupTestLog(suite.T())
	suite.secretsFile = envOr("MODELROUTER_LIVE_SECRETS_FILE", "../secrets.yaml")
	suite.lmstudioURL = envOr("MODELROUTER_LIVE_LMSTUDIO_URL", "http://localhost:1234/v1")
	suite.request = contracts.ModelRequest{
		AgentID:   "live-1",
		Role:      "validator",
		Tier:      contracts.TierSmall,
		MaxTokens: 64,
		Messages:  []contracts.Message{{Role: contracts.MessageRoleUser, Content: "Reply with the single word: ready"}},
		Tools:     []contracts.ToolSpec{},
	}
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (suite *LiveTestSuite) TestAnthropicLiveCallReturnsTextAndUsage() {
	if _, err := os.Stat(suite.secretsFile); errors.Is(err, fs.ErrNotExist) {
		suite.T().Skipf("skip: secrets file %s is absent", suite.secretsFile)
	}
	store, err := secrets.NewFileStore(suite.secretsFile)
	suite.Require().NoError(err)
	key, err := store.Get(contracts.SecretAnthropicAPIKey)
	if err != nil {
		suite.T().Skipf("skip: %s is empty in %s", contracts.SecretAnthropicAPIKey, suite.secretsFile)
	}
	if key == liveDummyKey {
		suite.T().Skipf("skip: %s in %s is the dummy %s", contracts.SecretAnthropicAPIKey, suite.secretsFile, liveDummyKey)
	}
	provider := NewAnthropicProvider(liveAnthropicURL, liveAnthropicModelLarge, liveAnthropicModelSmall, TierPrices{}, store, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	resp, err := provider.Complete(ctx, suite.request)

	suite.Require().NoError(err)
	suite.NotEmpty(resp.Message.Content)
	suite.Greater(resp.Usage.TokensIn, 0)
	suite.Equal(ProviderAnthropic, resp.Provider)
	suite.Equal(liveAnthropicModelSmall, resp.Model)
	suite.T().Logf("anthropic model=%s tokens_in=%d tokens_out=%d", resp.Model, resp.Usage.TokensIn, resp.Usage.TokensOut)
}

func (suite *LiveTestSuite) TestLMStudioLiveCallReturnsTextAndUsage() {
	if reason := lmstudioMissing(suite.lmstudioURL); reason != "" {
		suite.T().Skipf("skip: %s", reason)
	}
	provider := NewLMStudioProvider(suite.lmstudioURL, liveLMStudioModel, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	resp, err := provider.Complete(ctx, suite.request)

	suite.Require().NoError(err)
	suite.NotEmpty(resp.Message.Content)
	suite.Greater(resp.Usage.TokensIn, 0)
	suite.Equal(ProviderLMStudio, resp.Provider)
	suite.Equal(liveLMStudioModel, resp.Model)
	suite.T().Logf("lmstudio model=%s tokens_in=%d tokens_out=%d", resp.Model, resp.Usage.TokensIn, resp.Usage.TokensOut)
}

// lmstudioMissing returns why LM Studio cannot serve the live model, or "" when it lists it.
func lmstudioMissing(baseURL string) string {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(baseURL + "/models")
	if err != nil {
		return "LM Studio is unreachable at " + baseURL
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "LM Studio " + baseURL + "/models answered " + resp.Status
	}
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&models); err != nil {
		return "LM Studio " + baseURL + "/models did not decode"
	}
	for _, model := range models.Data {
		if model.ID == liveLMStudioModel {
			return ""
		}
	}
	return "LM Studio does not list " + liveLMStudioModel
}

func TestLiveTestSuite(t *testing.T) {
	suite.Run(t, new(LiveTestSuite))
}
