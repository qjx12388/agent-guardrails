package syncclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/policy"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/redact"
	"github.com/agent-guardrails/aguard/internal/store"
)

const (
	// MaxResponseBytes caps responses fetched from sync/bundle endpoints.
	MaxResponseBytes = 4 * 1024 * 1024
)

// ValidationError signals invalid sync configuration or insecure URLs (maps to exit code 2).
type ValidationError struct {
	Msg string
}

func (e *ValidationError) Error() string { return e.Msg }

// SyncPayload is the strict client-side allowlist outbound payload for `aguard sync`.
// Explicitly excludes repo_path, command_name, prompts, completions, diffs, file contents,
// stderr tails, env vars, and API keys.
type SyncPayload struct {
	SchemaVersion   string                 `json:"schema_version"`
	OrgID           string                 `json:"org_id"`
	MemberID        string                 `json:"member_id"`
	ExportedAt      string                 `json:"exported_at"`
	Calls           []SyncCallRecord       `json:"calls"`
	CanarySummaries []SyncCanarySummary    `json:"canary_summaries"`
	PolicyBundles   []SyncPolicyBundleMeta `json:"policy_bundles"`
}

// SyncCallRecord carries metadata-only spend/token telemetry for one API call.
type SyncCallRecord struct {
	SessionID        string `json:"session_id"`
	TS               string `json:"ts"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	RequestedModel   string `json:"requested_model"`
	RoutedReason     string `json:"routed_reason,omitempty"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	ReasoningTokens  int64  `json:"reasoning_tokens"`
	CostND           int64  `json:"cost_nd"`
	UsageSource      string `json:"usage_source"`
	PricingSource    string `json:"pricing_source"`
	PricingVersion   string `json:"pricing_version"`
	BreakerState     string `json:"breaker_state"`
	BlockedReason    string `json:"blocked_reason,omitempty"`
	RepoHash         string `json:"repo_hash,omitempty"`
}

// SyncCanarySummary carries metadata-only pass/fail/cost/latency metrics for a canary run
// (zero prompt fixtures, zero stderr/error text).
type SyncCanarySummary struct {
	RunID        string `json:"run_id"`
	SuiteName    string `json:"suite_name"`
	SuiteSHA256  string `json:"suite_sha256"`
	Model        string `json:"model"`
	PassCount    int    `json:"pass_count"`
	FailCount    int    `json:"fail_count"`
	SkippedCount int    `json:"skipped_count"`
	BudgetHit    bool   `json:"budget_hit"`
	CostND       int64  `json:"cost_nd"`
	DurationMS   int64  `json:"duration_ms"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
}

// SyncPolicyBundleMeta carries non-secret applied bundle provenance metadata.
type SyncPolicyBundleMeta struct {
	BundleID    string `json:"bundle_id"`
	Version     string `json:"version"`
	SHA256      string `json:"sha256"`
	SigVerified bool   `json:"sig_verified"`
	KeyID       string `json:"key_id,omitempty"`
	AppliedAt   string `json:"applied_at"`
}

// BuildOptions controls payload serialization for `aguard sync`.
type BuildOptions struct {
	OrgID           string
	MemberID        string
	SinceTS         string
	IncludeRepoHash bool
	Now             time.Time
}

// BuildPayload constructs the strict allowlist SyncPayload and its exact JSON wire bytes,
// passing every string field and the serialized JSON through the internal/redact
// defense-in-depth gate.
func BuildPayload(st *store.Store, opts BuildOptions) (*SyncPayload, []byte, error) {
	if st == nil {
		return nil, nil, fmt.Errorf("store is required")
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	callRows, err := st.ListAPICallsForSync(opts.SinceTS)
	if err != nil {
		return nil, nil, err
	}
	calls := make([]SyncCallRecord, 0, len(callRows))
	for _, r := range callRows {
		rec := SyncCallRecord{
			SessionID:        redact.Text(r.SessionID),
			TS:               redact.Text(r.TS),
			Provider:         redact.Text(r.Provider),
			Model:            redact.Text(r.Model),
			RequestedModel:   redact.Text(r.RequestedModel),
			RoutedReason:     redact.Text(r.RoutedReason),
			InputTokens:      r.InputTokens,
			OutputTokens:     r.OutputTokens,
			CacheReadTokens:  r.CacheReadTokens,
			CacheWriteTokens: r.CacheWriteTokens,
			ReasoningTokens:  r.ReasoningTokens,
			CostND:           r.CostND,
			UsageSource:      redact.Text(r.UsageSource),
			PricingSource:    redact.Text(r.PricingSource),
			PricingVersion:   redact.Text(r.PricingVersion),
			BreakerState:     redact.Text(r.BreakerState),
			BlockedReason:    redact.Text(r.BlockedReason),
		}
		if opts.IncludeRepoHash {
			rec.RepoHash = redact.Text(r.RepoHash)
		}
		calls = append(calls, rec)
	}

	runs, err := st.ListCanaryRuns(100)
	if err != nil {
		return nil, nil, err
	}
	canaries := make([]SyncCanarySummary, 0, len(runs))
	for _, r := range runs {
		if opts.SinceTS != "" && r.CreatedAt < opts.SinceTS {
			continue
		}
		canaries = append(canaries, SyncCanarySummary{
			RunID:        redact.Text(r.ID),
			SuiteName:    redact.Text(r.SuiteName),
			SuiteSHA256:  redact.Text(r.SuiteSHA256),
			Model:        redact.Text(r.Model),
			PassCount:    r.PassCount,
			FailCount:    r.FailCount,
			SkippedCount: r.SkippedCount,
			BudgetHit:    r.BudgetHit,
			CostND:       r.CostND,
			DurationMS:   r.DurationMS,
			Status:       redact.Text(r.Status),
			CreatedAt:    redact.Text(r.CreatedAt),
		})
	}

	bundles, err := st.ListPolicyBundles()
	if err != nil {
		return nil, nil, err
	}
	bMeta := make([]SyncPolicyBundleMeta, 0, len(bundles))
	for _, b := range bundles {
		bMeta = append(bMeta, SyncPolicyBundleMeta{
			BundleID:    redact.Text(b.BundleID),
			Version:     redact.Text(b.Version),
			SHA256:      redact.Text(b.SHA256),
			SigVerified: b.SigVerified,
			KeyID:       redact.Text(b.KeyID),
			AppliedAt:   redact.Text(b.AppliedAt),
		})
	}

	payload := &SyncPayload{
		SchemaVersion:   "1",
		OrgID:           redact.Text(strings.TrimSpace(opts.OrgID)),
		MemberID:        redact.Text(strings.TrimSpace(opts.MemberID)),
		ExportedAt:      now.UTC().Format(time.RFC3339Nano),
		Calls:           calls,
		CanarySummaries: canaries,
		PolicyBundles:   bMeta,
	}

	wire, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	// Defense-in-depth gate: verify serialized JSON itself triggers zero redaction changes.
	if redact.Text(string(wire)) != string(wire) {
		return nil, nil, errors.New("sync payload aborted: defense-in-depth secret redaction gate triggered")
	}
	wire = append(wire, '\n')
	return payload, wire, nil
}

// ValidateSyncURL requires HTTPS for remote endpoints; permits plain HTTP strictly for loopback tests.
func ValidateSyncURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, &ValidationError{Msg: fmt.Sprintf("invalid sync URL %q", raw)}
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u, nil
	case "http":
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return u, nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return u, nil
		}
		return nil, &ValidationError{Msg: fmt.Sprintf("refusing insecure non-HTTPS sync URL %q (only loopback HTTP permitted for local testing)", raw)}
	default:
		return nil, &ValidationError{Msg: fmt.Sprintf("unsupported sync URL scheme %q (must be https)", u.Scheme)}
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func loopbackBypassProxy(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && isLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

func defaultHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   15 * time.Second,
		Transport: &http.Transport{Proxy: loopbackBypassProxy},
	}
}

// PushPayload posts exact wire bytes to endpoint with optional Bearer token auth.
func PushPayload(ctx context.Context, client *http.Client, endpoint, token string, wireBytes []byte) (int, error) {
	u, err := ValidateSyncURL(endpoint)
	if err != nil {
		return 0, err
	}
	if redact.Text(string(wireBytes)) != string(wireBytes) {
		return 0, errors.New("refusing to send payload: secret detected by redact gate")
	}
	if client == nil {
		client = defaultHTTPClient()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(wireBytes))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("sync push failed: %s", redact.Text(err.Error()))
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("sync push rejected: HTTP %d: %s", resp.StatusCode, redact.Text(strings.TrimSpace(string(respBody))))
	}
	return resp.StatusCode, nil
}

// PullBundleResult reports the verified & applied org policy bundle outcome.
type PullBundleResult struct {
	BundleID    string   `json:"bundle_id"`
	Version     string   `json:"version"`
	KeyID       string   `json:"key_id"`
	SHA256      string   `json:"sha256"`
	DestPath    string   `json:"dest_path"`
	Warnings    []string `json:"warnings,omitempty"`
	SigVerified bool     `json:"sig_verified"`
}

// PullBundle fetches a remote org policy bundle + detached Ed25519 signature, verifies
// authenticity via internal/policy, and applies it with strict non-widening clamping
// against the developer's global config ceiling.
func PullBundle(ctx context.Context, client *http.Client, bundleURL, sigURL, pubKeyOverride, token string, global *config.Config, tbl *pricing.Table, repoRoot string, st *store.Store) (*PullBundleResult, error) {
	bu, err := ValidateSyncURL(bundleURL)
	if err != nil {
		return nil, err
	}
	var su *url.URL
	if strings.TrimSpace(sigURL) != "" {
		su, err = ValidateSyncURL(sigURL)
		if err != nil {
			return nil, err
		}
	} else {
		cp := *bu
		q := cp.Query()
		if strings.HasSuffix(cp.Path, "/bundle") && !q.Has("sig") {
			q.Set("sig", "1")
			cp.RawQuery = q.Encode()
		} else {
			cp.Path = cp.Path + ".sig"
		}
		su = &cp
	}

	if client == nil {
		client = defaultHTTPClient()
	}
	fetch := func(target string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(token) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("fetch %s: %s", redact.URL(target), redact.Text(err.Error()))
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > MaxResponseBytes {
			return nil, fmt.Errorf("response from %s exceeds %d byte limit", redact.URL(target), MaxResponseBytes)
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("fetch %s: HTTP %d", redact.URL(target), resp.StatusCode)
		}
		return data, nil
	}

	bundleBytes, err := fetch(bu.String())
	if err != nil {
		return nil, err
	}
	sigBytes, err := fetch(su.String())
	if err != nil {
		return nil, err
	}

	keyID, shaHex, err := policy.VerifyBundleBytes(bundleBytes, sigBytes, pubKeyOverride)
	if err != nil {
		return nil, err
	}
	b, err := policy.ParseAndValidate(bundleBytes, tbl)
	if err != nil {
		return nil, err
	}
	warns, destPath, err := policy.ApplyToRepo(b, bundleBytes, redact.URL(bu.String()), true, keyID, global, repoRoot, st)
	if err != nil {
		return nil, err
	}
	return &PullBundleResult{
		BundleID:    b.BundleID,
		Version:     b.Version,
		KeyID:       keyID,
		SHA256:      shaHex,
		DestPath:    destPath,
		Warnings:    warns,
		SigVerified: true,
	}, nil
}

// BuildCanaryWebhookPayload builds a strictly metadata-only Slack or GitHub Check payload
// for a canary run summary (zero prompt fixtures or error bodies).
func BuildCanaryWebhookPayload(format string, summary SyncCanarySummary) ([]byte, error) {
	statusLabel := strings.ToUpper(summary.Status)
	summaryLine := fmt.Sprintf("aguard canary %s (%s): model=%s pass=%d fail=%d skipped=%d cost=%s duration=%dms",
		summary.RunID, statusLabel, summary.Model, summary.PassCount, summary.FailCount, summary.SkippedCount,
		pricing.FormatNano(summary.CostND), summary.DurationMS)
	var body any
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "slack":
		body = map[string]any{
			"text": redact.Text(summaryLine),
			"metadata": map[string]any{
				"run_id":        redact.Text(summary.RunID),
				"suite_name":    redact.Text(summary.SuiteName),
				"suite_sha256":  redact.Text(summary.SuiteSHA256),
				"model":         redact.Text(summary.Model),
				"pass_count":    summary.PassCount,
				"fail_count":    summary.FailCount,
				"skipped_count": summary.SkippedCount,
				"budget_hit":    summary.BudgetHit,
				"cost_nd":       summary.CostND,
				"duration_ms":   summary.DurationMS,
				"status":        redact.Text(summary.Status),
			},
		}
	case "github":
		conclusion := "success"
		if summary.FailCount > 0 || summary.BudgetHit || summary.Status != "passed" {
			conclusion = "failure"
		}
		body = map[string]any{
			"name":       "aguard-canary",
			"conclusion": conclusion,
			"output": map[string]any{
				"title":   fmt.Sprintf("aguard canary: %s (%s)", redact.Text(summary.Model), redact.Text(summary.Status)),
				"summary": redact.Text(summaryLine),
			},
			"run_id":        redact.Text(summary.RunID),
			"suite_name":    redact.Text(summary.SuiteName),
			"suite_sha256":  redact.Text(summary.SuiteSHA256),
			"model":         redact.Text(summary.Model),
			"pass_count":    summary.PassCount,
			"fail_count":    summary.FailCount,
			"skipped_count": summary.SkippedCount,
			"budget_hit":    summary.BudgetHit,
			"cost_nd":       summary.CostND,
			"duration_ms":   summary.DurationMS,
			"status":        redact.Text(summary.Status),
		}
	default:
		return nil, &ValidationError{Msg: fmt.Sprintf("invalid --canary-webhook-format %q (expected slack or github)", format)}
	}
	wire, err := json.MarshalIndent(body, "", "  ")
	if err != nil {
		return nil, err
	}
	if redact.Text(string(wire)) != string(wire) {
		return nil, errors.New("canary webhook aborted: secret detected by redact gate")
	}
	return append(wire, '\n'), nil
}

// PostCanaryWebhook sends a metadata-only canary summary to webhookURL.
func PostCanaryWebhook(ctx context.Context, client *http.Client, webhookURL, format string, summary SyncCanarySummary, token string) ([]byte, int, error) {
	u, err := ValidateSyncURL(webhookURL)
	if err != nil {
		return nil, 0, err
	}
	wire, err := BuildCanaryWebhookPayload(format, summary)
	if err != nil {
		return nil, 0, err
	}
	if client == nil {
		client = defaultHTTPClient()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(wire))
	if err != nil {
		return wire, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	resp, err := client.Do(req)
	if err != nil {
		return wire, 0, fmt.Errorf("canary webhook failed: %s", redact.Text(err.Error()))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return wire, resp.StatusCode, fmt.Errorf("canary webhook rejected: HTTP %d", resp.StatusCode)
	}
	return wire, resp.StatusCode, nil
}
