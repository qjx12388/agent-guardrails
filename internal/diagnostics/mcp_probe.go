package diagnostics

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/agent-guardrails/aguard/internal/redact"
)

const (
	// DefaultMCPTimeout is the hard upper bound for live MCP probes.
	DefaultMCPTimeout = 10 * time.Second
	// MaxMCPBodyBytes caps stdio stdout, stderr, and HTTP response bodies at 64 KB.
	MaxMCPBodyBytes = 64 * 1024
)

var reWWWAuthSecret = regexp.MustCompile(`(?i)((?:token|access_token|secret|password|client_secret)\s*=\s*"?)([^",\s]+)`)

// MCPProbeOptions configures a live MCP stdio or HTTP diagnostic probe.
type MCPProbeOptions struct {
	Name       string
	Stdio      string
	URL        string
	Headers    []string // "Name: Value"
	ProbeOAuth bool
	Timeout    time.Duration
}

// MCPProbeResult holds structured, strictly redacted MCP probe output.
type MCPProbeResult struct {
	Mode            string            `json:"mode"` // stdio|http
	Name            string            `json:"name,omitempty"`
	Target          string            `json:"target"`
	OK              bool              `json:"ok"`
	StatusCode      int               `json:"status_code,omitempty"`
	ContentType     string            `json:"content_type,omitempty"`
	ExitCode        int               `json:"exit_code,omitempty"`
	Signal          string            `json:"signal,omitempty"`
	DurationMS      int64             `json:"duration_ms"`
	ProtocolVersion string            `json:"protocol_version,omitempty"`
	ServerInfo      map[string]any    `json:"server_info,omitempty"`
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`
	WWWAuthenticate string            `json:"www_authenticate,omitempty"`
	OAuthMetadata   map[string]any    `json:"oauth_metadata,omitempty"`
	ResponseExcerpt string            `json:"response_excerpt,omitempty"`
	StderrTail      string            `json:"stderr_tail,omitempty"`
	MatchedPattern  string            `json:"matched_pattern,omitempty"`
	Hint            string            `json:"hint,omitempty"`
	Error           string            `json:"error,omitempty"`
	Redacted        bool              `json:"redacted"`
}

const mcpInitializePayload = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"aguard","version":"0.3.0"}}}`

// ProbeMCP runs a bounded, redacted stdio or HTTP JSON-RPC initialize probe against an MCP server.
func ProbeMCP(ctx context.Context, opts MCPProbeOptions) *MCPProbeResult {
	timeout := opts.Timeout
	if timeout <= 0 || timeout > DefaultMCPTimeout {
		timeout = DefaultMCPTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stdio := strings.TrimSpace(opts.Stdio)
	rawURL := strings.TrimSpace(opts.URL)
	if (stdio == "" && rawURL == "") || (stdio != "" && rawURL != "") {
		return &MCPProbeResult{
			Name:     opts.Name,
			OK:       false,
			Error:    "exactly one of stdio or url must be specified",
			Redacted: true,
		}
	}
	if stdio != "" {
		return probeMCPStdio(probeCtx, opts.Name, stdio)
	}
	return probeMCPHTTP(probeCtx, opts, rawURL)
}

func probeMCPStdio(ctx context.Context, name, cmdLine string) *MCPProbeResult {
	start := time.Now()
	argv := splitCommandLine(cmdLine)
	res := &MCPProbeResult{
		Mode:     "stdio",
		Name:     name,
		Target:   strings.Join(redact.Args(argv), " "),
		Redacted: true,
	}
	if len(argv) == 0 {
		res.Error = "empty stdio command"
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = isolatedProbeEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		res.Error = redact.Text(fmt.Sprintf("stdin pipe: %v", err))
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		res.Error = redact.Text(fmt.Sprintf("stdout pipe: %v", err))
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}
	stderrRing := NewRingBuffer(MaxMCPBodyBytes)
	cmd.Stderr = stderrRing

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		res.Error = redact.Text(fmt.Sprintf("start failed: %v", err))
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}

	pid := 0
	if cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	killGroup := func() {
		if pid > 0 {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}

	// Send single JSON-RPC 2.0 initialize frame.
	_, _ = io.WriteString(stdin, mcpInitializePayload+"\n")

	type readOut struct {
		data []byte
		err  error
	}
	outCh := make(chan readOut, 1)
	go func() {
		lr := io.LimitReader(stdout, MaxMCPBodyBytes)
		br := bufio.NewReader(lr)
		var buf bytes.Buffer
		for {
			line, rerr := br.ReadBytes('\n')
			if len(line) > 0 {
				buf.Write(line)
				trimmed := bytes.TrimSpace(buf.Bytes())
				if json.Valid(trimmed) {
					outCh <- readOut{data: buf.Bytes()}
					return
				}
			}
			if rerr != nil {
				outCh <- readOut{data: buf.Bytes(), err: rerr}
				return
			}
		}
	}()

	waitDone := make(chan error, 1)
	var stdoutBytes []byte
	timedOut := false

	select {
	case r := <-outCh:
		stdoutBytes = r.data
		_ = stdin.Close()
	case <-ctx.Done():
		timedOut = true
		killGroup()
		_ = stdin.Close()
		select {
		case r := <-outCh:
			stdoutBytes = r.data
		case <-time.After(250 * time.Millisecond):
		}
	}

	go func() {
		waitDone <- cmd.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-time.After(300 * time.Millisecond):
		// Stdio MCP server stayed alive waiting for more RPC calls after answering initialize.
		killGroup()
		select {
		case waitErr = <-waitDone:
		case <-time.After(300 * time.Millisecond):
		}
	}

	res.DurationMS = time.Since(start).Milliseconds()
	res.StderrTail = stderrRing.Tail(MaxMCPBodyBytes)
	res.ResponseExcerpt = redact.Text(truncateBytes(stdoutBytes, MaxMCPBodyBytes))

	if waitErr != nil {
		var ee *exec.ExitError
		if errors.As(waitErr, &ee) {
			if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
				if ws.Signaled() {
					res.Signal = ws.Signal().String()
					res.ExitCode = 128 + int(ws.Signal())
				} else {
					res.ExitCode = ws.ExitStatus()
				}
			} else {
				res.ExitCode = ee.ExitCode()
			}
		}
	}

	if timedOut {
		res.Error = "stdio probe timed out"
	}

	parseInitializeResult(stdoutBytes, res)

	// Classify stderr and stdout markers for OAuth/MCP/SIGTRAP hints.
	combined := res.StderrTail + "\n" + res.ResponseExcerpt
	if diag := ClassifyStderr(res.ExitCode, res.Signal, combined); diag != nil {
		res.MatchedPattern = diag.MatchedPattern
		res.Hint = diag.Hint
		if res.Error == "" && !res.OK {
			res.Error = diag.Message
		}
	}

	if res.ExitCode == 133 || strings.EqualFold(res.Signal, "SIGTRAP") {
		res.OK = false
		if res.MatchedPattern == "" {
			res.MatchedPattern = "exit_133_SIGTRAP"
		}
		if res.Hint == "" {
			res.Hint = ExitHint(res.ExitCode, res.Signal)
		}
	}
	if !timedOut && res.Error == "" && res.ProtocolVersion != "" && res.ExitCode != 133 && !strings.EqualFold(res.Signal, "SIGTRAP") {
		res.OK = true
	}
	// Final redaction sweep on any free-form fields.
	res.Error = redact.Text(res.Error)
	res.Hint = redact.Text(res.Hint)
	return res
}

func probeMCPHTTP(ctx context.Context, opts MCPProbeOptions, rawURL string) *MCPProbeResult {
	start := time.Now()
	res := &MCPProbeResult{
		Mode:     "http",
		Name:     opts.Name,
		Target:   redact.URL(rawURL),
		Redacted: true,
	}

	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		res.Error = "invalid MCP URL (expected http:// or https://)"
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}

	reqHeaders := make(http.Header)
	reqHeaders.Set("Content-Type", "application/json")
	reqHeaders.Set("Accept", "application/json, text/event-stream")
	for _, h := range opts.Headers {
		k, v, ok := strings.Cut(h, ":")
		if !ok || strings.TrimSpace(k) == "" {
			res.Error = "invalid header format (expected 'Name: Value')"
			res.DurationMS = time.Since(start).Milliseconds()
			return res
		}
		reqHeaders.Add(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	res.RequestHeaders = redact.Headers(reqHeaders)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(mcpInitializePayload))
	if err != nil {
		res.Error = redact.Text(err.Error())
		res.DurationMS = time.Since(start).Milliseconds()
		return res
	}
	req.Header = reqHeaders.Clone()

	client := &http.Client{
		Timeout: DefaultMCPTimeout,
	}
	resp, err := client.Do(req)
	res.DurationMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = redact.Text(err.Error())
		var certErr *tls.CertificateVerificationError
		if errors.As(err, &certErr) {
			res.MatchedPattern = "tls_cert_error"
			res.Hint = "TLS certificate verification failed; verify server certificate chain or system trust store."
		} else if errors.Is(err, context.DeadlineExceeded) {
			res.MatchedPattern = "timeout"
			res.Hint = "MCP HTTP endpoint timed out."
		} else if strings.Contains(strings.ToLower(err.Error()), "no such host") {
			res.MatchedPattern = "dns_error"
			res.Hint = "DNS lookup failed for MCP host."
		}
		return res
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxMCPBodyBytes))
	res.StatusCode = resp.StatusCode
	res.ContentType = redact.Text(resp.Header.Get("Content-Type"))
	if wa := resp.Header.Get("WWW-Authenticate"); wa != "" {
		res.WWWAuthenticate = redactWWWAuthenticate(wa)
	}
	res.ResponseExcerpt = redact.Text(truncateBytes(body, MaxMCPBodyBytes))

	parseInitializeResult(body, res)

	combined := res.WWWAuthenticate + "\n" + res.ResponseExcerpt
	if diag := ClassifyStderr(0, "", combined); diag != nil {
		res.MatchedPattern = diag.MatchedPattern
		res.Hint = diag.Hint
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		res.OK = false
		if res.MatchedPattern == "" {
			res.MatchedPattern = "http_auth_error"
		}
		if res.Hint == "" {
			res.Hint = "MCP endpoint rejected authentication; check token/OAuth credentials and WWW-Authenticate header."
		}
		if res.Error == "" {
			res.Error = fmt.Sprintf("HTTP %d from MCP endpoint", resp.StatusCode)
		}
	} else if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		res.OK = true
	} else {
		res.OK = false
		if res.Error == "" {
			res.Error = fmt.Sprintf("HTTP %d from MCP endpoint", resp.StatusCode)
		}
	}

	if opts.ProbeOAuth {
		wellKnown := fmt.Sprintf("%s://%s/.well-known/oauth-authorization-server", u.Scheme, u.Host)
		oreq, oerr := http.NewRequestWithContext(ctx, http.MethodGet, wellKnown, nil)
		if oerr == nil {
			oresp, odoErr := client.Do(oreq)
			if odoErr == nil {
				obody, _ := io.ReadAll(io.LimitReader(oresp.Body, MaxMCPBodyBytes))
				_ = oresp.Body.Close()
				var meta map[string]any
				if json.Unmarshal(obody, &meta) == nil {
					if safe, ok := redact.Value(meta).(map[string]any); ok {
						res.OAuthMetadata = safe
					}
				} else if oresp.StatusCode >= 200 && oresp.StatusCode < 300 {
					res.OAuthMetadata = map[string]any{"status_code": oresp.StatusCode, "body": redact.Text(truncateBytes(obody, 1024))}
				}
			}
		}
	}

	res.Error = redact.Text(res.Error)
	res.Hint = redact.Text(res.Hint)
	return res
}

func redactWWWAuthenticate(val string) string {
	out := redact.Text(val)
	out = reWWWAuthSecret.ReplaceAllString(out, "${1}"+redact.Placeholder)
	return out
}

func parseInitializeResult(body []byte, res *MCPProbeResult) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return
	}
	// Support SSE "data: {...}" framing as well as raw JSON.
	if bytes.HasPrefix(trimmed, []byte("data:")) || bytes.Contains(trimmed, []byte("\ndata:")) {
		for _, line := range bytes.Split(trimmed, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if bytes.HasPrefix(line, []byte("data:")) {
				cand := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
				if len(cand) > 0 && cand[0] == '{' {
					trimmed = cand
					break
				}
			}
		}
	}
	var rpc struct {
		Result struct {
			ProtocolVersion string         `json:"protocolVersion"`
			ServerInfo      map[string]any `json:"serverInfo"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(trimmed, &rpc); err != nil {
		return
	}
	if rpc.Result.ProtocolVersion != "" {
		res.ProtocolVersion = redact.Text(rpc.Result.ProtocolVersion)
	}
	if len(rpc.Result.ServerInfo) > 0 {
		if safe, ok := redact.Value(rpc.Result.ServerInfo).(map[string]any); ok {
			res.ServerInfo = safe
		}
	}
	if rpc.Error != nil {
		res.OK = false
		res.Error = redact.Text(fmt.Sprintf("JSON-RPC error %d: %s", rpc.Error.Code, rpc.Error.Message))
	}
}

func isolatedProbeEnv(base []string) []string {
	skip := map[string]bool{
		"AGUARD_HOME":            true,
		"AGUARD_SESSION_ID":      true,
		"OPENAI_BASE_URL":        true,
		"ANTHROPIC_BASE_URL":     true,
		"GEMINI_API_BASE":        true,
		"GOOGLE_GEMINI_BASE_URL": true,
	}
	out := make([]string, 0, len(base))
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && skip[k] {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func splitCommandLine(s string) []string {
	var args []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	escaped := false
	tokenStarted := false

	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			tokenStarted = true
			continue
		}
		if c == '\\' && !inSingle {
			escaped = true
			tokenStarted = true
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			tokenStarted = true
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			tokenStarted = true
			continue
		}
		if (c == ' ' || c == '\t' || c == '\n') && !inSingle && !inDouble {
			if tokenStarted {
				args = append(args, cur.String())
				cur.Reset()
				tokenStarted = false
			}
			continue
		}
		cur.WriteByte(c)
		tokenStarted = true
	}
	if tokenStarted {
		args = append(args, cur.String())
	}
	return args
}

func truncateBytes(b []byte, limit int) string {
	if len(b) <= limit {
		return string(b)
	}
	return string(b[:limit])
}
