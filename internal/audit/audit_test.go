package audit

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-guardrails/aguard/internal/pricing"
)

func TestAudit100RowMarkupAndOutlier(t *testing.T) {
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	// claude-sonnet-4-6: input=$3/1M, output=$15/1M.
	// 10k in ($0.03) + 2k out ($0.03) = $0.06 direct per normal row; billed 1.20x = $0.072.
	// Add 1 outlier row billed at $45.74 with direct = $45.74 / 1.20 (~$38.116667) -> exact 1.20x overall!
	var b strings.Builder
	b.WriteString("timestamp,model,input_tokens,output_tokens,cache_read_tokens,billed_usd\n")
	for i := 0; i < 99; i++ {
		fmt.Fprintf(&b, "2026-12-01T00:%02d:00Z,claude-sonnet-4-6,10000,2000,0,0.072\n", i%60)
	}
	// Outlier row: 1,000,000 in (600k? wait keep <=200k? Actually use claude-opus-4-6 or exact sum:
	// claude-3-5-sonnet has no long-context tier: 1000000 * 3 + 2341111 * 15 = 3.00 + 35.116665 = 38.116665 -> * 1.20 = 45.739998 (~45.74)
	b.WriteString("2026-12-01T01:00:00Z,claude-3-5-sonnet,1000000,2341111,0,45.74\n")

	csvPath := filepath.Join(t.TempDir(), "cursor.csv")
	if err := os.WriteFile(csvPath, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(Options{
		Input:           csvPath,
		Pricing:         tbl,
		SubscriptionUSD: "20",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.RowCount != 100 {
		t.Fatalf("RowCount = %d, want 100", rep.RowCount)
	}
	if math.Abs(rep.EffectiveMultiplier-1.20) > 0.01 {
		t.Fatalf("EffectiveMultiplier = %.4f, want 1.20 ± 0.01", rep.EffectiveMultiplier)
	}
	if len(rep.TopOutliers) == 0 || rep.TopOutliers[0].BilledND != 45_740_000_000 || rep.TopOutliers[0].Index != 101 {
		t.Fatalf("expected row 101 ($45.74) as top outlier, got %+v", rep.TopOutliers)
	}
	if rep.PricingVersion != tbl.Version {
		t.Fatalf("pricing version mismatch: %q vs %q", rep.PricingVersion, tbl.Version)
	}
	if !strings.Contains(rep.SubscriptionNote, "beats direct-API") {
		t.Fatalf("expected subscription break-even note, got %q", rep.SubscriptionNote)
	}
	md, err := Render(rep, "markdown")
	if err != nil || !strings.Contains(md, "45.74") {
		t.Fatalf("markdown render unexpected: %v\n%s", err, md)
	}
}

func TestAuditMissingColumnsAndCacheRange(t *testing.T) {
	tbl, _ := pricing.LoadEmbedded()
	badCSV := filepath.Join(t.TempDir(), "bad.csv")
	_ = os.WriteFile(badCSV, []byte("foo,bar\n1,2\n"), 0o600)
	_, err := Run(Options{Input: badCSV, Pricing: tbl})
	var ie *InputError
	if !errors.As(err, &ie) || !strings.Contains(err.Error(), "foo") {
		t.Fatalf("expected *InputError listing detected headers, got: %v", err)
	}

	noCacheCSV := filepath.Join(t.TempDir(), "nocache.csv")
	_ = os.WriteFile(noCacheCSV, []byte("model,input_tokens,output_tokens,billed_usd\nclaude-sonnet-4-6,100000,10000,0.50\n"), 0o600)
	rep, err := Run(Options{Input: noCacheCSV, Pricing: tbl})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MissingCacheNote == "" || rep.TotalDirectMinND >= rep.TotalDirectMaxND {
		t.Fatalf("expected min/max range when cache column omitted: %+v", rep)
	}
}
