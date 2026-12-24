package modelrouter

import (
	"math"

	"github.com/isomnath/durin/contracts"
)

// perMillion converts a USD-per-million-tokens price to USD per token.
const perMillion = 1e6

// costScale rounds a cost to 10 decimal places, so float error such as 0.0000036000000000000003 never
// reaches the usage, the audit or a log line.
const costScale = 1e10

// TierPrices are the Anthropic prices in USD per million tokens, per tier (the
// MODELROUTER_ANTHROPIC_PRICE_* keys). LM Studio and the fakes have no prices and cost 0.
type TierPrices struct {
	LargeIn  float64
	LargeOut float64
	SmallIn  float64
	SmallOut float64
}

// Cost returns tokens_in * price_in / 1e6 + tokens_out * price_out / 1e6 with the tier's prices,
// rounded to 10 decimal places. A tier outside contracts.Tiers costs 0, but tierModel refuses it
// before any call.
func (prices TierPrices) Cost(tier string, usage contracts.Usage) float64 {
	var in, out float64
	switch tier {
	case contracts.TierLarge:
		in, out = prices.LargeIn, prices.LargeOut
	case contracts.TierSmall:
		in, out = prices.SmallIn, prices.SmallOut
	default:
		return 0
	}
	cost := float64(usage.TokensIn)*in/perMillion + float64(usage.TokensOut)*out/perMillion
	return math.Round(cost*costScale) / costScale
}
