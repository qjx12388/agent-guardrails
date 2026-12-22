package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MaxMigrationVersion is the highest SQLite schema migration version known to this binary.
const MaxMigrationVersion = 5

// MaxRetainedBackups is the number of newest pre-migration backups kept automatically.
const MaxRetainedBackups = 3

// DowngradeError indicates an on-disk database uses a newer schema version than this binary supports.
type DowngradeError struct {
	DBVersion  int
	MaxVersion int
	DBPath     string
}

func (e *DowngradeError) Error() string {
	return fmt.Sprintf(
		"database %s uses newer schema version v%d (this aguard binary supports up to v%d); refusing to open or mutate — upgrade aguard to continue",
		e.DBPath, e.DBVersion, e.MaxVersion,
	)
}

// Migration describes one immutable, checksummed SQLite schema migration.
type Migration struct {
	Version int
	Name    string
	// CanonicalSQL is hashed with SHA-256 to form the immutable migration checksum.
	CanonicalSQL string
	Apply        func(tx *sql.Tx) error
}

// Checksum returns the immutable SHA-256 hex digest of the migration definition.
func (m Migration) Checksum() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("v%d:%s\n%s", m.Version, m.Name, m.CanonicalSQL)))
	return hex.EncodeToString(sum[:])
}

// AppliedMigration reports one row in schema_migrations.
type AppliedMigration struct {
	Version   int    `json:"version"`
	AppliedAt string `json:"applied_at"`
	Checksum  string `json:"checksum"`
}

// BackupInfo describes a pre-migration or manual SQLite backup file.
type BackupInfo struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   string `json:"mod_time"`
}

// MigrationStatusReport is returned by Store.MigrationStatus() and `aguard db status`.
type MigrationStatusReport struct {
	SchemaVersion      string             `json:"schema_version"`
	DBPath             string             `json:"db_path"`
	CurrentVersion     int                `json:"current_version"`
	UserVersion        int                `json:"user_version"`
	MaxVersion         int                `json:"max_version"`
	JournalMode        string             `json:"journal_mode"`
	PendingVersions    []int              `json:"pending_versions"`
	AppliedMigrations  []AppliedMigration `json:"applied_migrations"`
	Backups            []BackupInfo       `json:"backups"`
	IntegrityCheckHint string             `json:"integrity_check_hint,omitempty"`
}

// ChecksumIssue describes a migration checksum anomaly detected by Verify().
type ChecksumIssue struct {
	Version  int    `json:"version"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Message  string `json:"message"`
}

// VerifyReport is returned by Store.Verify() and `aguard db verify`.
type VerifyReport struct {
	SchemaVersion    string          `json:"schema_version"`
	DBPath           string          `json:"db_path"`
	OK               bool            `json:"ok"`
	CurrentVersion   int             `json:"current_version"`
	UserVersion      int             `json:"user_version"`
	IntegrityCheck   string          `json:"integrity_check"`
	ForeignKeyErrors []string        `json:"foreign_key_errors"`
	ChecksumIssues   []ChecksumIssue `json:"checksum_issues"`
	LegacyUnhashed   []int           `json:"legacy_unhashed_versions,omitempty"`
}

// SyncCallRow carries strict allowlisted metadata for `aguard sync` (never repo_path or command_name).
type SyncCallRow struct {
	SessionID        string
	RepoHash         string
	TS               string
	Provider         string
	Model            string
	RequestedModel   string
	RoutedReason     string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	CostND           int64
	UsageSource      string
	PricingSource    string
	PricingVersion   string
	BreakerState     string
	BlockedReason    string
}

var migrations = []Migration{
	{
		Version: 1,
		Name:    "core_ledger_and_snapshots",
		CanonicalSQL: strings.Join([]string{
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
		}, "\n"),
	},
	{
		Version: 2,
		Name:    "canary_tables",
		CanonicalSQL: strings.Join([]string{
			`CREATE TABLE IF NOT EXISTS canary_runs (
			id            TEXT    PRIMARY KEY,
			suite_name    TEXT    NOT NULL DEFAULT '',
			suite_sha256  TEXT    NOT NULL,
			model         TEXT    NOT NULL,
			models_json   TEXT    NOT NULL DEFAULT '[]',
			git_sha       TEXT    NOT NULL DEFAULT '',
			pass_count    INTEGER NOT NULL DEFAULT 0,
			fail_count    INTEGER NOT NULL DEFAULT 0,
			skipped_count INTEGER NOT NULL DEFAULT 0,
			budget_hit    INTEGER NOT NULL DEFAULT 0,
			cost_nd       INTEGER NOT NULL DEFAULT 0,
			duration_ms   INTEGER NOT NULL DEFAULT 0,
			status        TEXT    NOT NULL DEFAULT 'passed',
			created_at    TEXT    NOT NULL
		);`,
			`CREATE INDEX IF NOT EXISTS idx_canary_runs_ts ON canary_runs(created_at DESC);`,
			`CREATE TABLE IF NOT EXISTS canary_case_results (
			id              TEXT    PRIMARY KEY,
			run_id          TEXT    NOT NULL,
			case_id         TEXT    NOT NULL,
			model           TEXT    NOT NULL,
			exec_mode       TEXT    NOT NULL,
			trials_run      INTEGER NOT NULL DEFAULT 0,
			trials_passed   INTEGER NOT NULL DEFAULT 0,
			pass_rate       REAL    NOT NULL DEFAULT 0,
			pass_rate_min   REAL    NOT NULL DEFAULT 1,
			passed          INTEGER NOT NULL DEFAULT 0,
			cost_nd         INTEGER NOT NULL DEFAULT 0,
			calls           INTEGER NOT NULL DEFAULT 0,
			input_tokens    INTEGER NOT NULL DEFAULT 0,
			output_tokens   INTEGER NOT NULL DEFAULT 0,
			duration_ms     INTEGER NOT NULL DEFAULT 0,
			assertions_json TEXT    NOT NULL DEFAULT '[]',
			error_message   TEXT    NOT NULL DEFAULT '',
			files_touched   TEXT    NOT NULL DEFAULT '[]',
			FOREIGN KEY (run_id) REFERENCES canary_runs(id) ON DELETE CASCADE
		);`,
			`CREATE INDEX IF NOT EXISTS idx_canary_case_results_run ON canary_case_results(run_id, case_id, model);`,
		}, "\n"),
	},
	{
		Version: 3,
		Name:    "stat_cache_and_pricing_verification",
		CanonicalSQL: strings.Join([]string{
			`CREATE TABLE IF NOT EXISTS stat_cache (
			repo_hash     TEXT    NOT NULL,
			rel_path      TEXT    NOT NULL,
			dev           INTEGER NOT NULL,
			ino           INTEGER NOT NULL,
			size_bytes    INTEGER NOT NULL,
			mtime_unix_ns INTEGER NOT NULL,
			mode          INTEGER NOT NULL,
			sha256        TEXT    NOT NULL,
			updated_at    TEXT    NOT NULL,
			PRIMARY KEY (repo_hash, rel_path)
		);`,
			`ALTER TABLE pricing_versions ADD COLUMN sig_verified INTEGER NOT NULL DEFAULT 0;`,
			`ALTER TABLE pricing_versions ADD COLUMN key_id TEXT NOT NULL DEFAULT '';`,
			`ALTER TABLE pricing_versions ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';`,
		}, "\n"),
		Apply: func(tx *sql.Tx) error {
			if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS stat_cache (
				repo_hash     TEXT    NOT NULL,
				rel_path      TEXT    NOT NULL,
				dev           INTEGER NOT NULL,
				ino           INTEGER NOT NULL,
				size_bytes    INTEGER NOT NULL,
				mtime_unix_ns INTEGER NOT NULL,
				mode          INTEGER NOT NULL,
				sha256        TEXT    NOT NULL,
				updated_at    TEXT    NOT NULL,
				PRIMARY KEY (repo_hash, rel_path)
			);`); err != nil {
				return err
			}
			cols, err := txTableColumns(tx, "pricing_versions")
			if err != nil {
				return fmt.Errorf("inspect pricing_versions columns: %w", err)
			}
			for _, add := range []struct {
				name string
				sql  string
			}{
				{"sig_verified", `ALTER TABLE pricing_versions ADD COLUMN sig_verified INTEGER NOT NULL DEFAULT 0;`},
				{"key_id", `ALTER TABLE pricing_versions ADD COLUMN key_id TEXT NOT NULL DEFAULT '';`},
				{"sha256", `ALTER TABLE pricing_versions ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';`},
			} {
				if !cols[add.name] {
					if _, err := tx.Exec(add.sql); err != nil {
						return err
					}
				}
			}
			return nil
		},
	},
	{
		Version: 4,
		Name:    "model_routing_and_policy_bundles",
		CanonicalSQL: strings.Join([]string{
			`ALTER TABLE api_calls ADD COLUMN requested_model TEXT NOT NULL DEFAULT '';`,
			`ALTER TABLE api_calls ADD COLUMN routed_reason TEXT;`,
			`CREATE TABLE IF NOT EXISTS policy_bundles (
		bundle_id    TEXT    PRIMARY KEY,
		version      TEXT    NOT NULL,
		source_path  TEXT    NOT NULL,
		sha256       TEXT    NOT NULL,
		sig_verified INTEGER NOT NULL DEFAULT 0,
		key_id       TEXT    NOT NULL DEFAULT '',
		applied_at   TEXT    NOT NULL
	);`,
		}, "\n"),
		Apply: func(tx *sql.Tx) error {
			cols, err := txTableColumns(tx, "api_calls")
			if err != nil {
				return fmt.Errorf("inspect api_calls columns: %w", err)
			}
			if !cols["requested_model"] {
				if _, err := tx.Exec(`ALTER TABLE api_calls ADD COLUMN requested_model TEXT NOT NULL DEFAULT '';`); err != nil {
					return err
				}
			}
			if !cols["routed_reason"] {
				if _, err := tx.Exec(`ALTER TABLE api_calls ADD COLUMN routed_reason TEXT;`); err != nil {
					return err
				}
			}
			_, err = tx.Exec(`CREATE TABLE IF NOT EXISTS policy_bundles (
		bundle_id    TEXT    PRIMARY KEY,
		version      TEXT    NOT NULL,
		source_path  TEXT    NOT NULL,
		sha256       TEXT    NOT NULL,
		sig_verified INTEGER NOT NULL DEFAULT 0,
		key_id       TEXT    NOT NULL DEFAULT '',
		applied_at   TEXT    NOT NULL
	);`)
			return err
		},
	},
	{
		Version:      5,
		Name:         "schema_migrations_checksum",
		CanonicalSQL: `ALTER TABLE schema_migrations ADD COLUMN checksum TEXT NOT NULL DEFAULT '';`,
		Apply: func(tx *sql.Tx) error {
			cols, err := txTableColumns(tx, "schema_migrations")
			if err != nil {
				return fmt.Errorf("inspect schema_migrations columns: %w", err)
			}
			if !cols["checksum"] {
				if _, err := tx.Exec(`ALTER TABLE schema_migrations ADD COLUMN checksum TEXT NOT NULL DEFAULT '';`); err != nil {
					return err
				}
			}
			return nil
		},
	},
}

func execSQLStatements(tx *sql.Tx, canonical string) error {
	stmts := strings.Split(canonical, ";\n")
	for _, stmt := range stmts {
		s := strings.TrimSpace(stmt)
		if s == "" {
			continue
		}
		if !strings.HasSuffix(s, ";") {
			s += ";"
		}
		if _, err := tx.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

// MigrationRegistry returns a copy of the ordered migrations slice.
func MigrationRegistry() []Migration {
	cp := make([]Migration, len(migrations))
	copy(cp, migrations)
	return cp
}

// MigrationChecksum returns the expected SHA-256 checksum for a known migration version.
func MigrationChecksum(version int) (string, bool) {
	for _, m := range migrations {
		if m.Version == version {
			return m.Checksum(), true
		}
	}
	return "", false
}

// checkDowngradeReadOnly inspects an existing SQLite file strictly in read-only mode
// BEFORE any WAL/pragma/DDL mutation occurs.
func checkDowngradeReadOnly(dbPath string) (dbVersion int, err error) {
	info, statErr := os.Stat(dbPath)
	if statErr != nil || info.Size() == 0 {
		return 0, nil
	}
	roDSN := fmt.Sprintf("file:%s?mode=ro", dbPath)
	ro, openErr := sql.Open("sqlite", roDSN)
	if openErr != nil {
		return 0, nil
	}
	defer ro.Close()
	ro.SetMaxOpenConns(1)

	var userVer int
	if err := ro.QueryRow("PRAGMA user_version;").Scan(&userVer); err == nil && userVer > dbVersion {
		dbVersion = userVer
	}
	var migTable int
	if err := ro.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&migTable); err == nil && migTable > 0 {
		var maxVer int
		if err := ro.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&maxVer); err == nil && maxVer > dbVersion {
			dbVersion = maxVer
		}
	}
	if dbVersion > MaxMigrationVersion {
		return dbVersion, &DowngradeError{
			DBVersion:  dbVersion,
			MaxVersion: MaxMigrationVersion,
			DBPath:     dbPath,
		}
	}
	return dbVersion, nil
}

func txTableColumns(tx *sql.Tx, table string) (map[string]bool, error) {
	rows, err := tx.Query("PRAGMA table_info(" + table + ");")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

func (s *Store) migrate() error {
	// Ensure schema_migrations exists without mutating any pre-existing history.
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		applied_at TEXT    NOT NULL
	);`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	var maxApplied int
	if err := s.db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&maxApplied); err != nil {
		return fmt.Errorf("read schema_migrations version: %w", err)
	}
	userVer, err := s.UserVersion()
	if err != nil {
		return fmt.Errorf("read PRAGMA user_version: %w", err)
	}
	fromVersion := maxApplied
	if userVer > fromVersion {
		fromVersion = userVer
	}
	if fromVersion > MaxMigrationVersion {
		return &DowngradeError{
			DBVersion:  fromVersion,
			MaxVersion: MaxMigrationVersion,
			DBPath:     s.path,
		}
	}

	// Load already-applied versions so out-of-order / partial states are skipped safely.
	applied := make(map[int]bool)
	rows, err := s.db.Query("SELECT version FROM schema_migrations")
	if err != nil {
		return err
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			_ = rows.Close()
			return err
		}
		applied[v] = true
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	var pending []Migration
	for _, m := range migrations {
		if !applied[m.Version] {
			pending = append(pending, m)
		}
	}

	if len(pending) == 0 {
		// Keep PRAGMA user_version synced with schema_migrations (e.g., upgraded DBs).
		if userVer != maxApplied {
			if _, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d;", maxApplied)); err != nil {
				return fmt.Errorf("sync PRAGMA user_version: %w", err)
			}
		}
		return nil
	}

	// Pre-migration atomic backup ONLY when upgrading an existing database (never .bak-v0).
	if fromVersion > 0 && fromVersion < MaxMigrationVersion {
		bakPath := fmt.Sprintf("%s.bak-v%d", s.path, fromVersion)
		if _, _, err := s.backupAtomic(bakPath, true); err != nil {
			return fmt.Errorf("pre-migration backup failed: %w", err)
		}
	}

	var newlyApplied []Migration
	for _, m := range pending {
		if err := s.applyMigration(m); err != nil {
			return err
		}
		newlyApplied = append(newlyApplied, m)
	}

	// Stamp SHA-256 checksums for migrations applied in THIS batch once v5 has ensured
	// the checksum column exists, without ever rewriting pre-existing v1..v4 history rows.
	if cols, err := s.tableColumns("schema_migrations"); err == nil && cols["checksum"] {
		for _, m := range newlyApplied {
			if _, err := s.db.Exec(
				"UPDATE schema_migrations SET checksum = ? WHERE version = ? AND checksum = ''",
				m.Checksum(), m.Version,
			); err != nil {
				return fmt.Errorf("record checksum for newly applied v%d: %w", m.Version, err)
			}
		}
	}

	finalVer, err := s.SchemaVersion()
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d;", finalVer)); err != nil {
		return fmt.Errorf("sync PRAGMA user_version=%d: %w", finalVer, err)
	}
	return nil
}

func (s *Store) applyMigration(m Migration) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin migration v%d: %w", m.Version, err)
	}
	defer tx.Rollback()

	if m.Apply != nil {
		if err := m.Apply(tx); err != nil {
			return fmt.Errorf("migrate v%d (%s): %w", m.Version, m.Name, err)
		}
	} else {
		if err := execSQLStatements(tx, m.CanonicalSQL); err != nil {
			return fmt.Errorf("migrate v%d (%s): %w", m.Version, m.Name, err)
		}
	}

	cols, err := txTableColumns(tx, "schema_migrations")
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if cols["checksum"] {
		if _, err := tx.Exec(
			"INSERT INTO schema_migrations(version, applied_at, checksum) VALUES(?, ?, ?)",
			m.Version, now, m.Checksum(),
		); err != nil {
			return fmt.Errorf("record migration v%d: %w", m.Version, err)
		}
	} else {
		if _, err := tx.Exec(
			"INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)",
			m.Version, now,
		); err != nil {
			return fmt.Errorf("record migration v%d: %w", m.Version, err)
		}
	}
	return tx.Commit()
}

func escapeSQLiteString(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func (s *Store) backupAtomic(destPath string, prune bool) (string, int64, error) {
	if strings.TrimSpace(destPath) == "" {
		destPath = fmt.Sprintf("%s.bak-v%d-%s", s.path, MaxMigrationVersion, time.Now().UTC().Format("20060102T150405Z"))
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		return "", 0, err
	}
	tmpPath := destPath + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	_ = os.Remove(tmpPath)

	if _, err := s.db.Exec(fmt.Sprintf("VACUUM INTO '%s';", escapeSQLiteString(tmpPath))); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("VACUUM INTO %s: %w", destPath, err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("chmod backup 0600: %w", err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, fmt.Errorf("rename backup into place: %w", err)
	}
	_ = os.Chmod(destPath, 0o600)

	info, err := os.Stat(destPath)
	if err != nil {
		return destPath, 0, err
	}
	if prune {
		_ = PruneBackups(s.path, MaxRetainedBackups)
	}
	return destPath, info.Size(), nil
}

// Backup creates a consistent online SQLite backup via VACUUM INTO with 0600 permissions.
func (s *Store) Backup(outPath string) (string, int64, error) {
	if strings.TrimSpace(outPath) == "" {
		ver, _ := s.SchemaVersion()
		outPath = fmt.Sprintf("%s.bak-v%d-%s", s.path, ver, time.Now().UTC().Format("20060102T150405Z"))
		return s.backupAtomic(outPath, false)
	}
	return s.backupAtomic(outPath, false)
}

// ListBackups lists pre-migration and timestamped backups matching <dbPath>.bak-v*.
func ListBackups(dbPath string) ([]BackupInfo, error) {
	dir := filepath.Dir(dbPath)
	prefix := filepath.Base(dbPath) + ".bak-v"
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	var out []BackupInfo
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || strings.Contains(e.Name(), ".tmp-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupInfo{
			Path:      filepath.Join(dir, e.Name()),
			Name:      e.Name(),
			SizeBytes: info.Size(),
			ModTime:   info.ModTime().UTC().Format(time.RFC3339Nano),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModTime == out[j].ModTime {
			return out[i].Name > out[j].Name
		}
		return out[i].ModTime > out[j].ModTime
	})
	if out == nil {
		out = []BackupInfo{}
	}
	return out, nil
}

// PruneBackups retains the newest keep backups matching <dbPath>.bak-v*.
func PruneBackups(dbPath string, keep int) error {
	if keep < 1 {
		keep = 1
	}
	backups, err := ListBackups(dbPath)
	if err != nil {
		return err
	}
	for i := keep; i < len(backups); i++ {
		_ = os.Remove(backups[i].Path)
	}
	return nil
}

// Path returns the SQLite database file path.
func (s *Store) Path() string { return s.path }

// UserVersion reads SQLite PRAGMA user_version.
func (s *Store) UserVersion() (int, error) {
	var v int
	err := s.db.QueryRow("PRAGMA user_version;").Scan(&v)
	return v, err
}

// MigrationStatus returns current version, pending migrations, and backups.
func (s *Store) MigrationStatus() (*MigrationStatusReport, error) {
	curVer, err := s.SchemaVersion()
	if err != nil {
		return nil, err
	}
	userVer, err := s.UserVersion()
	if err != nil {
		return nil, err
	}
	jm, _ := s.JournalMode()
	cols, err := s.tableColumns("schema_migrations")
	if err != nil {
		return nil, err
	}

	query := "SELECT version, applied_at, '' FROM schema_migrations ORDER BY version ASC"
	if cols["checksum"] {
		query = "SELECT version, applied_at, checksum FROM schema_migrations ORDER BY version ASC"
	}
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	appliedMap := make(map[int]bool)
	appliedList := make([]AppliedMigration, 0, len(migrations))
	for rows.Next() {
		var am AppliedMigration
		if err := rows.Scan(&am.Version, &am.AppliedAt, &am.Checksum); err != nil {
			return nil, err
		}
		appliedMap[am.Version] = true
		appliedList = append(appliedList, am)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	pending := make([]int, 0)
	for _, m := range migrations {
		if !appliedMap[m.Version] {
			pending = append(pending, m.Version)
		}
	}
	backups, err := ListBackups(s.path)
	if err != nil {
		return nil, err
	}
	return &MigrationStatusReport{
		SchemaVersion:     "1",
		DBPath:            s.path,
		CurrentVersion:    curVer,
		UserVersion:       userVer,
		MaxVersion:        MaxMigrationVersion,
		JournalMode:       jm,
		PendingVersions:   pending,
		AppliedMigrations: appliedList,
		Backups:           backups,
	}, nil
}

// Verify runs PRAGMA integrity_check, PRAGMA foreign_key_check, and migration checksum audits.
func (s *Store) Verify() (*VerifyReport, error) {
	curVer, err := s.SchemaVersion()
	if err != nil {
		return nil, err
	}
	userVer, err := s.UserVersion()
	if err != nil {
		return nil, err
	}
	rep := &VerifyReport{
		SchemaVersion:    "1",
		DBPath:           s.path,
		OK:               true,
		CurrentVersion:   curVer,
		UserVersion:      userVer,
		ForeignKeyErrors: []string{},
		ChecksumIssues:   []ChecksumIssue{},
	}

	if err := s.db.QueryRow("PRAGMA integrity_check;").Scan(&rep.IntegrityCheck); err != nil {
		return nil, fmt.Errorf("integrity_check: %w", err)
	}
	if rep.IntegrityCheck != "ok" {
		rep.OK = false
	}

	fkRows, err := s.db.Query("PRAGMA foreign_key_check;")
	if err != nil {
		return nil, fmt.Errorf("foreign_key_check: %w", err)
	}
	for fkRows.Next() {
		var tbl, parent string
		var rowid, fkid sql.NullInt64
		if err := fkRows.Scan(&tbl, &rowid, &parent, &fkid); err == nil {
			rep.ForeignKeyErrors = append(rep.ForeignKeyErrors, fmt.Sprintf("table=%s rowid=%d parent=%s fkid=%d", tbl, rowid.Int64, parent, fkid.Int64))
		}
	}
	_ = fkRows.Close()
	if len(rep.ForeignKeyErrors) > 0 {
		rep.OK = false
	}

	cols, err := s.tableColumns("schema_migrations")
	if err != nil {
		return nil, err
	}
	if !cols["checksum"] {
		rep.OK = false
		rep.ChecksumIssues = append(rep.ChecksumIssues, ChecksumIssue{
			Version: 5,
			Message: "schema_migrations missing checksum column",
		})
	} else {
		rows, err := s.db.Query("SELECT version, checksum FROM schema_migrations ORDER BY version ASC")
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var v int
			var actual string
			if err := rows.Scan(&v, &actual); err != nil {
				_ = rows.Close()
				return nil, err
			}
			expected, known := MigrationChecksum(v)
			if !known {
				rep.OK = false
				rep.ChecksumIssues = append(rep.ChecksumIssues, ChecksumIssue{
					Version: v,
					Actual:  actual,
					Message: fmt.Sprintf("unknown migration version v%d", v),
				})
				continue
			}
			if actual == "" {
				// Pre-v5 historical migrations preserve empty checksum without rewriting history.
				if v <= 4 {
					rep.LegacyUnhashed = append(rep.LegacyUnhashed, v)
					continue
				}
				rep.OK = false
				rep.ChecksumIssues = append(rep.ChecksumIssues, ChecksumIssue{
					Version:  v,
					Expected: expected,
					Actual:   "",
					Message:  fmt.Sprintf("migration v%d missing required checksum", v),
				})
				continue
			}
			if actual != expected {
				rep.OK = false
				rep.ChecksumIssues = append(rep.ChecksumIssues, ChecksumIssue{
					Version:  v,
					Expected: expected,
					Actual:   actual,
					Message:  fmt.Sprintf("migration v%d checksum mismatch", v),
				})
			}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	if userVer != curVer {
		rep.OK = false
		rep.ChecksumIssues = append(rep.ChecksumIssues, ChecksumIssue{
			Version: curVer,
			Message: fmt.Sprintf("PRAGMA user_version (%d) != schema_migrations max version (%d)", userVer, curVer),
		})
	}
	return rep, nil
}

// IsDowngradeError reports whether err is a *DowngradeError.
func IsDowngradeError(err error) bool {
	var de *DowngradeError
	return errors.As(err, &de)
}

// ListAPICallsForSync returns strict allowlisted call metadata joined with session
// repo_hash and breaker_state — explicitly excluding repo_path and command_name.
func (s *Store) ListAPICallsForSync(sinceTS string) ([]SyncCallRow, error) {
	where := "WHERE c.usage_source IN ('exact','estimated','blocked')"
	var args []any
	if sinceTS != "" {
		where += " AND c.ts >= ?"
		args = append(args, sinceTS)
	}
	rows, err := s.db.Query(
		`SELECT c.session_id, COALESCE(s.repo_hash, ''), c.ts, c.provider, c.model,
		        COALESCE(NULLIF(c.requested_model, ''), c.model),
		        COALESCE(c.routed_reason, ''),
		        c.input_tokens, c.output_tokens, c.cache_read_tokens, c.cache_write_tokens, c.reasoning_tokens,
		        c.cost_nd, c.usage_source, c.pricing_source, c.pricing_version,
		        COALESCE(s.breaker_state, 'ok'), COALESCE(c.blocked_reason, '')
		 FROM api_calls c
		 LEFT JOIN sessions s ON s.id = c.session_id `+where+`
		 ORDER BY c.ts ASC`, args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SyncCallRow, 0)
	for rows.Next() {
		var r SyncCallRow
		if err := rows.Scan(
			&r.SessionID, &r.RepoHash, &r.TS, &r.Provider, &r.Model,
			&r.RequestedModel, &r.RoutedReason,
			&r.InputTokens, &r.OutputTokens, &r.CacheReadTokens, &r.CacheWriteTokens, &r.ReasoningTokens,
			&r.CostND, &r.UsageSource, &r.PricingSource, &r.PricingVersion,
			&r.BreakerState, &r.BlockedReason,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
