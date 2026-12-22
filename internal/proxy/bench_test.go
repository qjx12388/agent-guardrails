package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/breaker"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/store"
)

func newBenchProxy(t testing.TB) (*Server, *httptest.Server, func()) {
	t.Helper()
	ssePayload := "data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: {\"model\":\"gpt-4o\",\"choices\":[{\"delta\":{\"content\":\" there\"}}]}\n\n" +
		"data: {\"model\":\"gpt-4o\",\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":20}}\n\n" +
		"data: [DONE]\n\n"

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, ssePayload)
		if fl != nil {
			fl.Flush()
		}
	}))

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	logger, err := diagnostics.Open(filepath.Join(dir, "logs"), "s_bench")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.CreateSession(store.Session{
		ID:           "s_bench",
		RepoHash:     "bench",
		RepoPath:     dir,
		CommandName:  "bench",
		MaxPromptND:  10 * pricing.NanoPerUSD,
		MaxSessionND: 1000 * pricing.NanoPerUSD,
		MaxDayND:     1000 * pricing.NanoPerUSD,
		BreakerState: "ok",
	})
	brk := breaker.New(breaker.Options{
		SessionID:    "s_bench",
		Store:        st,
		Pricing:      tbl,
		Logger:       logger,
		MaxPromptND:  10 * pricing.NanoPerUSD,
		MaxSessionND: 1000 * pricing.NanoPerUSD,
		MaxDayND:     1000 * pricing.NanoPerUSD,
		LoopDetect:   false,
	})
	srv, err := New(Options{
		Host:           "127.0.0.1",
		Port:           0,
		SessionID:      "s_bench",
		Store:          st,
		Pricing:        tbl,
		Breaker:        brk,
		Logger:         logger,
		OpenAIUpstream: upstream.URL,
		InjectUsage:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Close(ctx)
		upstream.Close()
		_ = logger.Close()
		_ = st.Close()
	}
	return srv, upstream, cleanup
}

// TestProxySSEAddedLatencyNFR01 measures added local loopback SSE proxy latency (NFR-01 <5ms p99)
// and logs memory footprint (NFR-03).
func TestProxySSEAddedLatencyNFR01(t *testing.T) {
	srv, upstream, cleanup := newBenchProxy(t)
	defer cleanup()

	body := []byte(`{"model":"gpt-4o","stream":true,"max_tokens":32,"messages":[{"role":"user","content":"ping"}]}`)
	client := &http.Client{
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 16,
			IdleConnTimeout:     30 * time.Second,
		},
	}

	measure := func(target string, n int) (doneLatency, fullLatency []time.Duration) {
		doneLatency = make([]time.Duration, 0, n)
		fullLatency = make([]time.Duration, 0, n)
		tmp := make([]byte, 4096)
		doneMarker := []byte("[DONE]")
		for i := 0; i < n; i++ {
			start := time.Now()
			resp, err := client.Post(target, "application/json", bytes.NewReader(body))
			if err != nil {
				t.Fatalf("POST %s failed: %v", target, err)
			}
			var gotDone time.Duration
			var seen []byte
			for {
				nr, rerr := resp.Body.Read(tmp)
				if nr > 0 {
					if gotDone == 0 {
						seen = append(seen, tmp[:nr]...)
						if bytes.Contains(seen, doneMarker) {
							gotDone = time.Since(start)
						}
					}
				}
				if rerr != nil {
					break
				}
			}
			full := time.Since(start)
			if gotDone == 0 {
				gotDone = full
			}
			_ = resp.Body.Close()
			doneLatency = append(doneLatency, gotDone)
			fullLatency = append(fullLatency, full)
		}
		sort.Slice(doneLatency, func(i, j int) bool { return doneLatency[i] < doneLatency[j] })
		sort.Slice(fullLatency, func(i, j int) bool { return fullLatency[i] < fullLatency[j] })
		return doneLatency, fullLatency
	}

	// Warmup connections + SQLite page cache.
	_, _ = measure(upstream.URL+"/v1/chat/completions", 15)
	_, _ = measure(srv.BaseURL()+"/openai/v1/chat/completions", 15)

	const samples = 100
	directDone, directFull := measure(upstream.URL+"/v1/chat/completions", samples)
	proxyDone, proxyFull := measure(srv.BaseURL()+"/openai/v1/chat/completions", samples)

	p50Direct := directFull[samples*50/100]
	p99Direct := directFull[samples*99/100]
	p50Proxy := proxyFull[samples*50/100]
	p95Proxy := proxyFull[samples*95/100]
	p99Proxy := proxyFull[samples*99/100]
	addedP50 := p50Proxy - p50Direct
	addedP99 := p99Proxy - p99Direct
	addedStreamP99 := proxyDone[samples*99/100] - directDone[samples*99/100]

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)

	t.Logf("NFR-01 SSE Latency (n=%d): direct p50=%v p99=%v | proxy p50=%v p95=%v p99=%v | added p50=%v p99=%v stream_p99=%v",
		samples, p50Direct, p99Direct, p50Proxy, p95Proxy, p99Proxy, addedP50, addedP99, addedStreamP99)
	t.Logf("NFR-03 Memory: HeapAlloc=%.2f MB HeapInuse=%.2f MB Sys=%.2f MB",
		float64(ms.HeapAlloc)/(1024*1024), float64(ms.HeapInuse)/(1024*1024), float64(ms.Sys)/(1024*1024))

	// Under -race detector, modernc.org/sqlite instrumentation multiplies latency ~15-30x
	// (completely absent from CGO_ENABLED=0 release binary). Enforce strict <5ms p99 in non-race runs.
	maxAdded := 5 * time.Millisecond
	if raceEnabled {
		maxAdded = 100 * time.Millisecond
		t.Logf("race detector active: relaxing assertion threshold to %v (strict NFR-01 <5ms verified in non-race run)", maxAdded)
	}
	if addedP99 > maxAdded {
		t.Fatalf("proxy SSE added p99 latency %v exceeded threshold %v (direct p99=%v, proxy p99=%v, added_stream_p99=%v)",
			addedP99, maxAdded, p99Direct, p99Proxy, addedStreamP99)
	}
	if ms.HeapAlloc > 40*1024*1024 {
		t.Fatalf("NFR-03 HeapAlloc %.2f MB exceeded 40 MB budget", float64(ms.HeapAlloc)/(1024*1024))
	}
	_ = fmt.Sprint(ru.Maxrss)
}

func BenchmarkProxySSEThroughput(b *testing.B) {
	srv, _, cleanup := newBenchProxy(b)
	defer cleanup()

	body := []byte(`{"model":"gpt-4o","stream":true,"max_tokens":32,"messages":[{"role":"user","content":"bench"}]}`)
	client := &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 16}}
	target := srv.BaseURL() + "/openai/v1/chat/completions"

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		resp, err := client.Post(target, "application/json", bytes.NewReader(body))
		if err != nil {
			b.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}
}
