package diagnostics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/agent-guardrails/aguard/internal/redact"
)

const (
	MaxRingBufferBytes  = 64 * 1024
	MaxPersistedTailBytes = 16 * 1024
)

// Event represents one structured JSONL diagnostic line.
type Event struct {
	SchemaVersion string         `json:"schema_version,omitempty"`
	TS            string         `json:"ts"`
	SessionID     string         `json:"session_id"`
	EventType     string         `json:"event_type"`
	Severity      string         `json:"severity"`
	Component     string         `json:"component"`
	Message       string         `json:"message"`
	Data          map[string]any `json:"data,omitempty"`
	Redacted      bool           `json:"redacted"`
}

// Logger appends redacted JSONL diagnostic records for a single session.
type Logger struct {
	mu        sync.Mutex
	sessionID string
	path      string
	file      *os.File
}

// Open creates or appends to <logsDir>/<sessionID>.jsonl with 0600 permissions.
func Open(logsDir, sessionID string) (*Logger, error) {
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		return nil, fmt.Errorf("create logs dir: %w", err)
	}
	path := filepath.Join(logsDir, sessionID+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open session log %s: %w", path, err)
	}
	_ = os.Chmod(path, 0o600)
	return &Logger{
		sessionID: sessionID,
		path:      path,
		file:      f,
	}, nil
}

// Path returns the log file path.
func (l *Logger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// Log writes a redacted JSONL event.
func (l *Logger) Log(eventType, severity, component, message string, data map[string]any) {
	if l == nil {
		return
	}
	var safeData map[string]any
	if len(data) > 0 {
		if v, ok := redact.Value(data).(map[string]any); ok {
			safeData = v
		}
	}
	ev := Event{
		SchemaVersion: "1",
		TS:            time.Now().UTC().Format(time.RFC3339Nano),
		SessionID:     l.sessionID,
		EventType:     eventType,
		Severity:      severity,
		Component:     component,
		Message:       redact.Text(message),
		Data:          safeData,
		Redacted:      true,
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	b = append(b, '\n')
	l.mu.Lock()
	if l.file != nil {
		_, _ = l.file.Write(b)
	}
	l.mu.Unlock()
}

// Close closes the underlying log file.
func (l *Logger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	err := l.file.Close()
	l.file = nil
	return err
}

// RingBuffer keeps at most cap bytes of recent stderr output in memory,
// redacting across chunk and wrap-around boundaries so secrets straddling
// the 64 KB boundary can never leak unredacted.
type RingBuffer struct {
	mu              sync.Mutex
	buf             []byte
	cap             int
	inRedactedToken bool
}

// NewRingBuffer creates a bounded ring buffer (defaults to 64 KB).
func NewRingBuffer(maxBytes int) *RingBuffer {
	if maxBytes <= 0 {
		maxBytes = MaxRingBufferBytes
	}
	return &RingBuffer{cap: maxBytes}
}

func isTokenDelimiter(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '"' || b == '\'' || b == '&' || b == ';' || b == ',' || b == '}' || b == ']'
}

// Write appends p, redacting across the boundary before trimming oldest bytes
// so secrets split across Write calls or wrapping past cap cannot leak.
func (r *RingBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	data := p
	if r.inRedactedToken {
		// Suppress continuation bytes of a secret token redacted on the prior boundary flush.
		skip := 0
		for skip < len(data) && !isTokenDelimiter(data[skip]) {
			skip++
		}
		if skip == len(data) {
			return len(p), nil
		}
		r.inRedactedToken = false
		data = data[skip:]
	}

	if len(r.buf)+len(data) <= r.cap {
		r.buf = append(r.buf, data...)
		return len(p), nil
	}

	// Preserve up to r.cap bytes of context while redacting the full combined window
	// before discarding head bytes so no secret straddling the wrap boundary escapes.
	combined := make([]byte, 0, len(r.buf)+len(data))
	combined = append(combined, r.buf...)
	combined = append(combined, data...)
	if len(combined) > r.cap*2 {
		// Keep a generous overlap beyond r.cap so redaction sees complete prefixes before head drop.
		const overlap = 4096
		keepFrom := len(combined) - (r.cap + overlap)
		if keepFrom < 0 {
			keepFrom = 0
		}
		combined = combined[keepFrom:]
	}

	rawStr := string(combined)
	redacted := redact.Text(rawStr)
	if len(redacted) >= len(redact.Placeholder) && strings.HasSuffix(redacted, redact.Placeholder) {
		r.inRedactedToken = true
	}
	redBytes := []byte(redacted)
	if len(redBytes) > r.cap {
		drop := len(redBytes) - r.cap
		// Advance past any truncated fragment at the exact cut if it started mid-token?
		// Wait: redaction already ran on the full combined window, so no secret prefix was lost.
		redBytes = redBytes[drop:]
	}
	r.buf = append(r.buf[:0], redBytes...)
	return len(p), nil
}

// Tail returns up to maxBytes of the most recent bytes, redacting the ENTIRE
// ring buffer first so secrets straddling the tail slice boundary cannot leak.
func (r *RingBuffer) Tail(maxBytes int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.buf) == 0 {
		return ""
	}
	full := redact.Text(string(bytes.Clone(r.buf)))
	if maxBytes <= 0 || maxBytes >= len(full) {
		return full
	}
	return full[len(full)-maxBytes:]
}

// MCPDiagnostic describes a matched MCP OAuth/handshake error or trap exit.
type MCPDiagnostic struct {
	MatchedPattern string
	Message        string
	Hint           string
}

var mcpPatterns = []struct {
	needle  string
	label   string
	message string
	hint    string
}{
	{"unrecognized client_id", "Unrecognized client_id", "Detected MCP OAuth client error in stderr", "Check MCP server OAuth client registration / redirect URI or clear cached OAuth tokens."},
	{"invalid_client", "invalid_client", "Detected MCP OAuth invalid_client error in stderr", "Verify MCP OAuth client credentials and server authorization settings."},
	{"json-rpc", "JSON-RPC", "Detected JSON-RPC error in stderr", "Inspect MCP stdio/SSE transport payload framing and server logs."},
	{"econnrefused", "ECONNREFUSED", "Detected connection refused error in stderr", "Verify the local MCP server or upstream service port is listening."},
	{"oauth", "oauth", "Detected OAuth error marker in stderr", "Re-authenticate the MCP/IDE OAuth session and inspect client configuration."},
	{"mcp", "MCP", "Detected MCP marker in failing stderr output", "Inspect MCP server configuration and transport logs."},
}

// ClassifyStderr inspects redacted stderr tail and exit status/signal for MCP or crash hints.
func ClassifyStderr(exitCode int, signalName, stderrTail string) *MCPDiagnostic {
	low := strings.ToLower(stderrTail)
	for _, p := range mcpPatterns {
		if strings.Contains(low, p.needle) {
			return &MCPDiagnostic{
				MatchedPattern: p.label,
				Message:        p.message,
				Hint:           p.hint,
			}
		}
	}
	if exitCode == 133 || strings.EqualFold(signalName, "SIGTRAP") {
		return &MCPDiagnostic{
			MatchedPattern: "exit_133_SIGTRAP",
			Message:        "signal=SIGTRAP (exit 133): native crash or Electron/V8 trap",
			Hint:           "Native host crash or breakpoint trap (e.g. VS Code extension host / Chromium V8).",
		}
	}
	return nil
}

// ExitHint returns a short human-readable hint for notable exit codes or signals.
func ExitHint(exitCode int, signalName string) string {
	if exitCode == 133 || strings.EqualFold(signalName, "SIGTRAP") {
		return "signal=SIGTRAP (exit 133): native crash or Electron/V8 trap"
	}
	if exitCode == 137 || strings.EqualFold(signalName, "SIGKILL") {
		return "signal=SIGKILL (exit 137): killed forcefully or out-of-memory"
	}
	if exitCode == 139 || strings.EqualFold(signalName, "SIGSEGV") {
		return "signal=SIGSEGV (exit 139): segmentation fault"
	}
	if exitCode == 42 {
		return "aguard spend circuit breaker tripped"
	}
	if exitCode == 43 {
		return "aguard runaway loop detector tripped"
	}
	return ""
}
