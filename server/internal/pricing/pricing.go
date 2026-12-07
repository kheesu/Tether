// Package pricing provides an offline built-in snapshot of LLM token pricing
// (USD per 1M tokens) plus deterministic estimation with custom overrides.
package pricing

import (
	"slices"
	"strings"

	hubv1 "github.com/kheesu/tether/server/gen/tether/hub/v1"
)

// Price holds USD per 1,000,000 tokens.
type Price struct {
	ModelPattern         string
	InputPerMillion      float64
	OutputPerMillion     float64
	CacheReadPerMillion  float64
	CacheWritePerMillion float64
	Custom               bool
}

// Builtin is an offline price snapshot modeled after models.dev public rates.
// Patterns match case-insensitively by substring, preferring longer patterns.
var Builtin = []Price{
	// Anthropic Claude
	{ModelPattern: "claude-opus-4", InputPerMillion: 15.0, OutputPerMillion: 75.0, CacheReadPerMillion: 1.5, CacheWritePerMillion: 18.75},
	{ModelPattern: "claude-sonnet-4", InputPerMillion: 3.0, OutputPerMillion: 15.0, CacheReadPerMillion: 0.3, CacheWritePerMillion: 3.75},
	{ModelPattern: "claude-haiku-4", InputPerMillion: 0.8, OutputPerMillion: 4.0, CacheReadPerMillion: 0.08, CacheWritePerMillion: 1.0},
	{ModelPattern: "claude-3-7-sonnet", InputPerMillion: 3.0, OutputPerMillion: 15.0, CacheReadPerMillion: 0.3, CacheWritePerMillion: 3.75},
	{ModelPattern: "claude-3-5-sonnet", InputPerMillion: 3.0, OutputPerMillion: 15.0, CacheReadPerMillion: 0.3, CacheWritePerMillion: 3.75},
	{ModelPattern: "claude-3-5-haiku", InputPerMillion: 0.8, OutputPerMillion: 4.0, CacheReadPerMillion: 0.08, CacheWritePerMillion: 1.0},
	{ModelPattern: "opus", InputPerMillion: 15.0, OutputPerMillion: 75.0, CacheReadPerMillion: 1.5, CacheWritePerMillion: 18.75},
	{ModelPattern: "sonnet", InputPerMillion: 3.0, OutputPerMillion: 15.0, CacheReadPerMillion: 0.3, CacheWritePerMillion: 3.75},
	{ModelPattern: "haiku", InputPerMillion: 0.8, OutputPerMillion: 4.0, CacheReadPerMillion: 0.08, CacheWritePerMillion: 1.0},

	// OpenAI / Codex
	{ModelPattern: "gpt-5-codex", InputPerMillion: 1.25, OutputPerMillion: 10.0, CacheReadPerMillion: 0.125, CacheWritePerMillion: 1.25},
	{ModelPattern: "gpt-5-mini", InputPerMillion: 0.25, OutputPerMillion: 2.0, CacheReadPerMillion: 0.025, CacheWritePerMillion: 0.25},
	{ModelPattern: "gpt-5", InputPerMillion: 1.25, OutputPerMillion: 10.0, CacheReadPerMillion: 0.125, CacheWritePerMillion: 1.25},
	{ModelPattern: "gpt-4.1-mini", InputPerMillion: 0.4, OutputPerMillion: 1.6, CacheReadPerMillion: 0.1, CacheWritePerMillion: 0.4},
	{ModelPattern: "gpt-4.1", InputPerMillion: 2.0, OutputPerMillion: 8.0, CacheReadPerMillion: 0.5, CacheWritePerMillion: 2.0},
	{ModelPattern: "o4-mini", InputPerMillion: 1.1, OutputPerMillion: 4.4, CacheReadPerMillion: 0.275, CacheWritePerMillion: 1.1},
	{ModelPattern: "o3-mini", InputPerMillion: 1.1, OutputPerMillion: 4.4, CacheReadPerMillion: 0.55, CacheWritePerMillion: 1.1},
	{ModelPattern: "o3", InputPerMillion: 2.0, OutputPerMillion: 8.0, CacheReadPerMillion: 0.5, CacheWritePerMillion: 2.0},
	{ModelPattern: "codex", InputPerMillion: 1.5, OutputPerMillion: 6.0, CacheReadPerMillion: 0.375, CacheWritePerMillion: 1.5},

	// Google Gemini / Antigravity
	{ModelPattern: "gemini-2.5-pro", InputPerMillion: 1.25, OutputPerMillion: 10.0, CacheReadPerMillion: 0.3125, CacheWritePerMillion: 1.25},
	{ModelPattern: "gemini-2.5-flash", InputPerMillion: 0.15, OutputPerMillion: 0.6, CacheReadPerMillion: 0.0375, CacheWritePerMillion: 0.15},
	{ModelPattern: "gemini-3-pro", InputPerMillion: 2.0, OutputPerMillion: 12.0, CacheReadPerMillion: 0.5, CacheWritePerMillion: 2.0},
	{ModelPattern: "gemini-3-flash", InputPerMillion: 0.3, OutputPerMillion: 1.2, CacheReadPerMillion: 0.075, CacheWritePerMillion: 0.3},

	// DeepSeek / Qwen
	{ModelPattern: "deepseek-reasoner", InputPerMillion: 0.55, OutputPerMillion: 2.19, CacheReadPerMillion: 0.14, CacheWritePerMillion: 0.55},
	{ModelPattern: "deepseek-chat", InputPerMillion: 0.27, OutputPerMillion: 1.1, CacheReadPerMillion: 0.07, CacheWritePerMillion: 0.27},
	{ModelPattern: "qwen3-coder", InputPerMillion: 0.3, OutputPerMillion: 1.2, CacheReadPerMillion: 0.075, CacheWritePerMillion: 0.3},
}

// All returns the merged price catalog (custom entries overriding matching
// built-in patterns, followed by additional custom entries).
func All(custom []Price) []*hubv1.ModelPrice {
	byPattern := make(map[string]Price, len(Builtin)+len(custom))
	order := make([]string, 0, len(Builtin)+len(custom))
	for _, p := range Builtin {
		key := strings.ToLower(p.ModelPattern)
		byPattern[key] = p
		order = append(order, key)
	}
	for _, p := range custom {
		pat := strings.TrimSpace(p.ModelPattern)
		if pat == "" {
			continue
		}
		p.ModelPattern = pat
		p.Custom = true
		key := strings.ToLower(pat)
		if _, ok := byPattern[key]; !ok {
			order = append(order, key)
		}
		byPattern[key] = p
	}
	out := make([]*hubv1.ModelPrice, 0, len(order))
	for _, k := range order {
		p := byPattern[k]
		out = append(out, &hubv1.ModelPrice{
			ModelPattern:         p.ModelPattern,
			InputPerMillion:      p.InputPerMillion,
			OutputPerMillion:     p.OutputPerMillion,
			CacheReadPerMillion:  p.CacheReadPerMillion,
			CacheWritePerMillion: p.CacheWritePerMillion,
			Custom:               p.Custom,
		})
	}
	return out
}

// Lookup finds the best-matching Price for model. Custom entries beat built-in
// entries, and longer patterns beat shorter ones.
func Lookup(model string, custom []Price) (Price, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		return Price{}, false
	}
	if p, ok := matchBest(m, custom); ok {
		p.Custom = true
		return p, true
	}
	return matchBest(m, Builtin)
}

func matchBest(model string, table []Price) (Price, bool) {
	var best Price
	bestLen := -1
	for _, p := range table {
		pat := strings.ToLower(strings.TrimSpace(p.ModelPattern))
		if pat == "" {
			continue
		}
		if strings.Contains(model, pat) && len(pat) > bestLen {
			best = p
			bestLen = len(pat)
		}
	}
	return best, bestLen >= 0
}

// EstimateUSD computes USD cost from token totals. inputTokens includes
// cacheRead + cacheWrite (matching TurnEnd semantics).
func EstimateUSD(model string, inputTokens, outputTokens, cacheRead, cacheWrite int64, custom []Price) float64 {
	p, ok := Lookup(model, custom)
	if !ok {
		return 0
	}
	uncached := max(inputTokens-cacheRead-cacheWrite, 0)
	const perM = 1_000_000.0
	return float64(uncached)*p.InputPerMillion/perM +
		float64(outputTokens)*p.OutputPerMillion/perM +
		float64(cacheRead)*p.CacheReadPerMillion/perM +
		float64(cacheWrite)*p.CacheWritePerMillion/perM
}

// FromProto converts proto ModelPrice slices to Price slices.
func FromProto(in []*hubv1.ModelPrice) []Price {
	out := make([]Price, 0, len(in))
	for _, p := range in {
		if p == nil || strings.TrimSpace(p.ModelPattern) == "" {
			continue
		}
		out = append(out, Price{
			ModelPattern:         strings.TrimSpace(p.ModelPattern),
			InputPerMillion:      max(p.InputPerMillion, 0),
			OutputPerMillion:     max(p.OutputPerMillion, 0),
			CacheReadPerMillion:  max(p.CacheReadPerMillion, 0),
			CacheWritePerMillion: max(p.CacheWritePerMillion, 0),
			Custom:               true,
		})
	}
	slices.SortFunc(out, func(a, b Price) int {
		return strings.Compare(strings.ToLower(a.ModelPattern), strings.ToLower(b.ModelPattern))
	})
	return out
}
