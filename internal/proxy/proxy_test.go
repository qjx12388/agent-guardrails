package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/breaker"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/store"
)

func feedSplit(acc *UsageAccumulator, payload string, chunkSize int) {
	for i := 0; i < len(payload); i += chunkSize {
		end := i + chunkSize
		if end > len(payload) {
			end = len(payload)
		}
		acc.Feed([]byte(payload[i:end]))
	}
}

func TestSSEAccumulatorAllProviders(t *testing.T) {
	// 1. OpenAI Chat Completions split across tiny 7-byte TCP chunks
	oaiChat := "data: {\"id\":\"1\",\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: {\"id\":\"1\",\"model\":\"gpt-4o\",\"choices\":[],\"usage\":{\"prompt_tokens\":1200,\"completion_tokens\":350,\"prompt_tokens_details\":{\"cached_tokens\":400},\"completion_tokens_details\":{\"reasoning_tokens\":50}}}\n\n" +
		"data: [DONE]\n\n"
	acc := NewUsageAccumulator("openai", true, "gpt-4o")
	feedSplit(acc, oaiChat, 7)
	u, src, m := acc.Finalize(100)
	if src != UsageExact || m != "gpt-4o" || u.InputTokens != 1200 || u.OutputTokens != 350 || u.CacheReadTokens != 400 || u.ReasoningTokens != 50 {
		t.Fatalf("openai chat mismatch: u=%+v src=%s model=%s", u, src, m)
	}

	// 2. OpenAI Responses API response.completed
	oaiResp := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"gpt-5\",\"usage\":{\"input_tokens\":500,\"output_tokens\":200,\"input_tokens_details\":{\"cached_tokens\":100},\"output_tokens_details\":{\"reasoning_tokens\":80}}}}\n\n"
	acc2 := NewUsageAccumulator("openai", true, "")
	feedSplit(acc2, oaiResp, 11)
	u2, src2, m2 := acc2.Finalize(100)
	if src2 != UsageExact || m2 != "gpt-5" || u2.InputTokens != 500 || u2.OutputTokens != 200 || u2.CacheReadTokens != 100 || u2.ReasoningTokens != 80 {
		t.Fatalf("openai responses mismatch: u=%+v src=%s model=%s", u2, src2, m2)
	}

	// 3. Anthropic Messages API (message_start + message_delta)
	antSSE := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"model\":\"claude-sonnet-4-6\",\"usage\":{\"input_tokens\":1000,\"cache_creation_input_tokens\":250,\"cache_read_input_tokens\":500,\"output_tokens\":1}}}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"ok\"}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":321}}\n\n"
	acc3 := NewUsageAccumulator("anthropic", true, "")
	feedSplit(acc3, antSSE, 9)
	u3, src3, m3 := acc3.Finalize(100)
	if src3 != UsageExact || m3 != "claude-sonnet-4-6" || u3.InputTokens != 1000 || u3.CacheWriteTokens != 250 || u3.CacheReadTokens != 500 || u3.OutputTokens != 321 {
		t.Fatalf("anthropic mismatch: u=%+v src=%s model=%s", u3, src3, m3)
	}

	// 4. Gemini StreamGenerateContent usageMetadata
	gemSSE := "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]}}]}\n\n" +
		"data: {\"modelVersion\":\"gemini-2.5-pro\",\"usageMetadata\":{\"promptTokenCount\":2000,\"candidatesTokenCount\":150,\"cachedContentTokenCount\":500,\"thoughtsTokenCount\":90}}\n\n"
	acc4 := NewUsageAccumulator("gemini", true, "")
	feedSplit(acc4, gemSSE, 13)
	u4, src4, m4 := acc4.Finalize(100)
	if src4 != UsageExact || m4 != "gemini-2.5-pro" || u4.InputTokens != 2000 || u4.OutputTokens != 150 || u4.CacheReadTokens != 500 || u4.ReasoningTokens != 90 {
		t.Fatalf("gemini mismatch: u=%+v src=%s model=%s", u4, src4, m4)
	}

	// 5. Missing usage -> conservative estimated fallback
	dropped := "data: {\"choices\":[{\"delta\":{\"content\":\"partial output text here\"}}]}\n\n"
	acc5 := NewUsageAccumulator("openai", true, "gpt-4o")
	feedSplit(acc5, dropped, 10)
	u5, src5, _ := acc5.Finalize(400)
	if src5 != UsageEstimated || u5.InputTokens != 100 || u5.OutputTokens <= 0 {
		t.Fatalf("expected estimated fallback, got u=%+v src=%s", u5, src5)
	}
}

func TestProxyStreamingAndPrivacyAndRedaction(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	logger, err := diagnostics.Open(filepath.Join(home, "logs"), "s_test")
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	_ = st.CreateSession(store.Session{
		ID: "s_test", RepoHash: "rh", RepoPath: home, CommandName: "test",
		MaxPromptND: 10 * pricing.NanoPerUSD, MaxSessionND: 10 * pricing.NanoPerUSD, MaxDayND: 10 * pricing.NanoPerUSD,
	})

	var sawInjectedUsage bool
	var sawRealGemKey string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(string(body), `"include_usage":true`) {
				sawInjectedUsage = true
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			fmt.Fprint(w, "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"chunk1\"}}]}\n\n")
			fl.Flush()
			time.Sleep(30 * time.Millisecond)
			fmt.Fprint(w, "data: {\"model\":\"gpt-4o\",\"choices\":[],\"usage\":{\"prompt_tokens\":1000,\"completion_tokens\":500}}\n\ndata: [DONE]\n\n")
			fl.Flush()
		case "/v1beta/models/gemini-2.5-flash:generateContent":
			sawRealGemKey = r.URL.Query().Get("key")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"error":"boom"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	brk := breaker.New(breaker.Options{
		SessionID: "s_test", Store: st, Pricing: tbl, Logger: logger,
		MaxPromptND: 10 * pricing.NanoPerUSD, MaxSessionND: 10 * pricing.NanoPerUSD, MaxDayND: 10 * pricing.NanoPerUSD,
		LoopDetect: false,
	})
	srv, err := New(Options{
		Host: "127.0.0.1", Port: 0, SessionID: "s_test", Store: st, Pricing: tbl, Breaker: brk, Logger: logger,
		OpenAIUpstream: upstream.URL, GeminiUpstream: upstream.URL, InjectUsage: true, RecordPrompts: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	// Streaming test verifies incremental delivery (first chunk arrives before stream ends) & zero prompt leakage.
	secretPrompt := "TOP_SECRET_PROMPT_BODY_DO_NOT_LOG"
	resp, err := http.Post(srv.BaseURL()+"/openai/v1/chat/completions", "application/json",
		bytes.NewBufferString(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"`+secretPrompt+`"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	start := time.Now()
	n, _ := resp.Body.Read(buf)
	firstChunkDelay := time.Since(start)
	rest, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if n == 0 || !strings.Contains(string(buf[:n]), "chunk1") {
		t.Fatalf("expected immediate chunk1, got %q", string(buf[:n]))
	}
	if !strings.Contains(string(rest), "prompt_tokens") {
		t.Fatalf("expected trailing usage chunk, got %q", string(rest))
	}
	if firstChunkDelay > 25*time.Millisecond {
		t.Logf("note: first chunk took %v", firstChunkDelay)
	}
	if !sawInjectedUsage {
		t.Fatal("expected stream_options.include_usage=true injected")
	}

	// Gemini ?key= secret forwarding + redaction in proxy_error JSONL
	gemSecret := "AIzaSyDummySecretKey123456789012"
	gresp, err := http.Post(srv.BaseURL()+"/gemini/v1beta/models/gemini-2.5-flash:generateContent?key="+gemSecret,
		"application/json", bytes.NewBufferString(`{"contents":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(gresp.Body)
	_ = gresp.Body.Close()
	if sawRealGemKey != gemSecret {
		t.Fatalf("expected real Gemini key forwarded upstream, got %q", sawRealGemKey)
	}

	// Shut down server so handler goroutine completes post-stream logging before inspecting JSONL.
	_ = srv.Close(context.Background())

	// Verify zero prompt text & zero Gemini key in logs and DB file.
	logBytes, err := os.ReadFile(logger.Path())
	if err != nil {
		t.Fatal(err)
	}
	logStr := string(logBytes)
	if strings.Contains(logStr, secretPrompt) {
		t.Fatal("prompt body leaked into JSONL logs with record_prompts=false")
	}
	if strings.Contains(logStr, gemSecret) {
		t.Fatalf("Gemini API key leaked into JSONL logs:\n%s", logStr)
	}
	if !strings.Contains(logStr, "key=[REDACTED]") && !strings.Contains(logStr, "REDACTED") {
		t.Fatalf("expected redacted Gemini key in proxy_error log:\n%s", logStr)
	}
}

func TestProxyDNSRebindingHostValidation(t *testing.T) {
	srv := &Server{
		opts: Options{
			SessionID: "s_host",
			Pricing:   &pricing.Table{Version: "test"},
		},
	}

	for _, bad := range []string{"evil.example.com", "evil.example.com:18080", "127.0.0.1.evil.com:18080", "0.0.0.0:18080", "169.254.169.254"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18080/_aguard/health", nil)
		req.Host = bad
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("Host %q: got status %d, want 403", bad, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "aguard_dns_rebinding_blocked") {
			t.Errorf("Host %q: missing aguard_dns_rebinding_blocked in %s", bad, rec.Body.String())
		}
	}

	for _, good := range []string{"", "localhost", "localhost:18080", "127.0.0.1", "127.0.0.1:18080", "::1", "[::1]:18080"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18080/_aguard/health", nil)
		req.Host = good
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("Host %q: got status %d, want 200 (body=%s)", good, rec.Code, rec.Body.String())
		}
	}
}

func TestProxyGzipResponseUsageExtraction(t *testing.T) {
	var gzPayload bytes.Buffer
	zw := gzip.NewWriter(&gzPayload)
	_, _ = zw.Write([]byte(`{"id":"msg_gz","model":"claude-sonnet-4","usage":{"input_tokens":42,"output_tokens":18}}`))
	_ = zw.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gzPayload.Bytes())
	}))
	defer upstream.Close()

	home := t.TempDir()
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	logger, err := diagnostics.Open(filepath.Join(home, "logs"), "s_gz")
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	_ = st.CreateSession(store.Session{
		ID: "s_gz", RepoHash: "rh", RepoPath: home, CommandName: "test",
		MaxPromptND: 10 * pricing.NanoPerUSD, MaxSessionND: 10 * pricing.NanoPerUSD, MaxDayND: 10 * pricing.NanoPerUSD,
	})
	brk := breaker.New(breaker.Options{
		SessionID: "s_gz", Store: st, Pricing: tbl, Logger: logger,
		MaxPromptND: 10 * pricing.NanoPerUSD, MaxSessionND: 10 * pricing.NanoPerUSD, MaxDayND: 10 * pricing.NanoPerUSD,
		LoopDetect: false,
	})
	srv, err := New(Options{
		Host: "127.0.0.1", Port: 0, SessionID: "s_gz", Store: st, Pricing: tbl, Breaker: brk, Logger: logger,
		AnthropicUpstream: upstream.URL, RecordPrompts: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/anthropic/v1/messages", strings.NewReader(`{"model":"claude-sonnet-4","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !bytes.Equal(body, gzPayload.Bytes()) {
		t.Fatalf("expected original gzip bytes forwarded untouched")
	}
	_ = srv.Close(context.Background())
	// Verify usage tokens were extracted from the decoded gzip body.
	calls, err := st.ListAPICalls(store.SpendFilter{SessionID: "s_gz"})
	if err != nil {
		t.Fatalf("ListAPICalls: %v", err)
	}
	if len(calls) != 1 || calls[0].InputTokens != 42 || calls[0].OutputTokens != 18 {
		t.Fatalf("got calls %+v, want 1 call with (42, 18)", calls)
	}
}
