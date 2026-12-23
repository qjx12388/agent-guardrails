package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectAllElevenHarnesses(t *testing.T) {
	home := t.TempDir()
	apps := t.TempDir()
	repo := t.TempDir()

	// Seed installed signals across all 11 harnesses.
	mustMkdir := func(p string) {
		t.Helper()
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite := func(p, body string) {
		t.Helper()
		mustMkdir(filepath.Dir(p))
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite(filepath.Join(home, ".claude", "settings.json"), `{"apiKey":"sk-ant-test-secret-1234567890"}`)
	mustWrite(filepath.Join(home, ".codex", "config.toml"), `model = "gpt-5"`)
	mustMkdir(filepath.Join(apps, "Cursor.app"))
	mustWrite(filepath.Join(home, ".opencode", "bin", "opencode"), "#!/bin/sh\n")
	mustWrite(filepath.Join(home, ".kimi-code", "bin", "kimi"), "#!/bin/sh\n")
	mustWrite(filepath.Join(home, ".gemini", "settings.json"), `{}`)
	mustWrite(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), `{}`)
	mustMkdir(filepath.Join(apps, "Windsurf.app"))
	mustWrite(filepath.Join(home, ".aider.conf.yml"), "model: sonnet\n")
	mustMkdir(filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-3.0.0"))
	mustWrite(filepath.Join(home, ".config", "goose", "config.yaml"), "provider: anthropic\n")

	mockLookPath := func(bin string) (string, error) {
		return "", exec.ErrNotFound
	}
	mockVer := func(bin string, _ ...string) string { return "1.2.3" }

	rep, err := Detect(DetectOptions{
		HomeDir:    home,
		RepoRoot:   repo,
		GOOS:       "darwin",
		AppsDir:    apps,
		Shell:      "zsh",
		ProxyPort:  18080,
		LookPath:   mockLookPath,
		RunVersion: mockVer,
	})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if rep.SchemaVersion != "1" {
		t.Fatalf("schema_version = %q, want 1", rep.SchemaVersion)
	}
	if len(rep.Harnesses) != 11 {
		t.Fatalf("got %d harnesses, want 11", len(rep.Harnesses))
	}
	if rep.DetectedCount != 11 {
		t.Fatalf("detected_count = %d, want 11 (%+v)", rep.DetectedCount, rep.Harnesses)
	}
	if rep.ConfiguredCount != 0 {
		t.Fatalf("configured_count = %d, want 0", rep.ConfiguredCount)
	}
}

func TestConfigureDryRunRedactsSecretsAndRoundTrips(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	secretClaude := "sk-ant-api03-SUPERSECRET1234567890abcdef"
	secretRC := "sk-proj-ANOTHERSECRET9876543210abcdef"

	claudePath := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o700); err != nil {
		t.Fatal(err)
	}
	origClaude := "{\n  \"env\": {\n    \"ANTHROPIC_API_KEY\": \"" + secretClaude + "\"\n  }\n}\n"
	if err := os.WriteFile(claudePath, []byte(origClaude), 0o600); err != nil {
		t.Fatal(err)
	}

	rcPath := filepath.Join(home, ".zshrc")
	origRC := "export OPENAI_API_KEY=\"" + secretRC + "\"\n"
	if err := os.WriteFile(rcPath, []byte(origRC), 0o600); err != nil {
		t.Fatal(err)
	}

	agyBin := filepath.Join(home, ".local", "bin", "agy")
	if err := os.MkdirAll(filepath.Dir(agyBin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agyBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	opencodeBin := filepath.Join(home, ".opencode", "bin", "opencode")
	if err := os.MkdirAll(filepath.Dir(opencodeBin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opencodeBin, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	appsDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(appsDir, "Cursor.app"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Dry-run must NOT mutate files and must redact secrets from every Diff.
	dryRep, err := Configure(ConfigureOptions{
		IDs:      []string{"claude-code", "opencode", "cursor", "antigravity-cli"},
		DryRun:   true,
		Shell:    "zsh",
		HomeDir:  home,
		RepoRoot: repo,
		Port:     18080,
	})
	if err != nil {
		t.Fatalf("dry-run Configure: %v", err)
	}
	for _, r := range dryRep.Results {
		if strings.Contains(r.Diff, secretClaude) || strings.Contains(r.Diff, secretRC) {
			t.Fatalf("dry-run leaked secret for %s: %s", r.Tool, r.Diff)
		}
	}
	afterDryRC, _ := os.ReadFile(rcPath)
	if string(afterDryRC) != origRC {
		t.Fatalf("dry-run mutated %s", rcPath)
	}

	// Apply configuration.
	if _, err := Configure(ConfigureOptions{
		IDs:      []string{"claude-code", "opencode", "cursor", "antigravity-cli"},
		Shell:    "zsh",
		HomeDir:  home,
		RepoRoot: repo,
		Port:     18080,
	}); err != nil {
		t.Fatalf("apply Configure: %v", err)
	}

	// Backups must exist with 0600 perms.
	if st, err := os.Stat(rcPath + ".aguard.bak"); err != nil {
		t.Fatalf("missing backup %s.aguard.bak: %v", rcPath, err)
	} else if st.Mode().Perm() != 0o600 {
		t.Fatalf("backup perm = %o, want 600", st.Mode().Perm())
	}

	// Detect must now report all 4 configured.
	det, err := Detect(DetectOptions{
		HomeDir:    home,
		RepoRoot:   repo,
		GOOS:       "darwin",
		AppsDir:    appsDir,
		Shell:      "zsh",
		LookPath:   func(string) (string, error) { return "", exec.ErrNotFound },
		RunVersion: func(string, ...string) string { return "" },
	})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]HarnessInfo{}
	for _, h := range det.Harnesses {
		byID[h.ID] = h
	}
	for _, id := range []string{"claude-code", "opencode", "cursor", "antigravity-cli"} {
		if byID[id].Status != StatusConfigured {
			t.Fatalf("%s status = %q, want %q", id, byID[id].Status, StatusConfigured)
		}
	}

	// Uninstall must restore ~/.zshrc byte-identically and clear configured status.
	if _, err := Configure(ConfigureOptions{
		IDs:       []string{"claude-code", "opencode", "cursor", "antigravity-cli"},
		Uninstall: true,
		Shell:     "zsh",
		HomeDir:   home,
		RepoRoot:  repo,
		Port:      18080,
	}); err != nil {
		t.Fatalf("uninstall Configure: %v", err)
	}
	afterUninstallRC, _ := os.ReadFile(rcPath)
	if string(afterUninstallRC) != origRC {
		t.Fatalf("zshrc after uninstall = %q, want %q", string(afterUninstallRC), origRC)
	}
	det2, _ := Detect(DetectOptions{
		HomeDir:    home,
		RepoRoot:   repo,
		GOOS:       "darwin",
		AppsDir:    appsDir,
		Shell:      "zsh",
		LookPath:   func(string) (string, error) { return "", exec.ErrNotFound },
		RunVersion: func(string, ...string) string { return "" },
	})
	for _, h := range det2.Harnesses {
		if h.Status == StatusConfigured {
			t.Fatalf("%s remained configured after uninstall", h.ID)
		}
	}
}

func TestConfigureInvalidIDIsAtomic(t *testing.T) {
	home := t.TempDir()
	rcPath := filepath.Join(home, ".zshrc")
	orig := "export FOO=bar\n"
	if err := os.WriteFile(rcPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Configure(ConfigureOptions{
		IDs:     []string{"antigravity-cli", "nonexistent-harness"},
		Shell:   "zsh",
		HomeDir: home,
		Port:    18080,
	})
	if err == nil {
		t.Fatal("expected error for unknown harness ID, got nil")
	}
	got, _ := os.ReadFile(rcPath)
	if string(got) != orig {
		t.Fatalf("zshrc mutated despite invalid ID: got %q, want %q", string(got), orig)
	}
	if _, statErr := os.Stat(rcPath + ".aguard.bak"); statErr == nil {
		t.Fatalf("backup file should not be created when validation fails")
	}
}
