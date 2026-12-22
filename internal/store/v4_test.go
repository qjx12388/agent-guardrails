package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrateV3ToV4PreservesData(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	v3DDL := []string{
		`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);`,
		`INSERT INTO schema_migrations(version, applied_at) VALUES (1, '2026-01-01T00:00:00Z'), (2, '2026-02-01T00:00:00Z'), (3, '2026-03-01T00:00:00Z');`,
		`CREATE TABLE snapshots (id TEXT PRIMARY KEY, repo_hash TEXT NOT NULL, repo_path TEXT NOT NULL, session_id TEXT, trigger TEXT NOT NULL, cow_backend TEXT NOT NULL, storage_path TEXT NOT NULL, tree_sha256 TEXT NOT NULL, file_count INTEGER NOT NULL, apparent_bytes INTEGER NOT NULL, created_at TEXT NOT NULL, keep INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'ready');`,
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, repo_hash TEXT NOT NULL, repo_path TEXT NOT NULL, command_name TEXT NOT NULL, started_at TEXT NOT NULL, ended_at TEXT, exit_code INTEGER, signal_name TEXT, pre_snapshot_id TEXT, max_prompt_nd INTEGER NOT NULL, max_session_nd INTEGER NOT NULL, max_day_nd INTEGER NOT NULL, total_cost_nd INTEGER NOT NULL DEFAULT 0, total_calls INTEGER NOT NULL DEFAULT 0, breaker_state TEXT NOT NULL DEFAULT 'ok');`,
		`CREATE TABLE api_calls (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, day_bucket TEXT NOT NULL, ts TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL, endpoint_path TEXT NOT NULL, request_sha256 TEXT NOT NULL, http_status INTEGER NOT NULL, is_stream INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0, cache_write_tokens INTEGER NOT NULL DEFAULT 0, reasoning_tokens INTEGER NOT NULL DEFAULT 0, reserved_nd INTEGER NOT NULL DEFAULT 0, cost_nd INTEGER NOT NULL DEFAULT 0, usage_source TEXT NOT NULL, pricing_source TEXT NOT NULL, pricing_version TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0, ttfb_ms INTEGER, blocked_reason TEXT);`,
		`CREATE TABLE snapshot_files (snapshot_id TEXT NOT NULL, rel_path TEXT NOT NULL, entry_type TEXT NOT NULL, sha256 TEXT, symlink_target TEXT, size_bytes INTEGER NOT NULL DEFAULT 0, mode INTEGER NOT NULL, mtime_unix_ns INTEGER NOT NULL, PRIMARY KEY (snapshot_id, rel_path));`,
		`CREATE TABLE pricing_versions (version TEXT PRIMARY KEY, effective_date TEXT NOT NULL, source_path TEXT NOT NULL, loaded_at TEXT NOT NULL, sig_verified INTEGER NOT NULL DEFAULT 0, key_id TEXT NOT NULL DEFAULT '', sha256 TEXT NOT NULL DEFAULT '');`,
		`CREATE TABLE canary_runs (id TEXT PRIMARY KEY, suite_name TEXT NOT NULL DEFAULT '', suite_sha256 TEXT NOT NULL, model TEXT NOT NULL, models_json TEXT NOT NULL DEFAULT '[]', git_sha TEXT NOT NULL DEFAULT '', pass_count INTEGER NOT NULL DEFAULT 0, fail_count INTEGER NOT NULL DEFAULT 0, skipped_count INTEGER NOT NULL DEFAULT 0, budget_hit INTEGER NOT NULL DEFAULT 0, cost_nd INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'passed', created_at TEXT NOT NULL);`,
		`CREATE TABLE canary_case_results (id TEXT PRIMARY KEY, run_id TEXT NOT NULL, case_id TEXT NOT NULL, model TEXT NOT NULL, exec_mode TEXT NOT NULL, trials_run INTEGER NOT NULL DEFAULT 0, trials_passed INTEGER NOT NULL DEFAULT 0, pass_rate REAL NOT NULL DEFAULT 0, pass_rate_min REAL NOT NULL DEFAULT 1, passed INTEGER NOT NULL DEFAULT 0, cost_nd INTEGER NOT NULL DEFAULT 0, calls INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0, assertions_json TEXT NOT NULL DEFAULT '[]', error_message TEXT NOT NULL DEFAULT '', files_touched TEXT NOT NULL DEFAULT '[]');`,
		`CREATE TABLE stat_cache (repo_hash TEXT NOT NULL, rel_path TEXT NOT NULL, dev INTEGER NOT NULL, ino INTEGER NOT NULL, size_bytes INTEGER NOT NULL, mtime_unix_ns INTEGER NOT NULL, mode INTEGER NOT NULL, sha256 TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY (repo_hash, rel_path));`,
		`INSERT INTO snapshots VALUES ('snap_v3', 'rh3', '/tmp/r3', 's_v3', 'pre-run', 'cas', 'cas', 'sha3', 2, 100, '2026-03-01T00:00:00Z', 0, 'ready');`,
		`INSERT INTO sessions VALUES ('s_v3', 'rh3', '/tmp/r3', 'codex', '2026-03-01T00:00:00Z', NULL, NULL, NULL, 'snap_v3', 1000, 5000, 10000, 77, 1, 'ok');`,
		`INSERT INTO api_calls VALUES ('c_v3', 's_v3', '2026-03-01', '2026-03-01T00:00:01Z', 'anthropic', 'claude-opus-4-6', '/v1/messages', 'req3', 200, 0, 10, 5, 0, 0, 0, 100, 77, 'exact', 'table', '2026-12-01', 120, 40, NULL);`,
		`INSERT INTO stat_cache VALUES ('rh3', 'a.go', 1, 2, 10, 999, 420, 'deadbeef', '2026-03-01T00:00:00Z');`,
	}
	for _, stmt := range v3DDL {
		if _, err := rawDB.Exec(stmt); err != nil {
			t.Fatalf("seed v3 stmt failed: %v\n%s", err, stmt)
		}
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open v3 db failed: %v", err)
	}
	defer st.Close()

	ver, err := st.SchemaVersion()
	if err != nil || ver != MaxMigrationVersion {
		t.Fatalf("SchemaVersion = %d err=%v, want %d", ver, err, MaxMigrationVersion)
	}

	// Historical v3 row has empty requested_model in DB, interpreted by ListAPICalls as equal to model.
	calls, err := st.ListAPICalls(SpendFilter{SessionID: "s_v3"})
	if err != nil || len(calls) != 1 {
		t.Fatalf("ListAPICalls failed: %+v err=%v", calls, err)
	}
	if calls[0].RequestedModel != "claude-opus-4-6" || calls[0].RoutedReason.Valid {
		t.Fatalf("historical row requested_model/routed_reason unexpected: %+v", calls[0])
	}

	// Verify stat_cache survived.
	cache, err := st.LoadStatCache("rh3")
	if err != nil || cache["a.go"].SHA256 != "deadbeef" {
		t.Fatalf("stat_cache lost during v3->v4 migration: %+v err=%v", cache, err)
	}

	// Verify routed call insert & policy_bundles CRUD.
	res, err := st.ReserveCall(ReserveParams{
		CallID:         "c_routed",
		SessionID:      "s_v3",
		DayBucket:      "2026-03-01",
		TS:             "2026-03-01T00:01:00Z",
		Provider:       "anthropic",
		Model:          "claude-sonnet-4-6",
		RequestedModel: "claude-opus-4-6",
		RoutedReason:   "budget_ratio_80pct",
		EndpointPath:   "/v1/messages",
		RequestSHA256:  "req4",
		EstCostND:      10,
		MaxPromptND:    1000,
		MaxSessionND:   5000,
		MaxDayND:       10000,
		PricingSource:  "table",
		PricingVersion: "2026-12-01",
	})
	if err != nil || !res.Allowed {
		t.Fatalf("ReserveCall routed failed: %+v err=%v", res, err)
	}
	if _, _, _, err := st.ReconcileCall(ReconcileParams{
		CallID:         "c_routed",
		SessionID:      "s_v3",
		Model:          "claude-sonnet-4-6",
		HTTPStatus:     200,
		InputTokens:    10,
		OutputTokens:   5,
		CostND:         12,
		UsageSource:    "exact",
		PricingSource:  "table",
		PricingVersion: "2026-12-01",
	}); err != nil {
		t.Fatal(err)
	}
	calls, err = st.ListAPICalls(SpendFilter{SessionID: "s_v3"})
	if err != nil || len(calls) != 2 {
		t.Fatalf("expected 2 calls, got %d err=%v", len(calls), err)
	}
	if calls[1].Model != "claude-sonnet-4-6" || calls[1].RequestedModel != "claude-opus-4-6" || !calls[1].RoutedReason.Valid || calls[1].RoutedReason.String != "budget_ratio_80pct" {
		t.Fatalf("routed call metadata wrong: %+v", calls[1])
	}

	if err := st.RecordPolicyBundle(PolicyBundleRecord{
		BundleID:    "acme-eng",
		Version:     "1.0.0",
		SourcePath:  ".aguard-bundle.yaml",
		SHA256:      "abc123",
		SigVerified: true,
		KeyID:       "org-k1",
	}); err != nil {
		t.Fatal(err)
	}
	bundles, err := st.ListPolicyBundles()
	if err != nil || len(bundles) != 1 || bundles[0].BundleID != "acme-eng" || !bundles[0].SigVerified || bundles[0].KeyID != "org-k1" {
		t.Fatalf("policy_bundles unexpected: %+v err=%v", bundles, err)
	}
}
