package pricing

import (
	"testing"
	"time"
)

func TestParseUSDToNano(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"0", 0},
		{"1", 1_000_000_000},
		{"$2.50", 2_500_000_000},
		{"0.075", 75_000_000},
		{"0.3125", 312_500_000},
		{"0.000000001", 1},
		{"0.0000000015", 2}, // half-up rounding
		{"45.74", 45_740_000_000},
	}
	for _, tc := range cases {
		got, err := ParseUSDToNano(tc.in)
		if err != nil {
			t.Fatalf("ParseUSDToNano(%q) unexpected err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseUSDToNano(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if _, err := ParseUSDToNano("abc"); err == nil {
		t.Fatal("expected error for invalid amount")
	}
}

func TestComputeProviderSemantics(t *testing.T) {
	tbl, err := LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// OpenAI gpt-4o: input=$2.50/1M, cache_read=$1.25/1M, output=$10.00/1M (prompt includes cached; completion includes reasoning)
	oai := tbl.Compute("openai", "gpt-4o", Usage{
		InputTokens:     1_000_000, // 600k uncached + 400k cached
		CacheReadTokens: 400_000,
		OutputTokens:    100_000, // includes 40k reasoning
		ReasoningTokens: 40_000,
	})
	// Expected: 0.6*2.50 + 0.4*1.25 + 0.1*10.00 = 1.50 + 0.50 + 1.00 = $3.00
	if oai.CostND != 3_000_000_000 {
		t.Fatalf("OpenAI cost = %d, want 3000000000 ($3.00)", oai.CostND)
	}
	if oai.PricingSource != SourceTable {
		t.Fatalf("OpenAI pricing_source = %q, want table", oai.PricingSource)
	}

	// Anthropic claude-sonnet-4-6: disjoint input=$3, cache_read=$0.30, cache_write=$3.75, output=$15
	ant := tbl.Compute("anthropic", "claude-sonnet-4-6-20260115", Usage{
		InputTokens:      100_000,
		CacheReadTokens:  50_000,
		CacheWriteTokens: 20_000,
		OutputTokens:     10_000,
	})
	// Expected: 0.1*3 + 0.05*0.30 + 0.02*3.75 + 0.01*15 = 0.30 + 0.015 + 0.075 + 0.15 = $0.54
	if ant.CostND != 540_000_000 {
		t.Fatalf("Anthropic cost = %d, want 540000000 ($0.54)", ant.CostND)
	}

	// Anthropic long-context tier (>200k total input context): input=$6, output=$22.50
	antLong := tbl.Compute("anthropic", "claude-sonnet-4-6", Usage{
		InputTokens:  250_000,
		OutputTokens: 10_000,
	})
	// Expected: 0.25*6 + 0.01*22.50 = 1.50 + 0.225 = $1.725
	if antLong.CostND != 1_725_000_000 {
		t.Fatalf("Anthropic long-context cost = %d, want 1725000000 ($1.725)", antLong.CostND)
	}

	// Gemini gemini-2.5-pro: prompt includes cached; thoughts separate from candidates
	gem := tbl.Compute("gemini", "gemini-2.5-pro", Usage{
		InputTokens:     1_000_000, // 800k uncached + 200k cached
		CacheReadTokens: 200_000,
		OutputTokens:    100_000,
		ReasoningTokens: 100_000, // separate!
	})
	// Wait: >200k triggers long-context tier on gemini-2.5-pro: input=$2.50, cache_read=$0.625, output=$15.00, reasoning=$15.00
	// Expected: 0.8*2.50 + 0.2*0.625 + 0.1*15.00 + 0.1*15.00 = 2.00 + 0.125 + 1.50 + 1.50 = $5.125
	if gem.CostND != 5_125_000_000 {
		t.Fatalf("Gemini long-context cost = %d, want 5125000000 ($5.125)", gem.CostND)
	}

	// Unknown model fallback picks highest-tier model for provider.
	fb := tbl.Compute("anthropic", "claude-future-99", Usage{InputTokens: 1_000_000, OutputTokens: 0})
	if fb.PricingSource != SourceFallback {
		t.Fatalf("expected fallback source, got %q", fb.PricingSource)
	}
	if fb.CostND != 15_000_000_000 {
		t.Fatalf("expected opus fallback $15, got %d", fb.CostND)
	}
}

func TestAgeDays(t *testing.T) {
	tbl, err := LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	days, err := tbl.AgeDays(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if days <= 45 {
		t.Fatalf("expected >45 days, got %d", days)
	}
}
