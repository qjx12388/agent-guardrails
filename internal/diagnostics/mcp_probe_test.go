package diagnostics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProbeMCPStdioAndRedaction(t *testing.T) {
	secret := "sk-ant-api03-TESTSECRET1234567890abcdef"
	// Mock stdio MCP script printing Unrecognized client_id + secret and exiting 133.
	script := filepath.Join(t.TempDir(), "mock-mcp-fail.sh")
	body := "#!/bin/sh\necho 'Error: Unrecognized client_id token " + secret + "' >&2\nexit 133\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	res := ProbeMCP(context.Background(), MCPProbeOptions{Stdio: script, Timeout: 5 * time.Second})
	if res.OK {
		t.Fatalf("expected failing probe, got %+v", res)
	}
	if res.ExitCode != 133 {
		t.Fatalf("ExitCode = %d, want 133", res.ExitCode)
	}
	if !strings.Contains(res.StderrTail, "Unrecognized client_id") || strings.Contains(res.StderrTail, secret) {
		t.Fatalf("stderr redaction/marker failed: %q", res.StderrTail)
	}
	if res.MatchedPattern == "" || res.Hint == "" || !res.Redacted {
		t.Fatalf("expected matched pattern and hint, got %+v", res)
	}

	// Mock valid stdio MCP server responding to initialize.
	okScript := filepath.Join(t.TempDir(), "mock-mcp-ok.sh")
	okBody := "#!/bin/sh\nread line\necho '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"protocolVersion\":\"2024-11-05\",\"serverInfo\":{\"name\":\"demo\",\"version\":\"1.0\"}}}'\n"
	if err := os.WriteFile(okScript, []byte(okBody), 0o755); err != nil {
		t.Fatal(err)
	}
	okRes := ProbeMCP(context.Background(), MCPProbeOptions{Stdio: okScript, Timeout: 5 * time.Second})
	if !okRes.OK || okRes.ProtocolVersion != "2024-11-05" {
		t.Fatalf("expected ok stdio probe, got %+v", okRes)
	}

	// Hanging stdio script must be killed within timeout.
	hangScript := filepath.Join(t.TempDir(), "mock-mcp-hang.sh")
	_ = os.WriteFile(hangScript, []byte("#!/bin/sh\nsleep 30\n"), 0o755)
	start := time.Now()
	hRes := ProbeMCP(context.Background(), MCPProbeOptions{Stdio: hangScript, Timeout: 300 * time.Millisecond})
	if hRes.OK || time.Since(start) > 3*time.Second {
		t.Fatalf("expected hanging stdio probe to terminate promptly, elapsed=%v res=%+v", time.Since(start), hRes)
	}
}

func TestProbeMCPHTTPAndRedaction(t *testing.T) {
	secret := "sk-ant-api03-HTTPSECRET1234567890abcdef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authfail":
			w.Header().Set("WWW-Authenticate", `Bearer realm="mcp", error="invalid_token", token="secretBearerXYZ"`)
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client","detail":"` + secret + `"}`))
		case "/mcp":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","serverInfo":{"name":"http-mcp"}}}`))
		case "/.well-known/oauth-authorization-server":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"issuer":"https://auth.example.com","token_endpoint":"https://auth.example.com/token"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	res := ProbeMCP(context.Background(), MCPProbeOptions{
		URL:        srv.URL + "/authfail?api_key=" + secret,
		Headers:    []string{"Authorization: Bearer " + secret},
		ProbeOAuth: true,
		Timeout:    5 * time.Second,
	})
	if res.OK || res.StatusCode != 401 {
		t.Fatalf("expected 401 failure, got %+v", res)
	}
	if strings.Contains(res.Target, secret) || strings.Contains(res.ResponseExcerpt, secret) ||
		strings.Contains(res.RequestHeaders["Authorization"], secret) || strings.Contains(res.WWWAuthenticate, "secretBearerXYZ") {
		t.Fatalf("secret leaked in HTTP probe result: %+v", res)
	}
	if !strings.Contains(res.WWWAuthenticate, "invalid_token") {
		t.Fatalf("expected error=invalid_token preserved in WWW-Authenticate: %q", res.WWWAuthenticate)
	}
	if res.OAuthMetadata["issuer"] != "https://auth.example.com" {
		t.Fatalf("expected oauth metadata, got %+v", res.OAuthMetadata)
	}

	okRes := ProbeMCP(context.Background(), MCPProbeOptions{URL: srv.URL + "/mcp"})
	if !okRes.OK || okRes.ProtocolVersion != "2024-11-05" {
		t.Fatalf("expected ok HTTP probe, got %+v", okRes)
	}
}
