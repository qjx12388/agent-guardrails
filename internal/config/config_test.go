package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/agent-guardrails/aguard/internal/pricing"
)

func TestValidateLoopback(t *testing.T) {
	for _, okHost := range []string{"127.0.0.1", "::1", "localhost", ""} {
		if err := ValidateLoopback(okHost); err != nil {
			t.Errorf("expected %q allowed, got %v", okHost, err)
		}
	}
	for _, badHost := range []string{"0.0.0.0", "::", "192.168.1.10", "example.com"} {
		if err := ValidateLoopback(badHost); err == nil {
			t.Errorf("expected %q rejected", badHost)
		}
	}
}

func TestEnsureHomePermsAndNonWideningClamp(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGUARD_HOME", home)

	if err := EnsureHome(home); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(home)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatalf("home perm = %o, want 0700", info.Mode().Perm())
	}

	globalYAML := []byte("max_prompt_usd: \"1.50\"\nmax_session_usd: \"10.00\"\nmax_day_usd: \"25.00\"\n")
	if err := WriteAtomic(filepath.Join(home, "config.yaml"), globalYAML, 0o600); err != nil {
		t.Fatal(err)
	}

	// Repo attempts to widen max_session_usd to 500, disable loop_detect, enable record_prompts,
	// override host, AND tighten max_prompt_usd to 0.75.
	repoYAML := []byte(`
max_prompt_usd: "0.75"
max_session_usd: "500"
loop_detect: false
record_prompts: true
redact_args: false
host: "0.0.0.0"
exclude:
  - "vendor"
`)
	if err := os.WriteFile(filepath.Join(repo, ".aguard.yaml"), repoYAML, 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, warnings, err := Load(repo)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.MaxSessionND != 10*pricing.NanoPerUSD {
		t.Fatalf("max_session_nd = %d, want clamped $10", cfg.MaxSessionND)
	}
	if cfg.MaxPromptND != 750_000_000 {
		t.Fatalf("max_prompt_nd = %d, want tightened $0.75", cfg.MaxPromptND)
	}
	if !BoolOr(cfg.LoopDetect, true) || BoolOr(cfg.RecordPrompts, false) || !BoolOr(cfg.RedactArgs, true) || cfg.Host != "127.0.0.1" {
		t.Fatalf("security settings weakened by repo config: %+v", cfg)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "config_cap_clamped") {
		t.Fatalf("expected config_cap_clamped warning, got: %v", warnings)
	}
}
