package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/breaker"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/router"
	"github.com/agent-guardrails/aguard/internal/store"
)

func TestModelFallbackRoutingAndHardStop(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	logger, err := diagnostics.Open(dir, "s_route")
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	const (
		maxPromptND  = int64(2_000_000_000) // $2.00
		maxSessionND = int64(1_000_000_000) // $1.00
		maxDayND     = int64(5_000_000_000) // $5.00
	)
	if err := st.CreateSession(store.Session{
		ID:           "s_route",
		RepoHash:     "rh",
		RepoPath:     dir,
		CommandName:  "test",
		MaxPromptND:  maxPromptND,
		MaxSessionND: maxSessionND,
		MaxDayND:     maxDayND,
		BreakerState: "ok",
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var seenModels []string
	var seenPaths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var obj map[string]any
		_ = json.Unmarshal(body, &obj)
		m, _ := obj["model"].(string)
		mu.Lock()
		seenModels = append(seenModels, m)
		seenPaths = append(seenPaths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/messages"):
			_, _ = w.Write([]byte(`{"id":"msg_1","model":"` + m + `","usage":{"input_tokens":100,"output_tokens":50}}`))
		case strings.HasPrefix(r.URL.Path, "/v1/chat/completions"):
			_, _ = w.Write([]byte(`{"id":"chat_1","model":"` + m + `","usage":{"prompt_tokens":100,"completion_tokens":50}}`))
		default:
			_, _ = w.Write([]byte(`{"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":50}}`))
		}
	}))
	defer upstream.Close()

	rt := router.New(router.Config{
		Enabled: router.BoolPtr(true),
		Rules: []router.Rule{
			{Scope: "session", AtRatio: 0.80, Provider: "anthropic", From: "claude-opus-4-6", To: "claude-sonnet-4-6"},
			{Scope: "day", AtRatio: 0.80, Provider: "openai", From: "gpt-5", To: "gpt-4o-mini"},
			{Scope: "day", AtRatio: 0.80, Provider: "gemini", From: "gemini-2.5-pro", To: "gemini-2.5-flash"},
		},
	})

	brk := breaker.New(breaker.Options{
		SessionID:              "s_route",
		Store:                  st,
		Pricing:                tbl,
		Router:                 rt,
		Logger:                 logger,
		MaxPromptND:            maxPromptND,
		MaxSessionND:           maxSessionND,
		MaxDayND:               maxDayND,
		WarnRatio:              0.80,
		DefaultMaxOutputTokens: 1000,
		LoopDetect:             false,
	})

	srv, err := New(Options{
		SessionID:         "s_route",
		Store:             st,
		Pricing:           tbl,
		Breaker:           brk,
		Logger:            logger,
		AnthropicUpstream: upstream.URL,
		OpenAIUpstream:    upstream.URL,
		GeminiUpstream:    upstream.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
	}()

	post := func(path, body string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp
	}

	// 1. Below 80%: primary claude-opus-4-6 untouched.
	resp := post("/anthropic/v1/messages", `{"model":"claude-opus-4-6","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != 200 || resp.Header.Get("X-Aguard-Routed-To") != "" {
		t.Fatalf("call 1 unexpected: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	// Seed committed session spend to $0.85 (85% of $1.00 session cap) and day spend to $4.10 (82% of $5.00 day cap).
	seedCall := func(id string, costND int64) {
		_, err := st.ReserveCall(store.ReserveParams{
			CallID: id, SessionID: "s_route", DayBucket: brk.DayBucket(time.Now().UTC()),
			TS: time.Now().UTC().Format(time.RFC3339Nano), Provider: "anthropic", Model: "claude-opus-4-6",
			EndpointPath: "/v1/messages", RequestSHA256: id, EstCostND: costND,
			MaxPromptND: 10 * maxPromptND, MaxSessionND: 10 * maxSessionND, MaxDayND: 10 * maxDayND,
			PricingSource: "table", PricingVersion: tbl.Version,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := st.ReconcileCall(store.ReconcileParams{
			CallID: id, SessionID: "s_route", Model: "claude-opus-4-6", HTTPStatus: 200,
			CostND: costND, UsageSource: "exact", PricingSource: "table", PricingVersion: tbl.Version,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seedCall("c_seed_sess", 850_000_000)

	// 2. At 85% session cap: Anthropic rewrites claude-opus-4-6 -> claude-sonnet-4-6.
	resp = post("/anthropic/v1/messages", `{"model":"claude-opus-4-6","max_tokens":1000,"messages":[{"role":"user","content":"edit"}]}`)
	if resp.StatusCode != 200 {
		t.Fatalf("routed anthropic call failed: status=%d reason=%s", resp.StatusCode, resp.Header.Get("X-Aguard-Reason"))
	}
	if resp.Header.Get("X-Aguard-Routed-From") != "claude-opus-4-6" ||
		resp.Header.Get("X-Aguard-Routed-To") != "claude-sonnet-4-6" ||
		resp.Header.Get("X-Aguard-Routed-Reason") != "budget_ratio_80pct" {
		t.Fatalf("missing X-Aguard-Routed-* headers: %v", resp.Header)
	}

	// Verify day cap 82% triggers OpenAI & Gemini rules (keep session spend under $1.00 by checking with larger session cap? Seed extra only on another session for day bucket!).
	_ = st.CreateSession(store.Session{
		ID: "s_other", RepoHash: "rh", RepoPath: dir, CommandName: "other",
		MaxPromptND: maxPromptND, MaxSessionND: maxSessionND, MaxDayND: maxDayND, BreakerState: "ok",
	})
	_, _ = st.ReserveCall(store.ReserveParams{
		CallID: "c_day_seed", SessionID: "s_other", DayBucket: brk.DayBucket(time.Now().UTC()),
		TS: time.Now().UTC().Format(time.RFC3339Nano), Provider: "openai", Model: "gpt-5",
		EndpointPath: "/v1/chat/completions", RequestSHA256: "d1", EstCostND: 3_300_000_000,
		MaxPromptND: 10 * maxDayND, MaxSessionND: 10 * maxDayND, MaxDayND: 10 * maxDayND,
		PricingSource: "table", PricingVersion: tbl.Version,
	})
	_, _, _, _ = st.ReconcileCall(store.ReconcileParams{
		CallID: "c_day_seed", SessionID: "s_other", Model: "gpt-5", HTTPStatus: 200,
		CostND: 3_300_000_000, UsageSource: "exact", PricingSource: "table", PricingVersion: tbl.Version,
	})

	resp = post("/openai/v1/chat/completions", `{"model":"gpt-5","max_tokens":500,"messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != 200 || resp.Header.Get("X-Aguard-Routed-To") != "gpt-4o-mini" {
		t.Fatalf("openai route failed: status=%d headers=%v", resp.StatusCode, resp.Header)
	}
	resp = post("/gemini/v1beta/models/gemini-2.5-pro:streamGenerateContent", `{"contents":[]}`)
	if resp.StatusCode != 200 || resp.Header.Get("X-Aguard-Routed-To") != "gemini-2.5-flash" {
		t.Fatalf("gemini route failed: status=%d headers=%v", resp.StatusCode, resp.Header)
	}

	mu.Lock()
	gotModels := append([]string(nil), seenModels...)
	gotPaths := append([]string(nil), seenPaths...)
	mu.Unlock()
	if len(gotModels) != 4 ||
		gotModels[0] != "claude-opus-4-6" ||
		gotModels[1] != "claude-sonnet-4-6" ||
		gotModels[2] != "gpt-4o-mini" ||
		gotPaths[3] != "/v1beta/models/gemini-2.5-flash:streamGenerateContent" {
		t.Fatalf("upstream saw unexpected models=%v paths=%v", gotModels, gotPaths)
	}

	// 3. Push session spend past 100% cap: even downgraded model MUST return HTTP 429!
	seedCall("c_seed_cap", 200_000_000)
	resp = post("/anthropic/v1/messages", `{"model":"claude-opus-4-6","max_tokens":1000,"messages":[{"role":"user","content":"stop"}]}`)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("X-Aguard-Reason") != breaker.ReasonSessionExceeded {
		t.Fatalf("expected 429 hard stop at 100%% cap, got status=%d reason=%s", resp.StatusCode, resp.Header.Get("X-Aguard-Reason"))
	}

	// 4. Verify SQLite requested_model & routed_reason and JSONL model_fallback event.
	calls, err := st.ListAPICalls(store.SpendFilter{SessionID: "s_route"})
	if err != nil {
		t.Fatal(err)
	}
	foundRouted := false
	for _, c := range calls {
		if c.RequestedModel == "claude-opus-4-6" && c.Model == "claude-sonnet-4-6" && c.RoutedReason.String == "budget_ratio_80pct" {
			foundRouted = true
		}
	}
	if !foundRouted {
		t.Fatalf("expected routed row in api_calls, got %+v", calls)
	}
	logData, err := os.ReadFile(filepath.Join(dir, "s_route.jsonl"))
	if err != nil || !strings.Contains(string(logData), `"event_type":"model_fallback"`) {
		t.Fatalf("expected model_fallback JSONL log, err=%v content=%s", err, string(logData))
	}
}
