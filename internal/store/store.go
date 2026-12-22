package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const staleInFlightAge = 15 * time.Minute

// Store wraps a pure-Go SQLite database in WAL mode.
type Store struct {
	db   *sql.DB
	path string
}

// Session represents a row in sessions.
type Session struct {
	ID            string
	RepoHash      string
	RepoPath      string
	CommandName   string
	StartedAt     string
	EndedAt       sql.NullString
	ExitCode      sql.NullInt64
	SignalName    sql.NullString
	PreSnapshotID sql.NullString
	MaxPromptND   int64
	MaxSessionND  int64
	MaxDayND      int64
	TotalCostND   int64
	TotalCalls    int64
	BreakerState  string
}

// APICall represents a row in api_calls.
type APICall struct {
	ID               string
	SessionID        string
	DayBucket        string
	TS               string
	Provider         string
	Model            string
	EndpointPath     string
	RequestSHA256    string
	HTTPStatus       int
	IsStream         bool
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	ReservedND       int64
	CostND           int64
	UsageSource      string // exact|estimated|in_flight|blocked
	PricingSource    string // table|fallback
	PricingVersion   string
	DurationMS       int64
	TTFBMS           sql.NullInt64
	BlockedReason    sql.NullString
}

// Snapshot represents a row in snapshots.
type Snapshot struct {
	ID            string
	RepoHash      string
	RepoPath      string
	SessionID     sql.NullString
	Trigger       string
	CowBackend    string
	StoragePath   string
	TreeSHA256    string
	FileCount     int64
	ApparentBytes int64
	CreatedAt     string
	Keep          bool
	Status        string
	// Enriched fields for history view (optional).
	SessionCostND int64
}

// SnapshotFile represents a row in snapshot_files.
type SnapshotFile struct {
	SnapshotID    string
	RelPath       string
	EntryType     string // file|symlink|dir
	SHA256        string
	SymlinkTarget string
	SizeBytes     int64
	Mode          uint32
	MtimeUnixNS   int64
}

// ReserveParams captures an atomic pre-flight budget reservation request.
type ReserveParams struct {
	CallID         string
	SessionID      string
	DayBucket      string
	TS             string
	Provider       string
	Model          string
	EndpointPath   string
	RequestSHA256  string
	IsStream       bool
	EstCostND      int64
	MaxPromptND    int64
	MaxSessionND   int64
	MaxDayND       int64
	PricingSource  string
	PricingVersion string
}

// ReserveResult describes the outcome of an atomic budget check & reservation.
type ReserveResult struct {
	Allowed         bool
	Reason          string // "" | budget_prompt_exceeded | budget_session_exceeded | budget_day_exceeded
	SessionUsedND   int64  // includes EstCostND when Allowed
	DayUsedND       int64  // includes EstCostND when Allowed
	PriorSessionND  int64
	PriorDayND      int64
}

// ReconcileParams updates an in-flight call row with final usage & cost.
type ReconcileParams struct {
	CallID           string
	SessionID        string
	Model            string
	HTTPStatus       int
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	CostND           int64
	UsageSource      string // exact|estimated
	PricingSource    string // table|fallback
	PricingVersion   string
	DurationMS       int64
	TTFBMS           int64
	HasTTFB          bool
}

// SpendFilter filters api_calls queries for spend and audit commands.
type SpendFilter struct {
	SessionID string
	DayBucket string
	SinceTS   string
}

// SpendBreakdown aggregates spend by provider + model.
type SpendBreakdown struct {
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Calls            int64  `json:"calls"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	ReasoningTokens  int64  `json:"reasoning_tokens"`
	CostND           int64  `json:"cost_nd"`
	EstimatedCalls   int64  `json:"estimated_calls"`
	FallbackCalls    int64  `json:"fallback_calls"`
}

// SpendReport summarizes ledger totals and breaker events.
type SpendReport struct {
	TotalCostND      int64            `json:"total_cost_nd"`
	TotalCalls       int64            `json:"total_calls"`
	BlockedCalls     int64            `json:"blocked_calls"`
	EstimatedCalls   int64            `json:"estimated_calls"`
	FallbackCalls    int64            `json:"fallback_calls"`
	InputTokens      int64            `json:"input_tokens"`
	OutputTokens     int64            `json:"output_tokens"`
	CacheReadTokens  int64            `json:"cache_read_tokens"`
	CacheWriteTokens int64            `json:"cache_write_tokens"`
	ReasoningTokens  int64            `json:"reasoning_tokens"`
	Breakdown        []SpendBreakdown `json:"breakdown"`
	BreakerEvents    []APICall        `json:"breaker_events,omitempty"`
}

// Open opens (or creates with 0600 perms) state.db, applies required WAL pragmas, and runs migrations.
func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	dsn := dbPath + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	// Serialize in-process connections to eliminate SQLITE_BUSY under high goroutine bursts;
	// cross-process contention is handled by WAL + busy_timeout(5000) + BEGIN IMMEDIATE.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	pragmas := []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA cache_size=-8192;",
		"PRAGMA temp_store=MEMORY;",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("exec %s: %w", p, err)
		}
	}
	_ = os.Chmod(dbPath, 0o600)

	s := &Store{db: db, path: dbPath}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// JournalMode returns the current SQLite journal mode (for doctor/tests).
func (s *Store) JournalMode() (string, error) {
	var mode string
	err := s.db.QueryRow("PRAGMA journal_mode;").Scan(&mode)
	return mode, err
}

func (s *Store) migrate() error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT    NOT NULL
	);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	var applied int
	err := s.db.QueryRow("SELECT COUNT(*) FROM schema_migrations WHERE version = 1").Scan(&applied)
	if err != nil {
		return err
	}
	if applied == 0 {
		if err := s.migrateV1(); err != nil {
			return err
		}
	}
	return s.migrateV2()
}

func (s *Store) migrateV1() error {

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS snapshots (
			id              TEXT    PRIMARY KEY,
			repo_hash       TEXT    NOT NULL,
			repo_path       TEXT    NOT NULL,
			session_id      TEXT,
			trigger         TEXT    NOT NULL,
			cow_backend     TEXT    NOT NULL,
			storage_path    TEXT    NOT NULL,
			tree_sha256     TEXT    NOT NULL,
			file_count      INTEGER NOT NULL,
			apparent_bytes  INTEGER NOT NULL,
			created_at      TEXT    NOT NULL,
			keep            INTEGER NOT NULL DEFAULT 0,
			status          TEXT    NOT NULL DEFAULT 'ready'
		);`,
		`CREATE INDEX IF NOT EXISTS idx_snapshots_repo_ts ON snapshots(repo_hash, created_at DESC);`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id              TEXT    PRIMARY KEY,
			repo_hash       TEXT    NOT NULL,
			repo_path       TEXT    NOT NULL,
			command_name    TEXT    NOT NULL,
			started_at      TEXT    NOT NULL,
			ended_at        TEXT,
			exit_code       INTEGER,
			signal_name     TEXT,
			pre_snapshot_id TEXT,
			max_prompt_nd   INTEGER NOT NULL,
			max_session_nd  INTEGER NOT NULL,
			max_day_nd      INTEGER NOT NULL,
			total_cost_nd   INTEGER NOT NULL DEFAULT 0,
			total_calls     INTEGER NOT NULL DEFAULT 0,
			breaker_state   TEXT    NOT NULL DEFAULT 'ok',
			FOREIGN KEY (pre_snapshot_id) REFERENCES snapshots(id) ON DELETE SET NULL
		);`,
		`CREATE TABLE IF NOT EXISTS api_calls (
			id                 TEXT    PRIMARY KEY,
			session_id         TEXT    NOT NULL,
			day_bucket         TEXT    NOT NULL,
			ts                 TEXT    NOT NULL,
			provider           TEXT    NOT NULL,
			model              TEXT    NOT NULL,
			endpoint_path      TEXT    NOT NULL,
			request_sha256     TEXT    NOT NULL,
			http_status        INTEGER NOT NULL,
			is_stream          INTEGER NOT NULL DEFAULT 0,
			input_tokens       INTEGER NOT NULL DEFAULT 0,
			output_tokens      INTEGER NOT NULL DEFAULT 0,
			cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
			cache_write_tokens INTEGER NOT NULL DEFAULT 0,
			reasoning_tokens   INTEGER NOT NULL DEFAULT 0,
			reserved_nd        INTEGER NOT NULL DEFAULT 0,
			cost_nd            INTEGER NOT NULL DEFAULT 0,
			usage_source       TEXT    NOT NULL,
			pricing_source     TEXT    NOT NULL,
			pricing_version    TEXT    NOT NULL,
			duration_ms        INTEGER NOT NULL DEFAULT 0,
			ttfb_ms            INTEGER,
			blocked_reason     TEXT,
			FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_api_calls_day ON api_calls(day_bucket, blocked_reason);`,
		`CREATE INDEX IF NOT EXISTS idx_api_calls_session_ts ON api_calls(session_id, ts);`,
		`CREATE INDEX IF NOT EXISTS idx_api_calls_hash_ts ON api_calls(session_id, request_sha256, ts);`,
		`CREATE TABLE IF NOT EXISTS snapshot_files (
			snapshot_id    TEXT    NOT NULL,
			rel_path       TEXT    NOT NULL,
			entry_type     TEXT    NOT NULL,
			sha256         TEXT,
			symlink_target TEXT,
			size_bytes     INTEGER NOT NULL DEFAULT 0,
			mode           INTEGER NOT NULL,
			mtime_unix_ns  INTEGER NOT NULL,
			PRIMARY KEY (snapshot_id, rel_path),
			FOREIGN KEY (snapshot_id) REFERENCES snapshots(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_snapshot_files_sha ON snapshot_files(sha256) WHERE sha256 IS NOT NULL;`,
		`CREATE TABLE IF NOT EXISTS pricing_versions (
			version        TEXT PRIMARY KEY,
			effective_date TEXT NOT NULL,
			source_path    TEXT NOT NULL,
			loaded_at      TEXT NOT NULL
		);`,
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v1 stmt: %w", err)
		}
	}
	if _, err := tx.Exec("INSERT INTO schema_migrations(version, applied_at) VALUES(1, ?)", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return tx.Commit()
}

// RecordPricingVersion upserts metadata about the loaded pricing table.
func (s *Store) RecordPricingVersion(version, effectiveDate, sourcePath string) error {
	_, err := s.db.Exec(
		`INSERT INTO pricing_versions(version, effective_date, source_path, loaded_at)
		 VALUES(?, ?, ?, ?)
		 ON CONFLICT(version) DO UPDATE SET effective_date=excluded.effective_date, source_path=excluded.source_path, loaded_at=excluded.loaded_at`,
		version, effectiveDate, sourcePath, time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

// RecordPricingVersionIfAbsent inserts a pricing version row only if not yet recorded,
// preserving original update provenance (e.g. --file or --url source path).
func (s *Store) RecordPricingVersionIfAbsent(version, effectiveDate, sourcePath string) error {
	_, err := s.db.Exec(
		`INSERT INTO pricing_versions(version, effective_date, source_path, loaded_at)
		 VALUES(?, ?, ?, ?)
		 ON CONFLICT(version) DO NOTHING`,
		version, effectiveDate, sourcePath, time.Now().UTC().Format(time.RFC3339Nano),
	)
	return err
}

// CreateSession inserts a new session row.
func (s *Store) CreateSession(sess Session) error {
	if sess.BreakerState == "" {
		sess.BreakerState = "ok"
	}
	if sess.StartedAt == "" {
		sess.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	_, err := s.db.Exec(
		`INSERT INTO sessions(id, repo_hash, repo_path, command_name, started_at, pre_snapshot_id, max_prompt_nd, max_session_nd, max_day_nd, breaker_state)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.RepoHash, sess.RepoPath, sess.CommandName, sess.StartedAt, sess.PreSnapshotID,
		sess.MaxPromptND, sess.MaxSessionND, sess.MaxDayND, sess.BreakerState,
	)
	return err
}

// EndSession marks a session complete with exit code, optional signal, and breaker state.
func (s *Store) EndSession(id string, exitCode int, signalName, breakerState string) error {
	var sig any
	if signalName != "" {
		sig = signalName
	}
	if breakerState == "" {
		_, err := s.db.Exec(
			`UPDATE sessions SET ended_at=?, exit_code=?, signal_name=? WHERE id=?`,
			time.Now().UTC().Format(time.RFC3339Nano), exitCode, sig, id,
		)
		return err
	}
	_, err := s.db.Exec(
		`UPDATE sessions SET ended_at=?, exit_code=?, signal_name=?, breaker_state=? WHERE id=?`,
		time.Now().UTC().Format(time.RFC3339Nano), exitCode, sig, breakerState, id,
	)
	return err
}

// UpdateSessionBreakerState updates breaker_state (ok|warn|budget_trip|loop_trip).
func (s *Store) UpdateSessionBreakerState(id, state string) error {
	_, err := s.db.Exec(`UPDATE sessions SET breaker_state=? WHERE id=?`, state, id)
	return err
}

// GetSession retrieves a session by ID.
func (s *Store) GetSession(id string) (*Session, error) {
	var sess Session
	err := s.db.QueryRow(
		`SELECT id, repo_hash, repo_path, command_name, started_at, ended_at, exit_code, signal_name,
		        pre_snapshot_id, max_prompt_nd, max_session_nd, max_day_nd, total_cost_nd, total_calls, breaker_state
		 FROM sessions WHERE id=?`, id,
	).Scan(
		&sess.ID, &sess.RepoHash, &sess.RepoPath, &sess.CommandName, &sess.StartedAt, &sess.EndedAt,
		&sess.ExitCode, &sess.SignalName, &sess.PreSnapshotID, &sess.MaxPromptND, &sess.MaxSessionND,
		&sess.MaxDayND, &sess.TotalCostND, &sess.TotalCalls, &sess.BreakerState,
	)
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

// ReserveCall atomically checks prompt, session, and day caps and inserts either
// an in_flight reservation row or a blocked audit row inside BEGIN IMMEDIATE.
func (s *Store) ReserveCall(p ReserveParams) (*ReserveResult, error) {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, fmt.Errorf("begin immediate: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()

	staleCutoff := time.Now().UTC().Add(-staleInFlightAge).Format(time.RFC3339Nano)

	var sessionUsed, dayUsed int64
	err = conn.QueryRowContext(ctx,
		`SELECT
		   COALESCE(SUM(CASE WHEN session_id = ? THEN
		     CASE WHEN usage_source = 'in_flight' AND ts >= ? THEN reserved_nd
		          WHEN usage_source IN ('exact','estimated') THEN cost_nd
		          ELSE 0 END
		   ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN day_bucket = ? THEN
		     CASE WHEN usage_source = 'in_flight' AND ts >= ? THEN reserved_nd
		          WHEN usage_source IN ('exact','estimated') THEN cost_nd
		          ELSE 0 END
		   ELSE 0 END), 0)
		 FROM api_calls
		 WHERE blocked_reason IS NULL AND (session_id = ? OR day_bucket = ?)`,
		p.SessionID, staleCutoff, p.DayBucket, staleCutoff, p.SessionID, p.DayBucket,
	).Scan(&sessionUsed, &dayUsed)
	if err != nil {
		return nil, err
	}

	reason := ""
	switch {
	case p.MaxPromptND > 0 && p.EstCostND > p.MaxPromptND:
		reason = "budget_prompt_exceeded"
	case p.MaxSessionND > 0 && sessionUsed+p.EstCostND > p.MaxSessionND:
		reason = "budget_session_exceeded"
	case p.MaxDayND > 0 && dayUsed+p.EstCostND > p.MaxDayND:
		reason = "budget_day_exceeded"
	}

	streamInt := 0
	if p.IsStream {
		streamInt = 1
	}

	if reason != "" {
		_, err = conn.ExecContext(ctx,
			`INSERT INTO api_calls(id, session_id, day_bucket, ts, provider, model, endpoint_path, request_sha256,
			                       http_status, is_stream, reserved_nd, cost_nd, usage_source, pricing_source,
			                       pricing_version, duration_ms, blocked_reason)
			 VALUES(?, ?, ?, ?, ?, ?, ?, ?, 429, ?, ?, 0, 'blocked', ?, ?, 0, ?)`,
			p.CallID, p.SessionID, p.DayBucket, p.TS, p.Provider, p.Model, p.EndpointPath, p.RequestSHA256,
			streamInt, p.EstCostND, p.PricingSource, p.PricingVersion, reason,
		)
		if err != nil {
			return nil, err
		}
		_, _ = conn.ExecContext(ctx, `UPDATE sessions SET breaker_state='budget_trip' WHERE id=?`, p.SessionID)
		if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
			return nil, err
		}
		committed = true
		return &ReserveResult{
			Allowed:        false,
			Reason:         reason,
			SessionUsedND:  sessionUsed,
			DayUsedND:      dayUsed,
			PriorSessionND: sessionUsed,
			PriorDayND:     dayUsed,
		}, nil
	}

	_, err = conn.ExecContext(ctx,
		`INSERT INTO api_calls(id, session_id, day_bucket, ts, provider, model, endpoint_path, request_sha256,
		                       http_status, is_stream, reserved_nd, cost_nd, usage_source, pricing_source,
		                       pricing_version, duration_ms, blocked_reason)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, 0, 'in_flight', ?, ?, 0, NULL)`,
		p.CallID, p.SessionID, p.DayBucket, p.TS, p.Provider, p.Model, p.EndpointPath, p.RequestSHA256,
		streamInt, p.EstCostND, p.PricingSource, p.PricingVersion,
	)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return nil, err
	}
	committed = true
	return &ReserveResult{
		Allowed:        true,
		SessionUsedND:  sessionUsed + p.EstCostND,
		DayUsedND:      dayUsed + p.EstCostND,
		PriorSessionND: sessionUsed,
		PriorDayND:     dayUsed,
	}, nil
}

// RecordBlockedCall inserts a blocked request row (e.g. loop_detected or unknown_model).
func (s *Store) RecordBlockedCall(c APICall, breakerState string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	streamInt := 0
	if c.IsStream {
		streamInt = 1
	}
	_, err = tx.Exec(
		`INSERT INTO api_calls(id, session_id, day_bucket, ts, provider, model, endpoint_path, request_sha256,
		                       http_status, is_stream, reserved_nd, cost_nd, usage_source, pricing_source,
		                       pricing_version, duration_ms, blocked_reason)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 'blocked', ?, ?, ?, ?)`,
		c.ID, c.SessionID, c.DayBucket, c.TS, c.Provider, c.Model, c.EndpointPath, c.RequestSHA256,
		c.HTTPStatus, streamInt, c.ReservedND, c.PricingSource, c.PricingVersion, c.DurationMS, c.BlockedReason,
	)
	if err != nil {
		return err
	}
	if breakerState != "" {
		if _, err := tx.Exec(`UPDATE sessions SET breaker_state=? WHERE id=?`, breakerState, c.SessionID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ReconcileCall replaces an in_flight reservation with final token usage and cost.
func (s *Store) ReconcileCall(r ReconcileParams) (int64, int64, int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback()

	var ttfb any
	if r.HasTTFB {
		ttfb = r.TTFBMS
	}
	_, err = tx.Exec(
		`UPDATE api_calls
		 SET model=?, http_status=?, input_tokens=?, output_tokens=?, cache_read_tokens=?,
		     cache_write_tokens=?, reasoning_tokens=?, cost_nd=?, usage_source=?,
		     pricing_source=?, pricing_version=?, duration_ms=?, ttfb_ms=?
		 WHERE id=?`,
		r.Model, r.HTTPStatus, r.InputTokens, r.OutputTokens, r.CacheReadTokens,
		r.CacheWriteTokens, r.ReasoningTokens, r.CostND, r.UsageSource,
		r.PricingSource, r.PricingVersion, r.DurationMS, ttfb, r.CallID,
	)
	if err != nil {
		return 0, 0, 0, err
	}

	var dayBucket string
	if err := tx.QueryRow(`SELECT day_bucket FROM api_calls WHERE id=?`, r.CallID).Scan(&dayBucket); err != nil {
		return 0, 0, 0, err
	}

	var sessionTotal, totalCalls, dayTotal int64
	if err := tx.QueryRow(
		`SELECT
		   COALESCE(SUM(CASE WHEN session_id = ? THEN cost_nd ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN session_id = ? THEN 1 ELSE 0 END), 0),
		   COALESCE(SUM(CASE WHEN day_bucket = ? THEN cost_nd ELSE 0 END), 0)
		 FROM api_calls
		 WHERE blocked_reason IS NULL AND usage_source IN ('exact','estimated')
		   AND (session_id = ? OR day_bucket = ?)`,
		r.SessionID, r.SessionID, dayBucket, r.SessionID, dayBucket,
	).Scan(&sessionTotal, &totalCalls, &dayTotal); err != nil {
		return 0, 0, 0, err
	}
	if _, err := tx.Exec(`UPDATE sessions SET total_cost_nd=?, total_calls=? WHERE id=?`, sessionTotal, totalCalls, r.SessionID); err != nil {
		return 0, 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, 0, err
	}
	return sessionTotal, dayTotal, totalCalls, nil
}

// ReleaseInFlight clears a reservation that never reached upstream (e.g. local dial error).
func (s *Store) ReleaseInFlight(callID string, httpStatus int, durationMS int64) error {
	_, err := s.db.Exec(
		`UPDATE api_calls SET http_status=?, cost_nd=0, usage_source='error', duration_ms=? WHERE id=? AND usage_source='in_flight'`,
		httpStatus, durationMS, callID,
	)
	return err
}

// CurrentTotals returns committed + non-stale in-flight spend for session & day.
func (s *Store) CurrentTotals(sessionID, dayBucket string) (sessionND int64, dayND int64, err error) {
	staleCutoff := time.Now().UTC().Add(-staleInFlightAge).Format(time.RFC3339Nano)
	err = s.db.QueryRow(
		`SELECT COALESCE(SUM(CASE
			WHEN usage_source = 'in_flight' AND ts >= ? THEN reserved_nd
			WHEN usage_source IN ('exact','estimated') THEN cost_nd
			ELSE 0 END), 0)
		 FROM api_calls WHERE session_id=? AND blocked_reason IS NULL`,
		staleCutoff, sessionID,
	).Scan(&sessionND)
	if err != nil {
		return 0, 0, err
	}
	err = s.db.QueryRow(
		`SELECT COALESCE(SUM(CASE
			WHEN usage_source = 'in_flight' AND ts >= ? THEN reserved_nd
			WHEN usage_source IN ('exact','estimated') THEN cost_nd
			ELSE 0 END), 0)
		 FROM api_calls WHERE day_bucket=? AND blocked_reason IS NULL`,
		staleCutoff, dayBucket,
	).Scan(&dayND)
	return sessionND, dayND, err
}

// CountRecentHash returns how many calls in sessionID share reqHash since sinceTS.
func (s *Store) CountRecentHash(sessionID, reqHash, sinceTS string) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM api_calls WHERE session_id=? AND request_sha256=? AND ts>=?`,
		sessionID, reqHash, sinceTS,
	).Scan(&n)
	return n, err
}

// CountRecentCalls returns how many non-blocked calls occurred in sessionID since sinceTS.
func (s *Store) CountRecentCalls(sessionID, sinceTS string) (int, error) {
	var n int
	err := s.db.QueryRow(
		`SELECT COUNT(*) FROM api_calls WHERE session_id=? AND ts>=? AND blocked_reason IS NULL`,
		sessionID, sinceTS,
	).Scan(&n)
	return n, err
}

// SpendSummary aggregates usage, spend, and breaker events matching filter.
func (s *Store) SpendSummary(f SpendFilter) (*SpendReport, error) {
	where := "WHERE 1=1"
	var args []any
	if f.SessionID != "" {
		where += " AND session_id = ?"
		args = append(args, f.SessionID)
	}
	if f.DayBucket != "" {
		where += " AND day_bucket = ?"
		args = append(args, f.DayBucket)
	}
	if f.SinceTS != "" {
		where += " AND ts >= ?"
		args = append(args, f.SinceTS)
	}

	rep := &SpendReport{}
	rows, err := s.db.Query(
		`SELECT provider, model, COUNT(*),
		        COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
		        COALESCE(SUM(cache_read_tokens),0), COALESCE(SUM(cache_write_tokens),0),
		        COALESCE(SUM(reasoning_tokens),0), COALESCE(SUM(cost_nd),0),
		        SUM(CASE WHEN usage_source='estimated' THEN 1 ELSE 0 END),
		        SUM(CASE WHEN pricing_source='fallback' THEN 1 ELSE 0 END)
		 FROM api_calls `+where+` AND blocked_reason IS NULL AND usage_source IN ('exact','estimated')
		 GROUP BY provider, model
		 ORDER BY SUM(cost_nd) DESC`, args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b SpendBreakdown
		if err := rows.Scan(&b.Provider, &b.Model, &b.Calls, &b.InputTokens, &b.OutputTokens,
			&b.CacheReadTokens, &b.CacheWriteTokens, &b.ReasoningTokens, &b.CostND,
			&b.EstimatedCalls, &b.FallbackCalls); err != nil {
			return nil, err
		}
		rep.TotalCalls += b.Calls
		rep.InputTokens += b.InputTokens
		rep.OutputTokens += b.OutputTokens
		rep.CacheReadTokens += b.CacheReadTokens
		rep.CacheWriteTokens += b.CacheWriteTokens
		rep.ReasoningTokens += b.ReasoningTokens
		rep.TotalCostND += b.CostND
		rep.EstimatedCalls += b.EstimatedCalls
		rep.FallbackCalls += b.FallbackCalls
		rep.Breakdown = append(rep.Breakdown, b)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	bRows, err := s.db.Query(
		`SELECT id, session_id, day_bucket, ts, provider, model, endpoint_path, request_sha256,
		        http_status, is_stream, reserved_nd, cost_nd, usage_source, pricing_source,
		        pricing_version, duration_ms, blocked_reason
		 FROM api_calls `+where+` AND blocked_reason IS NOT NULL
		 ORDER BY ts DESC LIMIT 50`, args...,
	)
	if err != nil {
		return nil, err
	}
	defer bRows.Close()
	for bRows.Next() {
		var c APICall
		var streamInt int
		if err := bRows.Scan(&c.ID, &c.SessionID, &c.DayBucket, &c.TS, &c.Provider, &c.Model,
			&c.EndpointPath, &c.RequestSHA256, &c.HTTPStatus, &streamInt, &c.ReservedND,
			&c.CostND, &c.UsageSource, &c.PricingSource, &c.PricingVersion, &c.DurationMS,
			&c.BlockedReason); err != nil {
			return nil, err
		}
		c.IsStream = streamInt == 1
		rep.BreakerEvents = append(rep.BreakerEvents, c)
		rep.BlockedCalls++
	}
	return rep, bRows.Err()
}

// ListAPICalls returns detailed api_calls rows matching filter (used by audit).
func (s *Store) ListAPICalls(f SpendFilter) ([]APICall, error) {
	where := "WHERE blocked_reason IS NULL AND usage_source IN ('exact','estimated')"
	var args []any
	if f.SessionID != "" {
		where += " AND session_id = ?"
		args = append(args, f.SessionID)
	}
	if f.DayBucket != "" {
		where += " AND day_bucket = ?"
		args = append(args, f.DayBucket)
	}
	if f.SinceTS != "" {
		where += " AND ts >= ?"
		args = append(args, f.SinceTS)
	}
	rows, err := s.db.Query(
		`SELECT id, session_id, day_bucket, ts, provider, model, endpoint_path, request_sha256,
		        http_status, is_stream, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
		        reasoning_tokens, reserved_nd, cost_nd, usage_source, pricing_source, pricing_version,
		        duration_ms, ttfb_ms, blocked_reason
		 FROM api_calls `+where+` ORDER BY ts ASC`, args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []APICall
	for rows.Next() {
		var c APICall
		var streamInt int
		if err := rows.Scan(&c.ID, &c.SessionID, &c.DayBucket, &c.TS, &c.Provider, &c.Model,
			&c.EndpointPath, &c.RequestSHA256, &c.HTTPStatus, &streamInt, &c.InputTokens,
			&c.OutputTokens, &c.CacheReadTokens, &c.CacheWriteTokens, &c.ReasoningTokens,
			&c.ReservedND, &c.CostND, &c.UsageSource, &c.PricingSource, &c.PricingVersion,
			&c.DurationMS, &c.TTFBMS, &c.BlockedReason); err != nil {
			return nil, err
		}
		c.IsStream = streamInt == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

// CreateSnapshot persists a snapshot and all of its file manifest entries atomically.
func (s *Store) CreateSnapshot(snap Snapshot, files []SnapshotFile) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	keepInt := 0
	if snap.Keep {
		keepInt = 1
	}
	_, err = tx.Exec(
		`INSERT INTO snapshots(id, repo_hash, repo_path, session_id, trigger, cow_backend, storage_path,
		                       tree_sha256, file_count, apparent_bytes, created_at, keep, status)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		snap.ID, snap.RepoHash, snap.RepoPath, snap.SessionID, snap.Trigger, snap.CowBackend,
		snap.StoragePath, snap.TreeSHA256, snap.FileCount, snap.ApparentBytes, snap.CreatedAt,
		keepInt, snap.Status,
	)
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(
		`INSERT INTO snapshot_files(snapshot_id, rel_path, entry_type, sha256, symlink_target, size_bytes, mode, mtime_unix_ns)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
	)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, f := range files {
		var shaVal, symVal any
		if f.SHA256 != "" {
			shaVal = f.SHA256
		}
		if f.SymlinkTarget != "" {
			symVal = f.SymlinkTarget
		}
		if _, err := stmt.Exec(snap.ID, f.RelPath, f.EntryType, shaVal, symVal, f.SizeBytes, int64(f.Mode), f.MtimeUnixNS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetSnapshot fetches a snapshot row by ID (or unique prefix match).
func (s *Store) GetSnapshot(idOrPrefix string) (*Snapshot, error) {
	var snap Snapshot
	var keepInt int
	err := s.db.QueryRow(
		`SELECT s.id, s.repo_hash, s.repo_path, s.session_id, s.trigger, s.cow_backend, s.storage_path,
		        s.tree_sha256, s.file_count, s.apparent_bytes, s.created_at, s.keep, s.status,
		        COALESCE((SELECT total_cost_nd FROM sessions WHERE id = s.session_id), 0)
		 FROM snapshots s WHERE s.id = ?`, idOrPrefix,
	).Scan(
		&snap.ID, &snap.RepoHash, &snap.RepoPath, &snap.SessionID, &snap.Trigger, &snap.CowBackend,
		&snap.StoragePath, &snap.TreeSHA256, &snap.FileCount, &snap.ApparentBytes, &snap.CreatedAt,
		&keepInt, &snap.Status, &snap.SessionCostND,
	)
	if err == sql.ErrNoRows && len(idOrPrefix) >= 4 {
		rows, qerr := s.db.Query(
			`SELECT s.id, s.repo_hash, s.repo_path, s.session_id, s.trigger, s.cow_backend, s.storage_path,
			        s.tree_sha256, s.file_count, s.apparent_bytes, s.created_at, s.keep, s.status,
			        COALESCE((SELECT total_cost_nd FROM sessions WHERE id = s.session_id), 0)
			 FROM snapshots s WHERE s.id LIKE ? LIMIT 2`, idOrPrefix+"%",
		)
		if qerr != nil {
			return nil, qerr
		}
		defer rows.Close()
		var matches []Snapshot
		for rows.Next() {
			var ms Snapshot
			var mk int
			if err := rows.Scan(&ms.ID, &ms.RepoHash, &ms.RepoPath, &ms.SessionID, &ms.Trigger, &ms.CowBackend,
				&ms.StoragePath, &ms.TreeSHA256, &ms.FileCount, &ms.ApparentBytes, &ms.CreatedAt,
				&mk, &ms.Status, &ms.SessionCostND); err != nil {
				return nil, err
			}
			ms.Keep = mk == 1
			matches = append(matches, ms)
		}
		if len(matches) == 1 {
			return &matches[0], nil
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("ambiguous snapshot prefix %q", idOrPrefix)
		}
	}
	if err != nil {
		return nil, err
	}
	snap.Keep = keepInt == 1
	return &snap, nil
}

// GetSnapshotFiles returns all manifest entries for snapshotID ordered by rel_path.
func (s *Store) GetSnapshotFiles(snapshotID string) ([]SnapshotFile, error) {
	rows, err := s.db.Query(
		`SELECT snapshot_id, rel_path, entry_type, COALESCE(sha256,''), COALESCE(symlink_target,''),
		        size_bytes, mode, mtime_unix_ns
		 FROM snapshot_files WHERE snapshot_id=? ORDER BY rel_path ASC`, snapshotID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SnapshotFile
	for rows.Next() {
		var f SnapshotFile
		var mode int64
		if err := rows.Scan(&f.SnapshotID, &f.RelPath, &f.EntryType, &f.SHA256, &f.SymlinkTarget,
			&f.SizeBytes, &mode, &f.MtimeUnixNS); err != nil {
			return nil, err
		}
		f.Mode = uint32(mode)
		out = append(out, f)
	}
	return out, rows.Err()
}

// LatestSnapshot returns the most recent ready snapshot for repoHash.
func (s *Store) LatestSnapshot(repoHash string, excludePreUndo bool) (*Snapshot, error) {
	q := `SELECT s.id, s.repo_hash, s.repo_path, s.session_id, s.trigger, s.cow_backend, s.storage_path,
	             s.tree_sha256, s.file_count, s.apparent_bytes, s.created_at, s.keep, s.status,
	             COALESCE((SELECT total_cost_nd FROM sessions WHERE id = s.session_id), 0)
	      FROM snapshots s WHERE s.repo_hash=? AND s.status='ready'`
	if excludePreUndo {
		q += ` AND s.trigger != 'pre-undo'`
	}
	q += ` ORDER BY s.created_at DESC LIMIT 1`

	var snap Snapshot
	var keepInt int
	err := s.db.QueryRow(q, repoHash).Scan(
		&snap.ID, &snap.RepoHash, &snap.RepoPath, &snap.SessionID, &snap.Trigger, &snap.CowBackend,
		&snap.StoragePath, &snap.TreeSHA256, &snap.FileCount, &snap.ApparentBytes, &snap.CreatedAt,
		&keepInt, &snap.Status, &snap.SessionCostND,
	)
	if err != nil {
		return nil, err
	}
	snap.Keep = keepInt == 1
	return &snap, nil
}

// ListSnapshots lists snapshots for a repoHash (or all repos if repoHash == "").
func (s *Store) ListSnapshots(repoHash string, limit int) ([]Snapshot, error) {
	q := `SELECT s.id, s.repo_hash, s.repo_path, s.session_id, s.trigger, s.cow_backend, s.storage_path,
	             s.tree_sha256, s.file_count, s.apparent_bytes, s.created_at, s.keep, s.status,
	             COALESCE((SELECT total_cost_nd FROM sessions WHERE id = s.session_id), 0)
	      FROM snapshots s WHERE s.status != 'pruned'`
	var args []any
	if repoHash != "" {
		q += ` AND s.repo_hash = ?`
		args = append(args, repoHash)
	}
	q += ` ORDER BY s.created_at DESC`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Snapshot
	for rows.Next() {
		var snap Snapshot
		var keepInt int
		if err := rows.Scan(&snap.ID, &snap.RepoHash, &snap.RepoPath, &snap.SessionID, &snap.Trigger, &snap.CowBackend,
			&snap.StoragePath, &snap.TreeSHA256, &snap.FileCount, &snap.ApparentBytes, &snap.CreatedAt,
			&keepInt, &snap.Status, &snap.SessionCostND); err != nil {
			return nil, err
		}
		snap.Keep = keepInt == 1
		out = append(out, snap)
	}
	return out, rows.Err()
}

// UpdateSnapshotStatus updates status (ready|corrupt|pruned).
func (s *Store) UpdateSnapshotStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE snapshots SET status=? WHERE id=?`, status, id)
	return err
}

// DeleteSnapshot deletes a snapshot and cascades snapshot_files.
func (s *Store) DeleteSnapshot(id string) error {
	_, err := s.db.Exec(`DELETE FROM snapshots WHERE id=?`, id)
	return err
}

// AllReferencedCASSHAs returns all SHA-256 hashes referenced by non-pruned CAS snapshots.
func (s *Store) AllReferencedCASSHAs() (map[string]struct{}, error) {
	rows, err := s.db.Query(
		`SELECT DISTINCT sf.sha256
		 FROM snapshot_files sf
		 JOIN snapshots s ON s.id = sf.snapshot_id
		 WHERE s.cow_backend = 'cas' AND s.status != 'pruned' AND sf.entry_type = 'file' AND sf.sha256 IS NOT NULL`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out[sha] = struct{}{}
	}
	return out, rows.Err()
}

// LinkSessionSnapshot sets pre_snapshot_id on a session.
func (s *Store) LinkSessionSnapshot(sessionID, snapshotID string) error {
	_, err := s.db.Exec(`UPDATE sessions SET pre_snapshot_id=? WHERE id=?`, snapshotID, sessionID)
	return err
}
