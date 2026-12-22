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

	"github.com/agent-guardrails/aguard/internal/policy"
)

func TestCLIV5PolicyRoutingAndPowerShellSetup(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	userHome := filepath.Join(t.TempDir(), "user-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	t.Setenv("HOME", userHome)
	t.Setenv("PROFILE", filepath.Join(userHome, "Documents", "PowerShell", "Microsoft.PowerShell_profile.ps1"))

	if code := runCLI([]string{"init"}); code != 0 {
		t.Fatalf("init exit = %d", code)
	}

	origWD, _ := os.Getwd()
	if err := os.Chdir(repo); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	// 1. Export bundle -> sign -> verify -> apply --scope repo.
	bundlePath := filepath.Join(repo, ".aguard-bundle.yaml")
	if code := runCLI([]string{"policy", "export", "-o", bundlePath, "--include-routing", "--repo", repo, "--bundle-id", "acme-v5"}); code != 0 {
		t.Fatalf("policy export exit = %d", code)
	}
	raw, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := "org-v5-key"
	pubSpec := fmt.Sprintf("%s:%s", keyID, base64.StdEncoding.EncodeToString(pub))
	sigPath := bundlePath + ".sig"
	if err := os.WriteFile(sigPath, policy.SignBundle(keyID, priv, raw), 0o600); err != nil {
		t.Fatal(err)
	}

	if code := runCLI([]string{"policy", "verify", "-f", bundlePath, "--sig-file", sigPath, "--pubkey", pubSpec, "--json"}); code != 0 {
		t.Fatalf("policy verify exit = %d", code)
	}
	// Tampered bundle fails verify with exit 1.
	badBundle := filepath.Join(t.TempDir(), "tampered.yaml")
	tampered := append([]byte(nil), raw...)
	tampered[len(tampered)-2] ^= 0x01
	_ = os.WriteFile(badBundle, tampered, 0o600)
	_ = os.WriteFile(badBundle+".sig", policy.SignBundle(keyID, priv, raw), 0o600)
	if code := runCLI([]string{"policy", "apply", "-f", badBundle, "--scope", "repo", "--repo", repo, "--verify-sig", "--pubkey", pubSpec}); code != 1 {
		t.Fatalf("tampered policy apply exit = %d, want 1", code)
	}

	// Secret injection rejected with exit 2.
	secretBundle := filepath.Join(t.TempDir(), "secret.yaml")
	_ = os.WriteFile(secretBundle, []byte("bundle_id: bad\nversion: '1'\ndescription: sk-ant-api03-LEAKEDSECRET123456\n"), 0o600)
	if code := runCLI([]string{"policy", "apply", "-f", secretBundle, "--scope", "repo", "--repo", repo}); code != 2 {
		t.Fatalf("secret policy apply exit = %d, want 2", code)
	}
	// Weakening flags rejected with exit 2.
	for _, snippet := range []string{
		"bundle_id: b\nversion: '1'\nrecord_prompts: true\n",
		"bundle_id: b\nversion: '1'\nloop_detect: false\n",
		"bundle_id: b\nversion: '1'\nhost: 0.0.0.0\n",
	} {
		p := filepath.Join(t.TempDir(), "unsafe.yaml")
		_ = os.WriteFile(p, []byte(snippet), 0o600)
		if code := runCLI([]string{"policy", "apply", "-f", p, "--scope", "repo", "--repo", repo}); code != 2 {
			t.Fatalf("unsafe bundle exit = %d, want 2 (%q)", code, snippet)
		}
	}

	// Valid signed bundle with oversized max_session_usd applies cleanly (clamped) & records provenance.
	clampedBundle := filepath.Join(t.TempDir(), "clamped.yaml")
	clampedBytes := []byte("bundle_id: acme-clamped\nversion: '1.2.0'\ncaps:\n  max_session_usd: '500.00'\n  max_prompt_usd: '1.25'\n")
	_ = os.WriteFile(clampedBundle, clampedBytes, 0o600)
	_ = os.WriteFile(clampedBundle+".sig", policy.SignBundle(keyID, priv, clampedBytes), 0o600)
	if code := runCLI([]string{"policy", "apply", "-f", clampedBundle, "--scope", "repo", "--repo", repo, "--verify-sig", "--pubkey", pubSpec}); code != 0 {
		t.Fatalf("valid policy apply exit = %d", code)
	}

	origStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	showCode := runCLI([]string{"policy", "show", "--repo", repo, "--json"})
	_ = w.Close()
	os.Stdout = origStdout
	if showCode != 0 {
		t.Fatalf("policy show exit = %d", showCode)
	}
	buf := make([]byte, 16384)
	n, _ := r.Read(buf)
	_ = r.Close()
	var shown map[string]any
	if err := json.Unmarshal(buf[:n], &shown); err != nil {
		t.Fatalf("policy show JSON invalid: %v (%s)", err, string(buf[:n]))
	}
	bundles := shown["bundles"].([]any)
	if len(bundles) != 1 {
		t.Fatalf("expected 1 applied bundle provenance record, got %v", bundles)
	}

	// Cross-provider routing rule in global config must fail openRuntime with exit 2.
	badCfg := "routing:\n  enabled: true\n  rules:\n    - scope: session\n      at_ratio: 0.8\n      provider: anthropic\n      from: claude-opus-4-6\n      to: gpt-4o-mini\n"
	_ = os.WriteFile(filepath.Join(home, "config.yaml"), []byte(badCfg), 0o600)
	if code := runCLI([]string{"spend", "--today"}); code != 2 {
		t.Fatalf("cross-provider routing config exit = %d, want 2", code)
	}

	// 2. PowerShell codex setup snippet.
	if code := runCLI([]string{"setup", "codex", "--shell", "powershell"}); code != 0 {
		t.Fatalf("setup codex powershell exit = %d", code)
	}
	psProf, err := os.ReadFile(os.Getenv("PROFILE"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(psProf), "function codex-safe") || !strings.Contains(string(psProf), "codex @args") {
		t.Fatalf("PowerShell profile snippet missing expected content: %s", string(psProf))
	}
}
