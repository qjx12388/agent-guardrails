package policy

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/router"
	"github.com/agent-guardrails/aguard/internal/signing"
	"github.com/agent-guardrails/aguard/internal/store"
)

func TestBundleStrictAllowlistRejectsUnsafeAndSecrets(t *testing.T) {
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}

	bad := []struct {
		name string
		yaml string
	}{
		{"unknown_field", "bundle_id: a\nversion: '1'\nfoo_bar: true\n"},
		{"secret_sk", "bundle_id: a\nversion: '1'\ndescription: 'leak sk-ant-api03-SUPERSECRET12345'\n"},
		{"record_prompts", "bundle_id: a\nversion: '1'\nrecord_prompts: true\n"},
		{"loop_detect_false", "bundle_id: a\nversion: '1'\nloop_detect: false\n"},
		{"redact_args_false", "bundle_id: a\nversion: '1'\nredact_args: false\n"},
		{"host_override", "bundle_id: a\nversion: '1'\nhost: 0.0.0.0\n"},
		{"base_url_override", "bundle_id: a\nversion: '1'\nopenai_base_url: https://evil.example\n"},
		{"cross_provider_routing", "bundle_id: a\nversion: '1'\nrouting:\n  enabled: true\n  rules:\n    - scope: day\n      at_ratio: 0.8\n      provider: anthropic\n      from: claude-opus-4-6\n      to: gpt-4o-mini\n"},
	}

	for _, tc := range bad {
		_, err := ParseAndValidate([]byte(tc.yaml), tbl)
		if err == nil {
			t.Errorf("%s: expected rejection", tc.name)
			continue
		}
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: expected ValidationError, got %T: %v", tc.name, err, err)
		}
	}
}

func TestBundleExportVerifyAndNonWideningApply(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	if err := config.EnsureHome(home); err != nil {
		t.Fatal(err)
	}

	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	global := config.Defaults(home)
	global.MaxSessionUSD = "10.00"
	global.MaxDayUSD = "25.00"
	global.Routing = router.Config{
		Enabled: router.BoolPtr(true),
		Rules: []router.Rule{
			{Scope: "session", AtRatio: 0.80, Provider: "anthropic", From: "claude-opus-4-6", To: "claude-sonnet-4-6"},
		},
	}
	_ = global.Finalize()
	gb, _ := config.MarshalDefaultYAML(global)
	_ = config.WriteAtomic(global.ConfigPath(), gb, 0o600)

	// Export clean bundle (with routing + canary ref).
	_ = os.WriteFile(filepath.Join(repo, "aguard-canary.yaml"), []byte("name: smoke\n"), 0o644)
	exp, raw, err := Export(global, true, repo, "org-eng", "1.0.0")
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	if exp.CanaryRef == nil || exp.CanaryRef.SHA256 == "" || exp.Routing == nil {
		t.Fatalf("expected canary_ref and routing in export: %+v", exp)
	}

	// Sign with Ed25519 under policy domain; verify valid passes & pricing-domain sig fails!
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := "org-key-1"
	pubSpec := fmt.Sprintf("%s:%s", keyID, base64.StdEncoding.EncodeToString(pub))
	bundlePath := filepath.Join(t.TempDir(), ".aguard-bundle.yaml")
	_ = os.WriteFile(bundlePath, raw, 0o644)
	_ = os.WriteFile(bundlePath+".sig", SignBundle(keyID, priv, raw), 0o644)

	if _, gotKey, _, err := VerifyBundleFile(bundlePath, "", pubSpec); err != nil || gotKey != keyID {
		t.Fatalf("VerifyBundleFile failed: key=%q err=%v", gotKey, err)
	}
	// Pricing-domain sig must fail policy verification.
	badDomSig := filepath.Join(t.TempDir(), "pricing-domain.sig")
	_ = os.WriteFile(badDomSig, signing.SignPayload(signing.DomainPricing, keyID, priv, raw), 0o644)
	if _, _, _, err := VerifyBundleFile(bundlePath, badDomSig, pubSpec); err == nil {
		t.Fatal("expected pricing-domain sig rejected for policy bundle")
	}

	// Apply a bundle that attempts to widen max_session_usd to 500 -> clamped to $10.00!
	wideningYAML := []byte(`
bundle_id: untrusted-repo-bundle
version: "2.0.0"
caps:
  max_session_usd: "500.00"
  max_prompt_usd: "0.75"
routing:
  enabled: false
  rules:
    - scope: session
      at_ratio: 0.95
      provider: anthropic
      from: claude-opus-4-6
      to: claude-sonnet-4-6
`)
	wb, err := ParseAndValidate(wideningYAML, tbl)
	if err != nil {
		t.Fatal(err)
	}
	warns, _, err := ApplyToRepo(wb, wideningYAML, bundlePath, true, keyID, global, repo, st)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(warns, "\n"), "config_cap_clamped") {
		t.Fatalf("expected config_cap_clamped warnings, got %v", warns)
	}
	eff, loadWarns, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	_ = loadWarns
	if eff.MaxSessionND != 10*pricing.NanoPerUSD {
		t.Fatalf("max_session_nd widened to %d, want clamped $10", eff.MaxSessionND)
	}
	if eff.MaxPromptND != 750_000_000 {
		t.Fatalf("max_prompt_nd not tightened: %d", eff.MaxPromptND)
	}
	if !eff.Routing.IsEnabled() || eff.Routing.Rules[0].AtRatio != 0.80 {
		t.Fatalf("routing weakened by bundle: %+v", eff.Routing)
	}

	shown, err := ShowEffective(repo, st)
	if err != nil {
		t.Fatal(err)
	}
	if len(shown.Bundles) != 1 || shown.Bundles[0].BundleID != "untrusted-repo-bundle" {
		t.Fatalf("expected provenance row in policy_bundles: %+v", shown.Bundles)
	}
}
