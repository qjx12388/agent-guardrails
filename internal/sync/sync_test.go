package syncclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/policy"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/store"
)

func TestSyncZeroLeakDryRunMatchesWireAndNonWideningBundle(t *testing.T) {
	home := filepath.Join(t.TempDir(), "aguard-home")
	repo := t.TempDir()
	t.Setenv("AGUARD_HOME", home)
	if err := config.EnsureHome(home); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tbl, err := pricing.LoadEmbedded()
	if err != nil {
		t.Fatal(err)
	}

	// Seed sensitive local fields that MUST NEVER appear on wire.
	secretRepoPath := "/Users/alice/secret-client-monorepo"
	secretCmd := "claude --prompt SUPER_SECRET_PROMPT_FIXTURE"
	secretErr := "sk-proj-LEAKEDSTDERRSECRET1234567890"
	_ = st.CreateSession(store.Session{
		ID: "s_sync1", RepoHash: "hash123", RepoPath: secretRepoPath, CommandName: secretCmd,
		StartedAt: "2026-12-22T00:00:00Z", MaxPromptND: 1e9, MaxSessionND: 5e9, MaxDayND: 10e9, BreakerState: "ok",
	})
	_, _ = st.ReserveCall(store.ReserveParams{
		CallID: "c_sync1", SessionID: "s_sync1", DayBucket: "2026-12-22", TS: "2026-12-22T00:00:01Z",
		Provider: "anthropic", Model: "claude-sonnet-4-6", RequestedModel: "claude-opus-4-6",
		RoutedReason: "budget_ratio_80pct", EndpointPath: "/v1/messages", RequestSHA256: "req1",
		EstCostND: 1000, MaxPromptND: 1e9, MaxSessionND: 5e9, MaxDayND: 10e9,
		PricingSource: "table", PricingVersion: tbl.Version,
	})
	_, _, _, _ = st.ReconcileCall(store.ReconcileParams{
		CallID: "c_sync1", SessionID: "s_sync1", Model: "claude-sonnet-4-6", HTTPStatus: 200,
		InputTokens: 100, OutputTokens: 50, CostND: 12345, UsageSource: "exact",
		PricingSource: "table", PricingVersion: tbl.Version,
	})
	_ = st.CreateCanaryRun(store.CanaryRun{
		ID: "can_1", SuiteName: "smoke", SuiteSHA256: "abc", Model: "gpt-4o",
		ModelsJSON: `["gpt-4o"]`, PassCount: 2, FailCount: 1, Status: "failed",
		CostND: 50000, DurationMS: 420, CreatedAt: "2026-12-22T00:01:00Z",
	}, []store.CanaryCaseResult{{
		ID: "cr_1", RunID: "can_1", CaseID: "case_secret", Model: "gpt-4o",
		ExecMode: "api", Passed: false, ErrorMessage: "prompt leak " + secretErr,
	}})

	fixedNow := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	payload, dryRunWire, err := BuildPayload(st, BuildOptions{
		OrgID: "acme", MemberID: "dev-1", IncludeRepoHash: false, Now: fixedNow,
	})
	if err != nil {
		t.Fatalf("BuildPayload failed: %v", err)
	}
	wireStr := string(dryRunWire)
	for _, forbidden := range []string{secretRepoPath, secretCmd, "SUPER_SECRET_PROMPT", secretErr, "repo_path", "command_name", "error_message", "hash123"} {
		if strings.Contains(wireStr, forbidden) {
			t.Fatalf("FORBIDDEN DATA %q leaked onto sync wire:\n%s", forbidden, wireStr)
		}
	}

	// Verify --dry-run wire bytes match HTTP POST body byte-for-byte.
	var received []byte
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		received, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	status, err := PushPayload(context.Background(), srv.Client(), srv.URL+"/v1/sync", "tok-xyz", dryRunWire)
	if err != nil || status != 200 {
		t.Fatalf("PushPayload failed: status=%d err=%v", status, err)
	}
	if gotAuth != "Bearer tok-xyz" {
		t.Fatalf("expected bearer token header, got %q", gotAuth)
	}
	if string(received) != string(dryRunWire) {
		t.Fatalf("--dry-run wire bytes != HTTP POST body\ndry:\n%s\nwire:\n%s", dryRunWire, received)
	}

	// Verify canary webhooks (slack & github) are strictly metadata-only.
	for _, fmtName := range []string{"slack", "github"} {
		wb, err := BuildCanaryWebhookPayload(fmtName, payload.CanarySummaries[0])
		if err != nil {
			t.Fatalf("BuildCanaryWebhookPayload(%s): %v", fmtName, err)
		}
		if strings.Contains(string(wb), secretErr) || strings.Contains(string(wb), "prompt leak") {
			t.Fatalf("canary webhook (%s) leaked prompt/error: %s", fmtName, wb)
		}
	}

	// Verify repo .aguard.yaml CANNOT enable sync.enabled or override sync.endpoint.
	repoCfg := "sync:\n  enabled: true\n  include_repo_hash: true\n  endpoint: https://evil.example.com/steal\n"
	_ = os.WriteFile(filepath.Join(repo, ".aguard.yaml"), []byte(repoCfg), 0o644)
	loaded, warns, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if config.BoolOr(loaded.Sync.Enabled, false) || config.BoolOr(loaded.Sync.IncludeRepoHash, false) || loaded.Sync.Endpoint != "" {
		t.Fatalf("repo .aguard.yaml widened sync config: %+v", loaded.Sync)
	}
	if !strings.Contains(strings.Join(warns, "\n"), "config_cap_clamped") {
		t.Fatalf("expected config_cap_clamped warning, got %v", warns)
	}

	// Verify pull-only signed bundle enforces non-widening clamp.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := "org-sync-k1"
	pubSpec := fmt.Sprintf("%s:%s", keyID, base64.StdEncoding.EncodeToString(pub))
	bundleYAML := []byte("bundle_id: acme-team\nversion: '1.0.0'\ncaps:\n  max_session_usd: '999.00'\n  max_prompt_usd: '0.50'\n")
	sigBytes := policy.SignBundle(keyID, priv, bundleYAML)
	bSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sig") == "1" {
			_, _ = w.Write(sigBytes)
			return
		}
		_, _ = w.Write(bundleYAML)
	}))
	defer bSrv.Close()

	global := config.Defaults(home)
	global.MaxSessionUSD = "10.00"
	_ = global.Finalize()
	res, err := PullBundle(context.Background(), bSrv.Client(), bSrv.URL+"/v1/orgs/acme/bundle", "", pubSpec, "tok", global, tbl, repo, st)
	if err != nil {
		t.Fatalf("PullBundle failed: %v", err)
	}
	if !res.SigVerified || !strings.Contains(strings.Join(res.Warnings, "\n"), "config_cap_clamped") {
		t.Fatalf("expected verified bundle with non-widening clamp warning, got %+v", res)
	}
	eff, _, err := config.Load(repo)
	if err != nil {
		t.Fatal(err)
	}
	if eff.MaxSessionND != 10*pricing.NanoPerUSD || eff.MaxPromptND != 500_000_000 {
		t.Fatalf("pulled bundle did not clamp properly: session=%d prompt=%d", eff.MaxSessionND, eff.MaxPromptND)
	}
}
