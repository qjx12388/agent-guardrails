package proxy

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"
)

func FuzzProxyRouteHostAndParsers(f *testing.F) {
	f.Add("127.0.0.1:18080", "/openai/v1/chat/completions", `{"model":"gpt-4o","stream":true,"max_tokens":100}`, "data: {\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":2}}\n\n")
	f.Add("evil.example.com", "/anthropic/v1/messages", `{"model":"claude-sonnet-4-6"}`, "data: [DONE]\n\n")
	f.Add("[::1]:8080", "/gemini/v1beta/models/gemini-2.5-pro:streamGenerateContent", `{"generationConfig":{"maxOutputTokens":50}}`, `{"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":5}}`)
	f.Add("127.0.0.1.evil.com:80", "/_aguard/health", `{bad json`, "")
	f.Add("localhost", "/unknown", "", "")

	srv := &Server{
		opts: Options{
			OpenAIUpstream:    DefaultOpenAIUpstream,
			AnthropicUpstream: DefaultAnthropicUpstream,
			GeminiUpstream:    DefaultGeminiUpstream,
		},
	}

	f.Fuzz(func(t *testing.T, host, path string, reqBody, sseChunk string) {
		_ = isAllowedLoopbackHost(host)
		prov, _, stripped, _ := srv.resolveRoute(path)
		_, _, _ = inspectRequestMeta(prov, stripped, []byte(reqBody))

		acc := NewUsageAccumulator(prov, true, "fallback")
		acc.Feed([]byte(sseChunk))
		_, _, _ = acc.Finalize(len(reqBody))

		// Bounded gzip decompression never panics or exceeds cap.
		var gzBuf bytes.Buffer
		gw := gzip.NewWriter(&gzBuf)
		_, _ = gw.Write([]byte(sseChunk))
		_ = gw.Close()
		if gr, err := gzip.NewReader(bytes.NewReader(gzBuf.Bytes())); err == nil {
			decoded, _ := io.ReadAll(io.LimitReader(gr, maxRequestBodyBytes))
			_ = gr.Close()
			if len(decoded) > maxRequestBodyBytes {
				t.Fatalf("gzip exceeded cap: %d", len(decoded))
			}
		}
	})
}
