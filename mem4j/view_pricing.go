package main

import (
	"math"
	"slices"
	"strings"
)

type viewTokens struct {
	Input        int `json:"input"`
	CacheWrite5m int `json:"cacheWrite5m"`
	CacheWrite1h int `json:"cacheWrite1h"`
	CacheRead    int `json:"cacheRead"`
	Output       int `json:"output"`
}

func (t *viewTokens) add(other viewTokens) {
	t.Input += other.Input
	t.CacheWrite5m += other.CacheWrite5m
	t.CacheWrite1h += other.CacheWrite1h
	t.CacheRead += other.CacheRead
	t.Output += other.Output
}

func (t viewTokens) promptTotal() int {
	return t.Input + t.CacheWrite5m + t.CacheWrite1h + t.CacheRead
}

func (t viewTokens) isZero() bool {
	return t.Input == 0 && t.CacheWrite5m == 0 && t.CacheWrite1h == 0 &&
		t.CacheRead == 0 && t.Output == 0
}

type modelPrice struct {
	InputPerM        float64
	CacheWrite5mPerM float64
	CacheWrite1hPerM float64
	CacheReadPerM    float64
	OutputPerM       float64
}

var (
	priceOpus55 = modelPrice{
		InputPerM: 4, CacheWrite5mPerM: 5, CacheWrite1hPerM: 8, CacheReadPerM: 0.20, OutputPerM: 20,
	}
	priceFable52 = modelPrice{
		InputPerM: 8, CacheWrite5mPerM: 10, CacheWrite1hPerM: 16, CacheReadPerM: 0.20, OutputPerM: 40,
	}
	priceSonnet55 = modelPrice{
		InputPerM: 2, CacheWrite5mPerM: 2.5, CacheWrite1hPerM: 4, CacheReadPerM: 0.10, OutputPerM: 10,
	}
	priceHaiku55Small = modelPrice{
		InputPerM: 0.10, CacheWrite5mPerM: 0.125, CacheWrite1hPerM: 0.20, CacheReadPerM: 0.01, OutputPerM: 0.50,
	}
	priceHaiku55Large = modelPrice{
		InputPerM: 0.50, CacheWrite5mPerM: 0.625, CacheWrite1hPerM: 1.00, CacheReadPerM: 0.05, OutputPerM: 2.50,
	}
)

const haikuLargePromptThreshold = 100_000

func lookupModelPrice(model string, promptTokens int, forceOver100K bool) (modelPrice, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case m == "opus" || m == "claude-opus-5-5" || strings.HasPrefix(m, "claude-opus-5-5-"):
		return priceOpus55, true
	case m == "fable" || m == "claude-fable-5-2" || strings.HasPrefix(m, "claude-fable-5-2-"):
		return priceFable52, true
	case m == "sonnet" || m == "claude-sonnet-5-5" || strings.HasPrefix(m, "claude-sonnet-5-5-"):
		return priceSonnet55, true
	case m == "haiku" || m == "claude-haiku-5-5" || strings.HasPrefix(m, "claude-haiku-5-5-"):
		if forceOver100K || promptTokens > haikuLargePromptThreshold {
			return priceHaiku55Large, true
		}
		return priceHaiku55Small, true
	default:
		return modelPrice{}, false
	}
}

func estimateCostUSD(model string, tokens viewTokens, forceOver100K bool) (float64, bool) {
	price, ok := lookupModelPrice(model, tokens.promptTotal(), forceOver100K)
	if !ok {
		return 0, false
	}
	const perM = 1_000_000.0
	cost := (float64(tokens.Input)*price.InputPerM +
		float64(tokens.CacheWrite5m)*price.CacheWrite5mPerM +
		float64(tokens.CacheWrite1h)*price.CacheWrite1hPerM +
		float64(tokens.CacheRead)*price.CacheReadPerM +
		float64(tokens.Output)*price.OutputPerM) / perM
	return cost, true
}

func percentileMs(values []int64, p float64) *int64 {
	if len(values) == 0 {
		return nil
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	rank := int(math.Ceil(p*float64(len(sorted)))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	v := sorted[rank]
	return &v
}
