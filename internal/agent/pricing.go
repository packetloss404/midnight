// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package agent

import (
	"strings"
	"sync"
)

// ModelPrice is a per-million-token list price used to estimate the cost
// of a model call. The estimate feeds the per-conversation and host-daily
// dollar budgets, so it must never silently come out as zero.
type ModelPrice struct {
	InputPer1M      float64
	OutputPer1M     float64
	CacheWritePer1M float64
	CacheReadPer1M  float64

	// LongPromptThreshold, when non-zero, is the prompt size (input +
	// cache write + cache read tokens) above which Long applies instead.
	LongPromptThreshold int64
	Long                *ModelPrice
}

// Cost returns the estimated USD cost of one model response.
func (p ModelPrice) Cost(input, output, cacheWrite, cacheRead int64) float64 {
	if p.LongPromptThreshold > 0 && p.Long != nil && input+cacheWrite+cacheRead > p.LongPromptThreshold {
		return p.Long.Cost(input, output, cacheWrite, cacheRead)
	}
	return float64(input)/1_000_000*p.InputPer1M +
		float64(output)/1_000_000*p.OutputPer1M +
		float64(cacheWrite)/1_000_000*p.CacheWritePer1M +
		float64(cacheRead)/1_000_000*p.CacheReadPer1M
}

// UnknownModelPrice is charged for a model missing from a price table. It
// is deliberately at or above the most expensive model either provider
// lists, so an unpriced model trips the dollar budgets early instead of
// never tripping them at all.
var UnknownModelPrice = ModelPrice{InputPer1M: 15, OutputPer1M: 75, CacheWritePer1M: 18.75, CacheReadPer1M: 1.50}

// PriceTable maps a model ID (or ID prefix) to its list price.
type PriceTable map[string]ModelPrice

// Lookup finds the price for model. Exact matches win. Otherwise a table
// key matches when the model ID is that key plus a date or version
// suffix ("claude-opus-5-5-20261101", "claude-opus-5-5-v1:0"); a suffix
// that could name a different model ("claude-opus-5-7") does not match.
// Provider routing prefixes ("anthropic.", "us.anthropic.", "openai/")
// are ignored. ok is false when nothing matches.
func (t PriceTable) Lookup(model string) (ModelPrice, bool) {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.Index(m, "anthropic."); i >= 0 {
		m = m[i+len("anthropic."):]
	}
	m = strings.TrimPrefix(m, "openai/")
	if p, ok := t[m]; ok {
		return p, true
	}
	best := ""
	for k := range t {
		if len(k) > len(best) && strings.HasPrefix(m, k+"-") && isVersionSuffix(m[len(k)+1:]) {
			best = k
		}
	}
	if best == "" {
		return ModelPrice{}, false
	}
	return t[best], true
}

// isVersionSuffix reports whether s is a snapshot date (YYYYMMDD or
// YYYY-MM-DD) or a "v"-prefixed deployment version.
func isVersionSuffix(s string) bool {
	if strings.HasPrefix(s, "v") && len(s) > 1 && s[1] >= '0' && s[1] <= '9' {
		return true
	}
	digits := 0
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == '-':
		default:
			return false
		}
	}
	return digits == 8
}

// PriceOrFallback returns the table price for model, or UnknownModelPrice
// when the table does not know it. warn is called at most once per model
// ID per process so an operator sees the gap in the logs.
func (t PriceTable) PriceOrFallback(model string, warn func(model string)) ModelPrice {
	if p, ok := t.Lookup(model); ok {
		return p
	}
	if warn != nil {
		if _, seen := warnedUnpriced.LoadOrStore(model, struct{}{}); !seen {
			warn(model)
		}
	}
	return UnknownModelPrice
}

var warnedUnpriced sync.Map
