// Copyright 2026 Midnight Authors. SPDX-License-Identifier: Apache-2.0.
package agent

import (
	"math"
	"testing"
)

func TestPriceTableLookup(t *testing.T) {
	table := PriceTable{
		"claude-opus-5":   {InputPer1M: 5},
		"claude-opus-5-5": {InputPer1M: 4},
		"gpt-5.1":         {InputPer1M: 1.25},
	}
	cases := []struct {
		model string
		want  float64
		ok    bool
	}{
		{"claude-opus-5-5", 4, true},
		{"claude-opus-5", 5, true},
		{"Claude-Opus-5-5 ", 4, true},
		{"claude-opus-5-5-20261101", 4, true},
		{"anthropic.claude-opus-5-5", 4, true},
		{"us.anthropic.claude-opus-5-5-v1:0", 4, true},
		{"gpt-5.1-2025-11-13", 1.25, true},
		{"openai/gpt-5.1", 1.25, true},
		// A suffix that could name another model must not borrow a price.
		{"claude-opus-5-7", 0, false},
		{"claude-opus-5-5-fast", 0, false},
		{"gpt-5.1-mini", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := table.Lookup(tc.model)
		if ok != tc.ok || got.InputPer1M != tc.want {
			t.Errorf("Lookup(%q) = (%v, %v), want (%v, %v)", tc.model, got.InputPer1M, ok, tc.want, tc.ok)
		}
	}
}

func TestPriceOrFallbackChargesUnknownModelsAndWarnsOnce(t *testing.T) {
	warned := 0
	warn := func(string) { warned++ }
	table := PriceTable{}
	model := "test-unpriced-model-for-warn-once"
	for range 3 {
		if p := table.PriceOrFallback(model, warn); p != UnknownModelPrice {
			t.Fatalf("PriceOrFallback = %+v, want UnknownModelPrice", p)
		}
	}
	if warned != 1 {
		t.Fatalf("warned %d times, want 1", warned)
	}
	if c := UnknownModelPrice.Cost(1_000_000, 1_000_000, 0, 0); c < 50 {
		t.Fatalf("fallback cost for 1M in + 1M out = $%.2f, want at least the priciest listed model", c)
	}
}

func TestModelPriceLongPromptTier(t *testing.T) {
	p := ModelPrice{InputPer1M: 0.10, OutputPer1M: 0.50, LongPromptThreshold: 100_000,
		Long: &ModelPrice{InputPer1M: 0.50, OutputPer1M: 2.50}}
	if got := p.Cost(100_000, 0, 0, 0); math.Abs(got-0.01) > 1e-9 {
		t.Fatalf("at threshold cost = %v, want 0.01", got)
	}
	// Cached prompt tokens count toward the threshold.
	if got := p.Cost(1_000, 0, 0, 100_000); math.Abs(got-0.0005) > 1e-9 {
		t.Fatalf("over threshold cost = %v, want long-tier 0.0005", got)
	}
}
