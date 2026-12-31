package proxy

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agent-guardrails/aguard/internal/breaker"
	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/diagnostics"
	"github.com/agent-guardrails/aguard/internal/id"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/redact"
	"github.com/agent-guardrails/aguard/internal/router"
	"github.com/agent-guardrails/aguard/internal/store"
)

const (
	DefaultOpenAIUpstream    = "https://api.openai.com"
	DefaultAnthropicUpstream = "https://api.anthropic.com"
	DefaultGeminiUpstream    = "https://generativelanguage.googleapis.com"

	maxRequestBodyBytes = 32 * 1024 * 1024
)

var sseReadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 4096)
		return &b
	},
}

// CallUpdate is emitted after each completed or blocked API call for live ticker display.
type CallUpdate struct {
	SessionID      string
	Provider       string
	Model          string
	HTTPStatus     int
	CostND         int64
	SessionTotalND int64
	DayTotalND     int64
	TotalCalls     int64
	InputTokens    int64
	OutputTokens   int64
	UsageSource    string
	PricingSource  string
	BlockedReason  string
}

// Options configures a loopback metering reverse proxy server.
type Options struct {
	Host              string
	Port              int
	SessionID         string
	Store             *store.Store
	Pricing           *pricing.Table
	Breaker           *breaker.Breaker
	Logger            *diagnostics.Logger
	OpenAIUpstream    string
	AnthropicUpstream string
	GeminiUpstream    string
	InjectUsage       bool
	RecordPrompts     bool
	Transport         http.RoundTripper
	OnCallUpdate      func(CallUpdate)
}

// Server is an embedded loopback HTTP metering proxy.
type Server struct {
	opts     Options
	httpSrv  *http.Server
	listener net.Listener
	addr     string
	client   *http.Client

	mu       sync.Mutex
	closed   bool
	callSeq  atomic.Int64
}

// New creates and validates a loopback-only proxy Server.
func New(opts Options) (*Server, error) {
	if opts.Host == "" {
		opts.Host = config.DefaultHost
	}
	if err := config.ValidateLoopback(opts.Host); err != nil {
		return nil, err
	}
	if opts.OpenAIUpstream == "" {
		opts.OpenAIUpstream = DefaultOpenAIUpstream
	}
	if opts.AnthropicUpstream == "" {
		opts.AnthropicUpstream = DefaultAnthropicUpstream
	}
	if opts.GeminiUpstream == "" {
		opts.GeminiUpstream = DefaultGeminiUpstream
	}
	tr := opts.Transport
	if tr == nil {
		tr = &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 0, // Allow long-running LLM reasoning streams
		}
	}
	s := &Server{
		opts:   opts,
		client: &http.Client{Transport: tr},
	}
	s.httpSrv = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 30 * time.Second,
	}
	return s, nil
}

// Start binds strictly to loopback and begins serving in a goroutine.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", fmt.Sprintf("%s:%d", s.opts.Host, s.opts.Port))
	if err != nil {
		return fmt.Errorf("bind loopback proxy %s:%d: %w", s.opts.Host, s.opts.Port, err)
	}
	s.listener = ln
	s.addr = ln.Addr().String()
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return nil
}

// Addr returns host:port after Start().
func (s *Server) Addr() string { return s.addr }

// BaseURL returns http://host:port after Start().
func (s *Server) BaseURL() string { return "http://" + s.addr }

// ProxiedCalls returns total calls handled by this server instance.
func (s *Server) ProxiedCalls() int64 { return s.callSeq.Load() }

// Close gracefully shuts down the proxy server.
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	if s.httpSrv != nil {
		return s.httpSrv.Shutdown(ctx)
	}
	return nil
}

// ServeHTTP routes /_aguard/health, /openai/..., /anthropic/..., and /gemini/...
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !isAllowedLoopbackHost(r.Host) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"type":    "aguard_dns_rebinding_blocked",
				"message": "forbidden Host header: loopback proxy accepts only localhost, 127.0.0.1, or ::1",
			},
		})
		return
	}
	if r.URL.Path == "/_aguard/health" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":     "ok",
			"session_id": s.opts.SessionID,
			"calls":      s.callSeq.Load(),
			"pricing":    s.opts.Pricing.Version,
		})
		return
	}

	provider, upstreamBase, strippedPath, ok := s.resolveRoute(r.URL.Path)
	if !ok {
		http.Error(w, `{"error":{"type":"aguard_route_error","message":"unknown proxy route; expected /openai/, /anthropic/, or /gemini/"}}`, http.StatusNotFound)
		return
	}

	s.callSeq.Add(1)
	start := time.Now()
	callID := id.Short("c_")

	// Read request body (bounded).
	var reqBody []byte
	if r.Body != nil {
		limited := io.LimitReader(r.Body, maxRequestBodyBytes+1)
		b, err := io.ReadAll(limited)
		_ = r.Body.Close()
		if err != nil {
			s.writeProxyError(w, provider, http.StatusBadRequest, "failed to read request body", r.URL.RawQuery, err)
			return
		}
		if len(b) > maxRequestBodyBytes {
			s.writeProxyError(w, provider, http.StatusRequestEntityTooLarge, "request body exceeds 32 MB limit", r.URL.RawQuery, nil)
			return
		}
		reqBody = b
	}

	model, isStream, maxOutTokens := inspectRequestMeta(provider, strippedPath, reqBody)

	// Optionally inject stream_options.include_usage=true on OpenAI streaming chat completions.
	if s.opts.InjectUsage && provider == "openai" && isStream && strings.Contains(strippedPath, "/chat/completions") {
		if patched, changed := injectOpenAIStreamUsage(reqBody); changed {
			reqBody = patched
		}
	}

	// Pre-flight breaker & loop check.
	decision, err := s.opts.Breaker.CheckAndReserve(breaker.ReserveRequest{
		CallID:          callID,
		Provider:        provider,
		Model:           model,
		EndpointPath:    strippedPath,
		Body:            reqBody,
		IsStream:        isStream,
		MaxOutputTokens: maxOutTokens,
	})
	if err != nil {
		s.writeProxyError(w, provider, http.StatusInternalServerError, "circuit breaker internal error", r.URL.RawQuery, err)
		return
	}
	if !decision.Allowed {
		s.writeBlockedResponse(w, provider, decision)
		if s.opts.OnCallUpdate != nil {
			outModel := model
			if decision.RoutedTo != "" {
				outModel = decision.RoutedTo
			}
			s.opts.OnCallUpdate(CallUpdate{
				SessionID:      s.opts.SessionID,
				Provider:       provider,
				Model:          outModel,
				HTTPStatus:     decision.HTTPStatus,
				SessionTotalND: decision.SessionUsedND,
				DayTotalND:     decision.DayUsedND,
				BlockedReason:  decision.Reason,
			})
		}
		return
	}

	effectiveModel := model
	if decision.RoutedTo != "" {
		effectiveModel = decision.RoutedTo
		reqBody, strippedPath, _ = router.RewriteRequestModel(provider, strippedPath, reqBody, effectiveModel)
	}

	targetURL, err := joinUpstreamURL(upstreamBase, strippedPath, r.URL.RawQuery)
	if err != nil {
		_ = s.opts.Store.ReleaseInFlight(callID, http.StatusBadGateway, time.Since(start).Milliseconds())
		s.writeProxyError(w, provider, http.StatusBadGateway, "invalid upstream URL", r.URL.RawQuery, err)
		return
	}

	if s.opts.RecordPrompts && len(reqBody) > 0 {
		s.opts.Logger.Log("prompt_recorded", "info", "proxy", "opt-in prompt recorded", map[string]any{
			"call_id":  callID,
			"provider": provider,
			"model":    effectiveModel,
			"path":     strippedPath,
			"body":     string(reqBody),
		})
	}

	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(reqBody))
	if err != nil {
		_ = s.opts.Store.ReleaseInFlight(callID, http.StatusBadGateway, time.Since(start).Milliseconds())
		s.writeProxyError(w, provider, http.StatusBadGateway, "failed to construct upstream request", r.URL.RawQuery, err)
		return
	}
	copyRequestHeaders(upReq.Header, r.Header)
	// Force uncompressed JSON/SSE for reliable zero-overhead streaming token extraction.
	upReq.Header.Set("Accept-Encoding", "identity")
	upReq.ContentLength = int64(len(reqBody))

	resp, err := s.client.Do(upReq)
	if err != nil {
		dur := time.Since(start).Milliseconds()
		_ = s.opts.Store.ReleaseInFlight(callID, http.StatusBadGateway, dur)
		safeURL := redact.URL(targetURL)
		s.opts.Logger.Log("proxy_error", "error", "proxy", fmt.Sprintf("upstream request failed: %s", safeURL), map[string]any{
			"call_id":  callID,
			"provider": provider,
			"url":      safeURL,
			"error":    redact.Text(err.Error()),
			"headers":  redact.Headers(upReq.Header),
		})
		s.writeProxyError(w, provider, http.StatusBadGateway, "upstream request failed: "+redact.Text(err.Error()), r.URL.RawQuery, err)
		return
	}
	defer resp.Body.Close()

	ttfb := time.Since(start).Milliseconds()
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	respIsSSE := strings.Contains(contentType, "text/event-stream") || isStream
	contentEncoding := strings.ToLower(resp.Header.Get("Content-Encoding"))

	copyResponseHeaders(w.Header(), resp.Header)
	if decision.RoutedTo != "" {
		w.Header().Set("X-Aguard-Routed-From", decision.RoutedFrom)
		w.Header().Set("X-Aguard-Routed-To", decision.RoutedTo)
		w.Header().Set("X-Aguard-Routed-Reason", decision.RoutedReason)
	}
	w.WriteHeader(resp.StatusCode)

	flusher, canFlush := w.(http.Flusher)
	acc := NewUsageAccumulator(provider, respIsSSE, effectiveModel)

	// If upstream ignored Accept-Encoding: identity and returned gzip, decode transparently on a pipe/reader for the accumulator while forwarding original bytes untouched.
	var gzBuf bytes.Buffer
	decodeGzip := contentEncoding == "gzip"

	bufPtr := sseReadBufPool.Get().(*[]byte)
	buf := *bufPtr
	var streamErr error
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if decodeGzip {
				if rem := maxRequestBodyBytes - gzBuf.Len(); rem > 0 {
					if len(chunk) > rem {
						_, _ = gzBuf.Write(chunk[:rem])
					} else {
						_, _ = gzBuf.Write(chunk)
					}
				}
			} else {
				acc.Feed(chunk)
			}
			if _, werr := w.Write(chunk); werr != nil && streamErr == nil {
				streamErr = werr
			}
			if canFlush {
				flusher.Flush()
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				streamErr = rerr
			}
			break
		}
	}
	sseReadBufPool.Put(bufPtr)

	if decodeGzip && gzBuf.Len() > 0 {
		if gr, gerr := gzip.NewReader(bytes.NewReader(gzBuf.Bytes())); gerr == nil {
			if decoded, derr := io.ReadAll(io.LimitReader(gr, maxRequestBodyBytes)); derr == nil {
				acc.Feed(decoded)
			}
			_ = gr.Close()
		}
	}

	dur := time.Since(start).Milliseconds()
	usage, usageSource, finalModel := acc.Finalize(len(reqBody))
	if finalModel == "" {
		finalModel = effectiveModel
	}

	if streamErr != nil {
		safeURL := redact.URL(targetURL)
		s.opts.Logger.Log("proxy_error", "warn", "proxy", "stream interrupted mid-response", map[string]any{
			"call_id":      callID,
			"provider":     provider,
			"url":          safeURL,
			"usage_source": usageSource,
			"error":        redact.Text(streamErr.Error()),
		})
	}
	if resp.StatusCode >= 500 {
		safeURL := redact.URL(targetURL)
		s.opts.Logger.Log("proxy_error", "error", "proxy", fmt.Sprintf("upstream returned HTTP %d", resp.StatusCode), map[string]any{
			"call_id":     callID,
			"provider":    provider,
			"url":         safeURL,
			"http_status": resp.StatusCode,
		})
	}

	costRes := s.opts.Pricing.Compute(provider, finalModel, usage)
	// For HTTP 4xx/5xx error responses with no exact usage, don't over-charge estimated prompt bytes.
	if resp.StatusCode >= 400 && usageSource == UsageEstimated {
		costRes.CostND = 0
	}

	sessionTotal, dayTotal, totalCalls, err := s.opts.Store.ReconcileCall(store.ReconcileParams{
		CallID:           callID,
		SessionID:        s.opts.SessionID,
		Model:            finalModel,
		HTTPStatus:       resp.StatusCode,
		InputTokens:      usage.InputTokens,
		OutputTokens:     usage.OutputTokens,
		CacheReadTokens:  usage.CacheReadTokens,
		CacheWriteTokens: usage.CacheWriteTokens,
		ReasoningTokens:  usage.ReasoningTokens,
		CostND:           costRes.CostND,
		UsageSource:      usageSource,
		PricingSource:    costRes.PricingSource,
		PricingVersion:   costRes.Version,
		DurationMS:       dur,
		TTFBMS:           ttfb,
		HasTTFB:          true,
	})
	if err != nil {
		s.opts.Logger.Log("proxy_error", "error", "store", "failed to reconcile call ledger", map[string]any{
			"call_id": callID, "error": err.Error(),
		})
	}

	if s.opts.OnCallUpdate != nil {
		s.opts.OnCallUpdate(CallUpdate{
			SessionID:      s.opts.SessionID,
			Provider:       provider,
			Model:          finalModel,
			HTTPStatus:     resp.StatusCode,
			CostND:         costRes.CostND,
			SessionTotalND: sessionTotal,
			DayTotalND:     dayTotal,
			TotalCalls:     totalCalls,
			InputTokens:    usage.InputTokens,
			OutputTokens:   usage.OutputTokens,
			UsageSource:    usageSource,
			PricingSource:  costRes.PricingSource,
		})
	}
}

// isAllowedLoopbackHost prevents DNS rebinding attacks against the loopback proxy.
// Permits empty Host, localhost, 127.0.0.1, and ::1 (bracketed or bare) with optional :port.
func isAllowedLoopbackHost(rawHost string) bool {
	h := strings.TrimSpace(rawHost)
	if h == "" {
		return true
	}
	host := h
	if strings.HasPrefix(h, "[") {
		if parsedHost, port, err := net.SplitHostPort(h); err == nil {
			if port != "" && !isValidPortDigits(port) {
				return false
			}
			host = parsedHost
		} else {
			host = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
			if strings.Contains(host, "]") {
				return false
			}
		}
	} else if strings.Count(h, ":") == 1 {
		parsedHost, port, err := net.SplitHostPort(h)
		if err != nil || (port != "" && !isValidPortDigits(port)) {
			return false
		}
		host = parsedHost
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func isValidPortDigits(port string) bool {
	if len(port) == 0 || len(port) > 5 {
		return false
	}
	n := 0
	for i := 0; i < len(port); i++ {
		c := port[i]
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + int(c-'0')
	}
	return n >= 1 && n <= 65535
}

func (s *Server) resolveRoute(reqPath string) (provider, upstream, stripped string, ok bool) {
	switch {
	case reqPath == "/openai" || strings.HasPrefix(reqPath, "/openai/"):
		return "openai", s.opts.OpenAIUpstream, strings.TrimPrefix(reqPath, "/openai"), true
	case reqPath == "/anthropic" || strings.HasPrefix(reqPath, "/anthropic/"):
		return "anthropic", s.opts.AnthropicUpstream, strings.TrimPrefix(reqPath, "/anthropic"), true
	case reqPath == "/gemini" || strings.HasPrefix(reqPath, "/gemini/"):
		return "gemini", s.opts.GeminiUpstream, strings.TrimPrefix(reqPath, "/gemini"), true
	default:
		return "", "", "", false
	}
}

func joinUpstreamURL(base, strippedPath, rawQuery string) (string, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return "", err
	}
	basePath := strings.TrimRight(u.Path, "/")
	inPath := strippedPath
	if inPath == "" {
		inPath = "/"
	}
	if !strings.HasPrefix(inPath, "/") {
		inPath = "/" + inPath
	}
	// Avoid duplicating trailing /v1 when prior base URL already included /v1.
	if basePath == "/v1" && strings.HasPrefix(inPath, "/v1/") {
		basePath = ""
	}
	if basePath == "/v1beta" && strings.HasPrefix(inPath, "/v1beta/") {
		basePath = ""
	}
	u.Path = basePath + inPath
	u.RawQuery = rawQuery
	return u.String(), nil
}

func (s *Server) writeBlockedResponse(w http.ResponseWriter, provider string, d *breaker.Decision) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Aguard-Reason", d.Reason)
	w.Header().Set("X-Aguard-Session-Id", s.opts.SessionID)
	if d.RoutedTo != "" {
		w.Header().Set("X-Aguard-Routed-From", d.RoutedFrom)
		w.Header().Set("X-Aguard-Routed-To", d.RoutedTo)
		w.Header().Set("X-Aguard-Routed-Reason", d.RoutedReason)
	}
	if d.HTTPStatus == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "3600")
	}
	w.WriteHeader(d.HTTPStatus)

	if provider == "gemini" {
		status := "RESOURCE_EXHAUSTED"
		if d.HTTPStatus == http.StatusBadRequest {
			status = "INVALID_ARGUMENT"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    d.HTTPStatus,
				"status":  status,
				"message": d.Message,
			},
		})
		return
	}

	errType := "aguard_budget_exceeded"
	if d.Reason == breaker.ReasonLoopDetected {
		errType = "aguard_loop_detected"
	} else if d.Reason == breaker.ReasonUnknownModel {
		errType = "aguard_unknown_model"
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"type":    errType,
			"code":    d.Reason,
			"message": d.Message,
		},
	})
}

func (s *Server) writeProxyError(w http.ResponseWriter, provider string, status int, msg, rawQuery string, err error) {
	safeMsg := redact.Text(msg)
	if err != nil {
		s.opts.Logger.Log("proxy_error", "error", "proxy", safeMsg, map[string]any{
			"provider": provider,
			"query":    redact.RawQuery(rawQuery),
			"error":    redact.Text(err.Error()),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if provider == "gemini" {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"code":    status,
				"status":  http.StatusText(status),
				"message": safeMsg,
			},
		})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{
			"type":    "aguard_proxy_error",
			"message": safeMsg,
		},
	})
}

func inspectRequestMeta(provider, strippedPath string, body []byte) (model string, isStream bool, maxOutTokens int64) {
	if provider == "gemini" {
		// /v1beta/models/gemini-2.5-pro:streamGenerateContent
		if idx := strings.Index(strippedPath, "/models/"); idx >= 0 {
			rest := strippedPath[idx+len("/models/"):]
			if colon := strings.IndexByte(rest, ':'); colon > 0 {
				model = rest[:colon]
				action := strings.ToLower(rest[colon+1:])
				if strings.Contains(action, "stream") {
					isStream = true
				}
			} else if slash := strings.IndexByte(rest, '/'); slash > 0 {
				model = rest[:slash]
			} else {
				model = rest
			}
		}
	}

	if len(body) == 0 {
		return model, isStream, 0
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return model, isStream, 0
	}
	if m := strField(obj, "model"); m != "" {
		model = m
	}
	if sv, ok := obj["stream"].(bool); ok && sv {
		isStream = true
	}
	for _, k := range []string{"max_completion_tokens", "max_tokens", "max_output_tokens"} {
		if v, ok := intField(obj, k); ok && v > 0 {
			maxOutTokens = v
			break
		}
	}
	if maxOutTokens == 0 {
		if gc, ok := mapField(obj, "generationConfig"); ok {
			if v, ok := intField(gc, "maxOutputTokens"); ok && v > 0 {
				maxOutTokens = v
			}
		}
	}
	return model, isStream, maxOutTokens
}

func injectOpenAIStreamUsage(body []byte) ([]byte, bool) {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil || obj == nil {
		return body, false
	}
	if existing, ok := mapField(obj, "stream_options"); ok {
		if _, hasInc := existing["include_usage"]; hasInc {
			return body, false
		}
		existing["include_usage"] = true
		obj["stream_options"] = existing
	} else {
		obj["stream_options"] = map[string]any{"include_usage": true}
	}
	patched, err := json.Marshal(obj)
	if err != nil {
		return body, false
	}
	return patched, true
}

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"host":                {},
	"content-length":      {},
}

func copyRequestHeaders(dst, src http.Header) {
	for k, vals := range src {
		if _, skip := hopByHopHeaders[strings.ToLower(k)]; skip {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func copyResponseHeaders(dst, src http.Header) {
	for k, vals := range src {
		lk := strings.ToLower(k)
		if _, skip := hopByHopHeaders[lk]; skip {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}
