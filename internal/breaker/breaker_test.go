package breaker

import (
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/store"
)

func setupBreaker(t *testing.T, maxPrompt, maxSession, maxDay int64, loopDetect bool) (*Breaker, *store.Store, *diagnostics.Logger) {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	logger, err := diagnostics.Open(filepath.Join(home, "logs"), "s_brk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	if err := st.CreateSession(store.Session{
		ID: "s_brk", RepoHash: "rh", RepoPath: home, CommandName: "test",
		MaxPromptND: maxPrompt, MaxSessionND: maxSession, MaxDayND: maxDay,
	}); err != nil {
		t.Fatal(err)
	}
	b := New(Options{
		SessionID:           "s_brk",
		Store:               st,
		Pricing:             tbl,
		Logger:              logger,
		MaxPromptND:         maxPrompt,
		MaxSessionND:        maxSession,
		MaxDayND:            maxDay,
		WarnRatio:           0.80,
		DayResetTZ:          "UTC",
		LoopDetect:          loopDetect,
		LoopRepeatThreshold: 3,
		LoopRepeatWindow:    60 * time.Second,
		MaxRPM:              40,
		NoProgressCalls:     12,
		NoProgressND:        3 * pricing.NanoPerUSD,
	})
	return b, st, logger
}

func TestConcurrent20GoroutineSessionCapEnforcement(t *testing.T) {
	// Cap = $0.50, each deterministic request = $0.20 -> at most 2 allowed, 18 blocked with budget_session_exceeded.
	capND := int64(500_000_000)
	reqND := int64(200_000_000)
	b, st, _ := setupBreaker(t, 2*pricing.NanoPerUSD, capND, 10*pricing.NanoPerUSD, false)

	var allowed, blocked atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			d, err := b.CheckAndReserve(ReserveRequest{
				CallID:        fmt.Sprintf("c_%02d", idx),
				Provider:      "openai",
				Model:         "gpt-4o",
				EndpointPath:  "/v1/chat/completions",
				Body:          []byte(fmt.Sprintf(`{"n":%d}`, idx)),
				EstOverrideND: reqND,
			})
			if err != nil {
				t.Errorf("CheckAndReserve err: %v", err)
				return
			}
			if d.Allowed {
				allowed.Add(1)
				_, _, _, _ = st.ReconcileCall(store.ReconcileParams{
					CallID: fmt.Sprintf("c_%02d", idx), SessionID: "s_brk", Model: "gpt-4o",
					HTTPStatus: 200, CostND: reqND, UsageSource: "exact", PricingSource: "table", PricingVersion: "v1",
				})
			} else {
				if d.Reason != ReasonSessionExceeded || d.HTTPStatus != 429 || d.ExitCode != ExitBudgetTrip {
					t.Errorf("unexpected block decision: %+v", d)
				}
				blocked.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if allowed.Load() != 2 || blocked.Load() != 18 {
		t.Fatalf("expected 2 allowed / 18 blocked, got %d allowed / %d blocked", allowed.Load(), blocked.Load())
	}
	sessND, _, err := st.CurrentTotals("s_brk", b.DayBucket(time.Now().UTC()))
	if err != nil {
		t.Fatal(err)
	}
	if sessND > capND {
		t.Fatalf("committed spend %d exceeded cap %d", sessND, capND)
	}
}

func TestLoopDetectorIdenticalBodyHash(t *testing.T) {
	b, _, _ := setupBreaker(t, 5*pricing.NanoPerUSD, 50*pricing.NanoPerUSD, 50*pricing.NanoPerUSD, true)

	for i := 0; i < 3; i++ {
		body := []byte(fmt.Sprintf(`{"model":"gpt-4o","request_id":"req-%d","timestamp":%d,"messages":[{"role":"user","content":"same"}]}`, i, i))
		d, err := b.CheckAndReserve(ReserveRequest{
			CallID:        fmt.Sprintf("c_loop_%d", i),
			Provider:      "openai",
			Model:         "gpt-4o",
			EndpointPath:  "/v1/chat/completions",
			Body:          body,
			EstOverrideND: 100_000,
		})
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 && !d.Allowed {
			t.Fatalf("call %d should be allowed, got %+v", i, d)
		}
		if i == 2 {
			if d.Allowed || d.Reason != ReasonLoopDetected || d.HTTPStatus != 429 || d.ExitCode != ExitLoopTrip {
				t.Fatalf("call 3 should trip loop_detected (exit 43), got %+v", d)
			}
		}
	}
}
