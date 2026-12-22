package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupClaudeCodeIdempotentAndUninstall(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(claudeDir, "settings.json")
	orig := `{
  "theme": "dark",
  "customNested": {"keep": true},
  "hooks": {
    "UserPromptSubmit": [
      {
        "matcher": "foo",
        "hooks": [{"type": "command", "command": "echo existing"}]
      }
    ]
  }
}
`
	if err := os.WriteFile(settingsPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry-run must make zero writes.
	dr, err := SetupClaudeCode(Options{Scope: "user", HomeDir: home, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if dr.Action != "installed" || !strings.Contains(dr.Diff, PreTurnCommand) {
		t.Fatalf("unexpected dry-run result: %+v", dr)
	}
	if _, err := os.Stat(settingsPath + BackupSuffix); !os.IsNotExist(err) {
		t.Fatal("dry-run must not create backup")
	}

	// First install writes backup (0600) and preserves unknown keys.
	r1, err := SetupClaudeCode(Options{Scope: "user", HomeDir: home})
	if err != nil || r1.Action != "installed" {
		t.Fatalf("install failed: %+v err=%v", r1, err)
	}
	bakInfo, err := os.Stat(settingsPath + BackupSuffix)
	if err != nil || bakInfo.Mode().Perm() != 0o600 {
		t.Fatalf("backup missing or bad perms: %v", err)
	}
	bakBytes, _ := os.ReadFile(settingsPath + BackupSuffix)
	if string(bakBytes) != orig {
		t.Fatal("backup contents do not match original")
	}

	// Second install is idempotent.
	r2, err := SetupClaudeCode(Options{Scope: "user", HomeDir: home})
	if err != nil || r2.Action != "already_installed" {
		t.Fatalf("expected already_installed, got %+v err=%v", r2, err)
	}
	after, _ := os.ReadFile(settingsPath)
	if strings.Count(string(after), PreTurnCommand) != 1 {
		t.Fatalf("expected single hook entry, got:\n%s", after)
	}
	var parsed map[string]any
	if err := json.Unmarshal(after, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["theme"] != "dark" {
		t.Fatal("lost unknown top-level key")
	}

	// Uninstall removes only aguard's entry, keeping existing hook and unknown keys.
	ru, err := SetupClaudeCode(Options{Scope: "user", HomeDir: home, Uninstall: true})
	if err != nil || ru.Action != "uninstalled" {
		t.Fatalf("uninstall failed: %+v err=%v", ru, err)
	}
	final, _ := os.ReadFile(settingsPath)
	if strings.Contains(string(final), PreTurnCommand) || !strings.Contains(string(final), "echo existing") || !strings.Contains(string(final), `"theme": "dark"`) {
		t.Fatalf("unexpected post-uninstall settings.json:\n%s", final)
	}
}

func TestSetupCodexFencedBlockAndRollback(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	orig := "export PATH=/usr/local/bin:$PATH\nexport CODEX_API_KEY=do-not-touch\n"
	if err := os.WriteFile(rcPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry-run does not touch disk.
	dr, err := SetupCodex(Options{Shell: "zsh", HomeDir: home, DryRun: true})
	if err != nil || dr.Action != "installed" {
		t.Fatalf("dry-run failed: %+v err=%v", dr, err)
	}
	cur, _ := os.ReadFile(rcPath)
	if string(cur) != orig {
		t.Fatal("dry-run modified .zshrc")
	}

	// Install + idempotency.
	r1, err := SetupCodex(Options{Shell: "zsh", HomeDir: home, MaxSessionUSD: "5.00", MaxDayUSD: "20.00"})
	if err != nil || r1.Action != "installed" {
		t.Fatalf("install failed: %+v err=%v", r1, err)
	}
	r2, err := SetupCodex(Options{Shell: "zsh", HomeDir: home, MaxSessionUSD: "5.00", MaxDayUSD: "20.00"})
	if err != nil || r2.Action != "already_installed" {
		t.Fatalf("expected already_installed, got %+v err=%v", r2, err)
	}
	installed, _ := os.ReadFile(rcPath)
	if !strings.Contains(string(installed), "CODEX_API_KEY=do-not-touch") || strings.Count(string(installed), codexFenceStart) != 1 {
		t.Fatalf("unexpected .zshrc:\n%s", installed)
	}

	// Uninstall restores original byte-for-byte.
	ru, err := SetupCodex(Options{Shell: "zsh", HomeDir: home, Uninstall: true})
	if err != nil || ru.Action != "uninstalled" {
		t.Fatalf("uninstall failed: %+v err=%v", ru, err)
	}
	restored, _ := os.ReadFile(rcPath)
	if string(restored) != orig {
		t.Fatalf("expected exact restoration:\ngot:  %q\nwant: %q", string(restored), orig)
	}

	// Injection guard on USD cap.
	if _, err := SetupCodex(Options{Shell: "zsh", HomeDir: home, MaxSessionUSD: "5; rm -rf /"}); err == nil {
		t.Fatal("expected shell injection string to be rejected")
	}
}

func TestSetupCursorWithTask(t *testing.T) {
	repo := t.TempDir()
	// Plain print without --with-task makes zero disk writes.
	rp, err := SetupCursor(Options{Port: 19090, RepoRoot: repo})
	if err != nil || rp.Action != "printed" || !strings.Contains(strings.Join(rp.Notes, "\n"), "http://127.0.0.1:19090/openai/v1") {
		t.Fatalf("unexpected cursor print: %+v err=%v", rp, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".vscode", "tasks.json")); !os.IsNotExist(err) {
		t.Fatal("expected no tasks.json without --with-task")
	}

	r1, err := SetupCursor(Options{Port: 18080, RepoRoot: repo, WithTask: true})
	if err != nil || r1.Action != "installed" {
		t.Fatalf("install task failed: %+v err=%v", r1, err)
	}
	r2, err := SetupCursor(Options{Port: 18080, RepoRoot: repo, WithTask: true})
	if err != nil || r2.Action != "already_installed" {
		t.Fatalf("expected already_installed, got %+v err=%v", r2, err)
	}
	ru, err := SetupCursor(Options{Port: 18080, RepoRoot: repo, WithTask: true, Uninstall: true})
	if err != nil || ru.Action != "uninstalled" {
		t.Fatalf("uninstall task failed: %+v err=%v", ru, err)
	}
	after, _ := os.ReadFile(filepath.Join(repo, ".vscode", "tasks.json"))
	if strings.Contains(string(after), cursorTaskLabel) {
		t.Fatalf("task not removed:\n%s", after)
	}
}

func TestSetupDryRunRedactsSecrets(t *testing.T) {
	home := t.TempDir()
	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	secret := "sk-ant-api03-localRegressionSecretToken1234567890"
	settingsPath := filepath.Join(claudeDir, "settings.json")
	orig := "{\n  \"env\": {\n    \"ANTHROPIC_AUTH_TOKEN\": \"" + secret + "\"\n  }\n}\n"
	if err := os.WriteFile(settingsPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}

	dr, err := SetupClaudeCode(Options{Scope: "user", HomeDir: home, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(dr.Diff, secret) {
		t.Fatalf("dry-run diff leaked raw secret:\n%s", dr.Diff)
	}
	if !strings.Contains(dr.Diff, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in dry-run diff:\n%s", dr.Diff)
	}

	// Real install must preserve the secret intact on disk while still redacting res.Diff.
	r1, err := SetupClaudeCode(Options{Scope: "user", HomeDir: home})
	if err != nil || r1.Action != "installed" {
		t.Fatalf("install failed: %+v err=%v", r1, err)
	}
	if strings.Contains(r1.Diff, secret) {
		t.Fatalf("install result diff leaked raw secret:\n%s", r1.Diff)
	}
	onDisk, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), secret) {
		t.Fatal("install corrupted original ANTHROPIC_AUTH_TOKEN on disk")
	}

	// Uninstall dry-run on codex must also redact secrets in shell rc preview.
	rcPath := filepath.Join(home, ".zshrc")
	rcSecret := "sk-proj-localShellSecretValue0987654321abcdefgh"
	rcOrig := "export OPENAI_API_KEY=" + rcSecret + "\n"
	if err := os.WriteFile(rcPath, []byte(rcOrig), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SetupCodex(Options{Shell: "zsh", HomeDir: home}); err != nil {
		t.Fatal(err)
	}
	ru, err := SetupCodex(Options{Shell: "zsh", HomeDir: home, Uninstall: true, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ru.Diff, rcSecret) {
		t.Fatalf("codex uninstall dry-run leaked raw secret:\n%s", ru.Diff)
	}
}
