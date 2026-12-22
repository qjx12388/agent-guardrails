package teamdashboard

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	syncclient "github.com/agent-guardrails/aguard/internal/sync"
)

func TestTeamDashboardSecurityIsolationAndZeroMarkup(t *testing.T) {
	srv, err := New()
	if err != nil {
		t.Fatal(err)
	}
	srv.RegisterToken("tok-acme-admin", "acme", RoleAdmin, "alice-admin")
	srv.RegisterToken("tok-acme-member", "acme", RoleMember, "bob-dev")
	srv.RegisterToken("tok-other-admin", "other-org", RoleAdmin, "mallory")
	srv.SetOrgBundle("acme", []byte("bundle_id: acme\nversion: '1'\n"), []byte("key_id=k1\nsig=AAAA\n"))

	ts := httptest.NewServer(srv)
	defer ts.Close()

	do := func(method, path, token, body string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	// 1. Embedded HTML dashboard has zero external CDNs.
	idxResp := do(http.MethodGet, "/", "", "")
	htmlBytes, _ := io.ReadAll(idxResp.Body)
	_ = idxResp.Body.Close()
	if idxResp.StatusCode != 200 || strings.Contains(string(htmlBytes), "http://") || strings.Contains(string(htmlBytes), "https://") {
		t.Fatalf("dashboard HTML failed or contains external URLs: status=%d", idxResp.StatusCode)
	}

	// 2. Health endpoint advertises flat per-seat model with 0% token markup.
	hResp := do(http.MethodGet, "/_health", "", "")
	var health map[string]any
	_ = json.NewDecoder(hResp.Body).Decode(&health)
	_ = hResp.Body.Close()
	if health["token_markup_pct"] != float64(0) || health["billing_model"] != "flat_per_seat" {
		t.Fatalf("unexpected billing metadata: %+v", health)
	}

	// 3. Missing/invalid bearer token -> 401.
	if r := do(http.MethodPost, "/v1/sync", "", `{}`); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", r.StatusCode)
	}

	// 4. Unknown / prompt / path fields -> HTTP 400.
	badPayloads := []string{
		`{"schema_version":"1","org_id":"acme","member_id":"m1","exported_at":"2026-12-22T00:00:00Z","calls":[],"canary_summaries":[],"policy_bundles":[],"prompt":"secret"}`,
		`{"schema_version":"1","org_id":"acme","member_id":"m1","exported_at":"2026-12-22T00:00:00Z","calls":[{"session_id":"s1","ts":"t","provider":"openai","model":"gpt-4o","requested_model":"gpt-4o","input_tokens":1,"output_tokens":1,"cache_read_tokens":0,"cache_write_tokens":0,"reasoning_tokens":0,"cost_nd":1,"usage_source":"exact","pricing_source":"table","pricing_version":"v1","breaker_state":"ok","repo_path":"/secret"}],"canary_summaries":[],"policy_bundles":[]}`,
		`{"schema_version":"1","org_id":"acme","member_id":"sk-proj-LEAKEDSECRET1234567890","exported_at":"2026-12-22T00:00:00Z","calls":[],"canary_summaries":[],"policy_bundles":[]}`,
	}
	for i, bp := range badPayloads {
		r := do(http.MethodPost, "/v1/sync", "tok-acme-member", bp)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Fatalf("badPayload[%d]: got %d, want 400", i, r.StatusCode)
		}
	}

	// 5. Cross-org isolation -> 403.
	validBytes, _ := json.Marshal(syncclient.SyncPayload{
		SchemaVersion: "1",
		OrgID:         "acme",
		MemberID:      "bob",
		ExportedAt:    "2026-12-22T00:00:00Z",
		Calls: []syncclient.SyncCallRecord{{
			SessionID: "s1", TS: "2026-12-22T00:00:00Z", Provider: "anthropic",
			Model: "claude-sonnet-4-6", RequestedModel: "claude-opus-4-6", RoutedReason: "budget_ratio_80pct",
			InputTokens: 100, OutputTokens: 50, CostND: 10000, UsageSource: "exact",
			PricingSource: "table", PricingVersion: "2026-12-22", BreakerState: "ok",
		}},
		CanarySummaries: []syncclient.SyncCanarySummary{},
		PolicyBundles:   []syncclient.SyncPolicyBundleMeta{},
	})
	if r := do(http.MethodPost, "/v1/sync", "tok-other-admin", string(validBytes)); r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-org sync, got %d", r.StatusCode)
	}

	// 6. Valid sync -> 200; JSON & CSV spend export; zero markup.
	if r := do(http.MethodPost, "/v1/sync", "tok-acme-member", string(validBytes)); r.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(r.Body)
		t.Fatalf("expected 200 on valid sync, got %d: %s", r.StatusCode, b)
	}
	if r := do(http.MethodGet, "/v1/orgs/acme/spend?format=json", "tok-other-admin", ""); r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on cross-org spend read, got %d", r.StatusCode)
	}
	csvResp := do(http.MethodGet, "/v1/orgs/acme/spend?format=csv", "tok-acme-admin", "")
	csvBytes, _ := io.ReadAll(csvResp.Body)
	_ = csvResp.Body.Close()
	if csvResp.StatusCode != 200 || !bytes.Contains(csvBytes, []byte("claude-sonnet-4-6")) || !bytes.Contains(csvBytes, []byte("token_markup_pct")) {
		t.Fatalf("unexpected CSV response (%d): %s", csvResp.StatusCode, csvBytes)
	}

	// 7. RBAC: member denied admin audit log (403); admin allowed (200).
	if r := do(http.MethodGet, "/v1/orgs/acme/audit-log", "tok-acme-member", ""); r.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member on audit-log, got %d", r.StatusCode)
	}
	if r := do(http.MethodGet, "/v1/orgs/acme/audit-log", "tok-acme-admin", ""); r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for admin on audit-log, got %d", r.StatusCode)
	}

	// 8. Pull-only bundle + sig + metadata-only canary alert rejection of prompt fixtures.
	if r := do(http.MethodGet, "/v1/orgs/acme/bundle?sig=1", "tok-acme-member", ""); r.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on bundle sig fetch, got %d", r.StatusCode)
	}
	if r := do(http.MethodPost, "/v1/orgs/acme/canary-alerts", "tok-acme-member", `{"run_id":"c1","model":"gpt-4o","prompt_fixture":"leak"}`); r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on prompt_fixture in canary-alerts, got %d", r.StatusCode)
	}
	if r := do(http.MethodPost, "/v1/orgs/acme/canary-alerts", "tok-acme-member", `{"run_id":"c1","model":"gpt-4o","pass_count":1,"fail_count":1,"status":"failed"}`); r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on metadata-only canary alert, got %d", r.StatusCode)
	}
}
