package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrateV2ToV3PreservesData(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	// Build a fixture v2 database manually without v3 tables/columns.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	v2DDL := []string{
		`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);`,
		`INSERT INTO schema_migrations(version, applied_at) VALUES (1, '2026-01-01T00:00:00Z'), (2, '2026-02-01T00:00:00Z');`,
		`CREATE TABLE snapshots (id TEXT PRIMARY KEY, repo_hash TEXT NOT NULL, repo_path TEXT NOT NULL, session_id TEXT, trigger TEXT NOT NULL, cow_backend TEXT NOT NULL, storage_path TEXT NOT NULL, tree_sha256 TEXT NOT NULL, file_count INTEGER NOT NULL, apparent_bytes INTEGER NOT NULL, created_at TEXT NOT NULL, keep INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'ready');`,
		`CREATE TABLE sessions (id TEXT PRIMARY KEY, repo_hash TEXT NOT NULL, repo_path TEXT NOT NULL, command_name TEXT NOT NULL, started_at TEXT NOT NULL, ended_at TEXT, exit_code INTEGER, signal_name TEXT, pre_snapshot_id TEXT, max_prompt_nd INTEGER NOT NULL, max_session_nd INTEGER NOT NULL, max_day_nd INTEGER NOT NULL, total_cost_nd INTEGER NOT NULL DEFAULT 0, total_calls INTEGER NOT NULL DEFAULT 0, breaker_state TEXT NOT NULL DEFAULT 'ok');`,
		`CREATE TABLE api_calls (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, day_bucket TEXT NOT NULL, ts TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL, endpoint_path TEXT NOT NULL, request_sha256 TEXT NOT NULL, http_status INTEGER NOT NULL, is_stream INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0, cache_write_tokens INTEGER NOT NULL DEFAULT 0, reasoning_tokens INTEGER NOT NULL DEFAULT 0, reserved_nd INTEGER NOT NULL DEFAULT 0, cost_nd INTEGER NOT NULL DEFAULT 0, usage_source TEXT NOT NULL, pricing_source TEXT NOT NULL, pricing_version TEXT NOT NULL, duration_ms INTEGER NOT NULL DEFAULT 0, ttfb_ms INTEGER, blocked_reason TEXT);`,
		`CREATE TABLE snapshot_files (snapshot_id TEXT NOT NULL, rel_path TEXT NOT NULL, entry_type TEXT NOT NULL, sha256 TEXT, symlink_target TEXT, size_bytes INTEGER NOT NULL DEFAULT 0, mode INTEGER NOT NULL, mtime_unix_ns INTEGER NOT NULL, PRIMARY KEY (snapshot_id, rel_path));`,
		`CREATE TABLE pricing_versions (version TEXT PRIMARY KEY, effective_date TEXT NOT NULL, source_path TEXT NOT NULL, loaded_at TEXT NOT NULL);`,
		`CREATE TABLE canary_runs (id TEXT PRIMARY KEY, suite_name TEXT NOT NULL DEFAULT '', suite_sha256 TEXT NOT NULL, model TEXT NOT NULL, models_json TEXT NOT NULL DEFAULT '[]', git_sha TEXT NOT NULL DEFAULT '', pass_count INTEGER NOT NULL DEFAULT 0, fail_count INTEGER NOT NULL DEFAULT 0, skipped_count INTEGER NOT NULL DEFAULT 0, budget_hit INTEGER NOT NULL DEFAULT 0, cost_nd INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'passed', created_at TEXT NOT NULL);`,
		`CREATE TABLE canary_case_results (id TEXT PRIMARY KEY, run_id TEXT NOT NULL, case_id TEXT NOT NULL, model TEXT NOT NULL, exec_mode TEXT NOT NULL, trials_run INTEGER NOT NULL DEFAULT 0, trials_passed INTEGER NOT NULL DEFAULT 0, pass_rate REAL NOT NULL DEFAULT 0, pass_rate_min REAL NOT NULL DEFAULT 1, passed INTEGER NOT NULL DEFAULT 0, cost_nd INTEGER NOT NULL DEFAULT 0, calls INTEGER NOT NULL DEFAULT 0, input_tokens INTEGER NOT NULL DEFAULT 0, output_tokens INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0, assertions_json TEXT NOT NULL DEFAULT '[]', error_message TEXT NOT NULL DEFAULT '', files_touched TEXT NOT NULL DEFAULT '[]');`,
		`INSERT INTO snapshots VALUES ('snap_old', 'rh1', '/tmp/r', 's_old', 'manual', 'cas', 'cas', 'abc', 1, 10, '2026-02-01T00:00:00Z', 0, 'ready');`,
		`INSERT INTO sessions VALUES ('s_old', 'rh1', '/tmp/r', 'claude', '2026-02-01T00:00:00Z', NULL, NULL, NULL, 'snap_old', 1000, 5000, 10000, 42, 1, 'ok');`,
		`INSERT INTO api_calls VALUES ('c_old', 's_old', '2026-02-01', '2026-02-01T00:00:01Z', 'openai', 'gpt-4o', '/v1/chat/completions', 'req1', 200, 0, 10, 5, 0, 0, 0, 100, 42, 'exact', 'table', 'v1', 100, 50, NULL);`,
		`INSERT INTO pricing_versions VALUES ('2026-02-01', '2026-02-01', 'embedded', '2026-02-01T00:00:00Z');`,
		`INSERT INTO canary_runs VALUES ('run_old', 'smoke', 'sha', 'gpt-4o', '["gpt-4o"]', 'deadbeef', 1, 0, 0, 0, 42, 200, 'passed', '2026-02-01T00:00:00Z');`,
	}
	for _, stmt := range v2DDL {
		if _, err := rawDB.Exec(stmt); err != nil {
			t.Fatalf("seed v2 stmt failed: %v\n%s", err, stmt)
		}
	}
	if err := rawDB.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open v2 db failed: %v", err)
	}
	defer st.Close()

	ver, err := st.SchemaVersion()
	if err != nil || ver != MaxMigrationVersion {
		t.Fatalf("SchemaVersion = %d err=%v, want %d", ver, err, MaxMigrationVersion)
	}
	// Verify all prior rows survived.
	sess, err := st.GetSession("s_old")
	if err != nil || sess.TotalCostND != 42 {
		t.Fatalf("session lost or corrupted: %+v err=%v", sess, err)
	}
	snap, err := st.GetSnapshot("snap_old")
	if err != nil || snap.TreeSHA256 != "abc" {
		t.Fatalf("snapshot lost: %+v err=%v", snap, err)
	}
	runs, err := st.ListCanaryRuns(10)
	if err != nil || len(runs) != 1 || runs[0].ID != "run_old" {
		t.Fatalf("canary_runs lost: %+v err=%v", runs, err)
	}
	pvs, err := st.ListPricingVersions()
	if err != nil || len(pvs) != 1 || pvs[0].Version != "2026-02-01" || pvs[0].SigVerified {
		t.Fatalf("pricing_versions unexpected: %+v err=%v", pvs, err)
	}

	// Verify stat_cache works.
	if err := st.RecordPricingVersionVerified("2026-03-01", "2026-03-01", "https://example.com/p.yaml", true, "k1", "deadbeef"); err != nil {
		t.Fatalf("RecordPricingVersionVerified failed: %v", err)
	}
	pvs, _ = st.ListPricingVersions()
	if pvs[0].Version != "2026-03-01" || !pvs[0].SigVerified || pvs[0].KeyID != "k1" || pvs[0].SHA256 != "deadbeef" {
		t.Fatalf("updated pricing version unexpected: %+v", pvs[0])
	}
}
