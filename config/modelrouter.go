package config

import (
	"log"
	"math"
	"strconv"
	"strings"
	"time"
)

// Model router keys, flat UPPER_SNAKE so an env var of the same name overrides
// config.yaml.
const (
	modelRouterMode                = "MODELROUTER_MODE"
	modelRouterPrimary             = "MODELROUTER_PRIMARY"
	modelRouterSecondary           = "MODELROUTER_SECONDARY"
	modelRouterPrimaryTokensPerMin = "MODELROUTER_PRIMARY_TOKENS_PER_MINUTE"
	modelRouterTimeoutMS           = "MODELROUTER_TIMEOUT_MS"
	modelRouterFakeScriptsDir      = "MODELROUTER_FAKE_SCRIPTS_DIR"
	modelRouterFakeFaults          = "MODELROUTER_FAKE_FAULTS"
	modelRouterAnthropicURL        = "MODELROUTER_ANTHROPIC_URL"
	modelRouterAnthropicModelLarge = "MODELROUTER_ANTHROPIC_MODEL_LARGE"
	modelRouterAnthropicModelSmall = "MODELROUTER_ANTHROPIC_MODEL_SMALL"
	modelRouterPriceLargeIn        = "MODELROUTER_ANTHROPIC_PRICE_LARGE_IN"
	modelRouterPriceLargeOut       = "MODELROUTER_ANTHROPIC_PRICE_LARGE_OUT"
	modelRouterPriceSmallIn        = "MODELROUTER_ANTHROPIC_PRICE_SMALL_IN"
	modelRouterPriceSmallOut       = "MODELROUTER_ANTHROPIC_PRICE_SMALL_OUT"
	modelRouterLMStudioURL         = "MODELROUTER_LMSTUDIO_URL"
	modelRouterLMStudioModel       = "MODELROUTER_LMSTUDIO_MODEL"
)

// ModelRouterConfig holds the model router keys. Every key is required except MODELROUTER_SECONDARY,
// whose empty default means no secondary provider, and MODELROUTER_FAKE_FAULTS, whose empty default
// means no injected faults. The mode and the provider names are validated when the router is built in
// dependencies/, not here.
type ModelRouterConfig struct {
	mode                string
	primary             string
	secondary           string
	primaryTokensPerMin int
	attemptTimeout      time.Duration
	fakeScriptsDir      string
	fakeFaults          string
	anthropicURL        string
	anthropicModelLarge string
	anthropicModelSmall string
	priceLargeIn        float64
	priceLargeOut       float64
	priceSmallIn        float64
	priceSmallOut       float64
	lmStudioURL         string
	lmStudioModel       string
}

var modelRouterConfig *ModelRouterConfig

// LoadModelRouterConfig loads the model router keys. Call after LoadBaseConfig, which sets up viper.
// A missing required key, a timeout that is not a positive whole number of milliseconds, or a price
// that is not a finite non-negative number, panics, so the binary fails fast at boot.
func LoadModelRouterConfig() {
	modelRouterConfig = &ModelRouterConfig{
		mode:                normalName(getString(modelRouterMode, true)),
		primary:             normalName(getString(modelRouterPrimary, true)),
		secondary:           normalName(getString(modelRouterSecondary, false)),
		primaryTokensPerMin: getTokenLimit(modelRouterPrimaryTokensPerMin),
		attemptTimeout:      getTimeoutMS(modelRouterTimeoutMS),
		fakeScriptsDir:      getString(modelRouterFakeScriptsDir, true),
		fakeFaults:          getString(modelRouterFakeFaults, false),
		anthropicURL:        getString(modelRouterAnthropicURL, true),
		anthropicModelLarge: getString(modelRouterAnthropicModelLarge, true),
		anthropicModelSmall: getString(modelRouterAnthropicModelSmall, true),
		priceLargeIn:        getPrice(modelRouterPriceLargeIn),
		priceLargeOut:       getPrice(modelRouterPriceLargeOut),
		priceSmallIn:        getPrice(modelRouterPriceSmallIn),
		priceSmallOut:       getPrice(modelRouterPriceSmallOut),
		lmStudioURL:         getString(modelRouterLMStudioURL, true),
		lmStudioModel:       getString(modelRouterLMStudioModel, true),
	}
}

// normalName trims a mode or provider name and lowers its case, so Default and default mean the same.
func normalName(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// getTokenLimit reads a required token limit. viper would read a bad integer as 0, which means no
// limit, so the value is parsed here and anything but a whole number of zero or more panics.
func getTokenLimit(key string) int {
	raw := strings.TrimSpace(getString(key, true))
	limit, err := strconv.Atoi(raw)
	if err != nil || limit < 0 {
		log.Panicf("Invalid token limit for key %s: want a whole number of tokens, zero or more", key)
	}
	return limit
}

// getTimeoutMS reads a required timeout in milliseconds. viper would read a bad integer as 0, and the
// router would then keep its default without a word, so the value is parsed here and anything but a
// positive whole number panics.
func getTimeoutMS(key string) time.Duration {
	raw := strings.TrimSpace(getString(key, true))
	ms, err := strconv.Atoi(raw)
	if err != nil || ms <= 0 {
		log.Panicf("Invalid timeout for key %s: want a positive whole number of milliseconds", key)
	}
	return time.Duration(ms) * time.Millisecond
}

// getPrice reads a required USD-per-million-tokens price. viper would read a bad float as 0, so the
// value is parsed here and anything but a finite non-negative number panics.
func getPrice(key string) float64 {
	raw := strings.TrimSpace(getString(key, true))
	price, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(price) || math.IsInf(price, 0) || price < 0 {
		log.Panicf("Invalid price for key %s: want a non-negative number of USD per million tokens", key)
	}
	return price
}

// ModelRouter returns the loaded model router config, for constructor injection in dependencies/.
func ModelRouter() *ModelRouterConfig {
	return modelRouterConfig
}

// Mode returns MODELROUTER_MODE in lower case: default routes between the primary and the secondary
// provider, fake plays the scripted test provider.
func (c *ModelRouterConfig) Mode() string {
	return c.mode
}

// Primary returns MODELROUTER_PRIMARY in lower case, the provider that serves a call first.
func (c *ModelRouterConfig) Primary() string {
	return c.primary
}

// Secondary returns MODELROUTER_SECONDARY in lower case, the provider that serves a call when the
// primary is past its token limit or failed. Empty means no secondary.
func (c *ModelRouterConfig) Secondary() string {
	return c.secondary
}

// PrimaryTokensPerMinute returns MODELROUTER_PRIMARY_TOKENS_PER_MINUTE, how many tokens the primary may
// serve in any 60 seconds before calls go to the secondary. Zero means no limit.
func (c *ModelRouterConfig) PrimaryTokensPerMinute() int {
	return c.primaryTokensPerMin
}

// AttemptTimeout returns MODELROUTER_TIMEOUT_MS, the timeout of each provider attempt, as a duration.
func (c *ModelRouterConfig) AttemptTimeout() time.Duration {
	return c.attemptTimeout
}

// FakeScriptsDir returns MODELROUTER_FAKE_SCRIPTS_DIR, the directory of the fake provider's scripts.
func (c *ModelRouterConfig) FakeScriptsDir() string {
	return c.fakeScriptsDir
}

// FakeFaults returns MODELROUTER_FAKE_FAULTS, the test-only fault map. Empty means none.
func (c *ModelRouterConfig) FakeFaults() string {
	return c.fakeFaults
}

// AnthropicURL returns MODELROUTER_ANTHROPIC_URL, the Anthropic API base URL.
func (c *ModelRouterConfig) AnthropicURL() string {
	return c.anthropicURL
}

// AnthropicModelLarge returns MODELROUTER_ANTHROPIC_MODEL_LARGE, the large tier model ID.
func (c *ModelRouterConfig) AnthropicModelLarge() string {
	return c.anthropicModelLarge
}

// AnthropicModelSmall returns MODELROUTER_ANTHROPIC_MODEL_SMALL, the small tier model ID.
func (c *ModelRouterConfig) AnthropicModelSmall() string {
	return c.anthropicModelSmall
}

// AnthropicPriceLargeIn returns MODELROUTER_ANTHROPIC_PRICE_LARGE_IN, USD per million input tokens.
func (c *ModelRouterConfig) AnthropicPriceLargeIn() float64 {
	return c.priceLargeIn
}

// AnthropicPriceLargeOut returns MODELROUTER_ANTHROPIC_PRICE_LARGE_OUT, USD per million output tokens.
func (c *ModelRouterConfig) AnthropicPriceLargeOut() float64 {
	return c.priceLargeOut
}

// AnthropicPriceSmallIn returns MODELROUTER_ANTHROPIC_PRICE_SMALL_IN, USD per million input tokens.
func (c *ModelRouterConfig) AnthropicPriceSmallIn() float64 {
	return c.priceSmallIn
}

// AnthropicPriceSmallOut returns MODELROUTER_ANTHROPIC_PRICE_SMALL_OUT, USD per million output tokens.
func (c *ModelRouterConfig) AnthropicPriceSmallOut() float64 {
	return c.priceSmallOut
}

// LMStudioURL returns MODELROUTER_LMSTUDIO_URL, the LM Studio base URL ending in /v1.
func (c *ModelRouterConfig) LMStudioURL() string {
	return c.lmStudioURL
}

// LMStudioModel returns MODELROUTER_LMSTUDIO_MODEL, the model LM Studio serves for both tiers.
func (c *ModelRouterConfig) LMStudioModel() string {
	return c.lmStudioModel
}
