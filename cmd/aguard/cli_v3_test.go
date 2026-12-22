package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-guardrails/aguard/internal/pricing"
)

func TestCLIV3SetupMCPAndSignedPricing(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	userHome := filepath.Join(t.TempDir(), "user-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	t.Setenv("HOME", userHome)

	if code := runCLI([]string{"init"}); code != 0 {
		t.Fatalf("init exit = %d", code)
	}
	if code := runCLI([]string{"version"}); code != 0 {
		t.Fatalf("version exit = %d", code)
	}

	origWD, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 1. Setup claude-code (project scope) + idempotency + uninstall.
	if code := runCLI([]string{"setup", "claude-code", "--scope", "project", "--dry-run"}); code != 0 {
		t.Fatalf("setup claude-code dry-run exit = %d", code)
	}
	if code := runCLI([]string{"setup", "claude-code", "--scope", "project"}); code != 0 {
		t.Fatalf("setup claude-code exit = %d", code)
	}
	if code := runCLI([]string{"setup", "claude-code", "--scope", "project", "--uninstall"}); code != 0 {
		t.Fatalf("setup claude-code uninstall exit = %d", code)
	}

	// 2. Setup codex & cursor.
	if code := runCLI([]string{"setup", "codex", "--shell", "zsh"}); code != 0 {
		t.Fatalf("setup codex exit = %d", code)
	}
	if code := runCLI([]string{"setup", "cursor", "--with-task", "--port", "18181"}); code != 0 {
		t.Fatalf("setup cursor exit = %d", code)
	}

	// 3. MCP probe stdio mock emitting secret + Unrecognized client_id + exit 133.
	secret := "sk-ant-api03-CLIPROBESECRET9876543210"
	script := filepath.Join(t.TempDir(), "mcp133.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\necho 'Unrecognized client_id "+secret+"' >&2\nexit 133\n"), 0o755)
	if code := runCLI([]string{"mcp", "probe", "--stdio", script, "--json"}); code != 1 {
		t.Fatalf("mcp probe failing exit = %d, want 1", code)
	}
	// Verify redacted JSONL mcp_diagnostic event was written with ZERO occurrences of secret.
	logEntries, err := os.ReadDir(filepath.Join(home, "logs", "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	foundDiag := false
	for _, e := range logEntries {
		b, _ := os.ReadFile(filepath.Join(home, "logs", "sessions", e.Name()))
		if strings.Contains(string(b), secret) {
			t.Fatalf("SECRET LEAKED into %s!", e.Name())
		}
		if strings.Contains(string(b), `"event_type":"mcp_diagnostic"`) {
			foundDiag = true
		}
	}
	if !foundDiag {
		t.Fatal("expected mcp_diagnostic event in session JSONL logs")
	}

	// 4. Signed pricing update (--verify-sig) + doctor reflection.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := "cli-test-key"
	pubSpec := fmt.Sprintf("%s:%s", keyID, base64.StdEncoding.EncodeToString(pub))
	yamlData := []byte("schema_version: \"1\"\nversion: \"2026-12-22\"\neffective_date: \"2026-12-22\"\ncurrency: \"USD\"\nmodels:\n  gpt-4o:\n    provider: openai\n    input_per_1m: \"2.00\"\n    output_per_1m: \"8.00\"\n")
	ymlPath := filepath.Join(t.TempDir(), "pricing.yaml")
	_ = os.WriteFile(ymlPath, yamlData, 0o600)
	_ = os.WriteFile(ymlPath+".sig", pricing.SignPayload(keyID, priv, yamlData), 0o600)

	if code := runCLI([]string{"pricing", "update", "--file", ymlPath, "--verify-sig", "--pubkey", pubSpec}); code != 0 {
		t.Fatalf("signed pricing update exit = %d", code)
	}
	// HTTP URL downgrade rejected with exit 2.
	if code := runCLI([]string{"pricing", "update", "--url", "http://example.com/pricing.yaml", "--verify-sig"}); code != 2 {
		t.Fatalf("http pricing update exit = %d, want 2", code)
	}
	// Verify bad sig fails with exit 1 and keeps prior table intact.
	badYAML := append([]byte(nil), yamlData...)
	badYAML[0] = 'X'
	badPath := filepath.Join(t.TempDir(), "bad.yaml")
	_ = os.WriteFile(badPath, badYAML, 0o600)
	_ = os.WriteFile(badPath+".sig", pricing.SignPayload(keyID, priv, yamlData), 0o600)
	if code := runCLI([]string{"pricing", "update", "--file", badPath, "--verify-sig", "--pubkey", pubSpec}); code != 1 {
		t.Fatalf("tampered signed pricing update exit = %d, want 1", code)
	}
	installed, _ := os.ReadFile(filepath.Join(home, "pricing.yaml"))
	if string(installed) != string(yamlData) {
		t.Fatal("installed pricing.yaml overwritten by tampered update")
	}

	// Doctor output shows sig_verified and key_id.
	origStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	dCode := runCLI([]string{"doctor", "--json"})
	_ = w.Close()
	os.Stdout = origStdout
	if dCode != 0 {
		t.Fatalf("doctor exit = %d", dCode)
	}
	buf := make([]byte, 16384)
	n, _ := r.Read(buf)
	_ = r.Close()
	var doc map[string]any
	if err := json.Unmarshal(buf[:n], &doc); err != nil {
		t.Fatalf("doctor JSON invalid: %v (%s)", err, string(buf[:n]))
	}
	checks := doc["checks"].(map[string]any)
	pm := checks["pricing"].(map[string]any)
	if pm["sig_verified"] != true || pm["key_id"] != keyID {
		t.Fatalf("doctor pricing sig metadata missing: %+v", pm)
	}
	sm := checks["sqlite"].(map[string]any)
	if int(sm["schema_version"].(float64)) != 5 {
		t.Fatalf("doctor schema_version = %v, want 5", sm["schema_version"])
	}
}
