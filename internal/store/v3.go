package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const snapshotBatchSize = 100

// StatCacheEntry stores file stat metadata and cached SHA-256 digest (schema v3).
type StatCacheEntry struct {
	RepoHash    string
	RelPath     string
	Dev         uint64
	Ino         uint64
	SizeBytes   int64
	MtimeUnixNS int64
	Mode        uint32
	SHA256      string
	UpdatedAt   string
}

func (s *Store) migrateV3() error {
	var applied int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM schema_migrations WHERE version = 3").Scan(&applied); err != nil {
		return err
	}
	if applied > 0 {
		return nil
	}

	existingCols, err := s.tableColumns("pricing_versions")
	if err != nil {
		return fmt.Errorf("inspect pricing_versions columns: %w", err)
	}

	stmts := []string{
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
	}
	if !existingCols["sig_verified"] {
		stmts = append(stmts, `ALTER TABLE pricing_versions ADD COLUMN sig_verified INTEGER NOT NULL DEFAULT 0;`)
	}
	if !existingCols["key_id"] {
		stmts = append(stmts, `ALTER TABLE pricing_versions ADD COLUMN key_id TEXT NOT NULL DEFAULT '';`)
	}
	if !existingCols["sha256"] {
		stmts = append(stmts, `ALTER TABLE pricing_versions ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';`)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range stmts {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migrate v3 stmt: %w", err)
		}
	}
	if _, err := tx.Exec("INSERT INTO schema_migrations(version, applied_at) VALUES(3, ?)", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) tableColumns(table string) (map[string]bool, error) {
	rows, err := s.db.Query("PRAGMA table_info(" + table + ");")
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

// RecordPricingVersionVerified upserts pricing table metadata including Ed25519 verification fields.
func (s *Store) RecordPricingVersionVerified(version, effectiveDate, sourcePath string, sigVerified bool, keyID, sha256Hex string) error {
	verifiedInt := 0
	if sigVerified {
		verifiedInt = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO pricing_versions(version, effective_date, source_path, loaded_at, sig_verified, key_id, sha256)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(version) DO UPDATE SET
		   effective_date=excluded.effective_date,
		   source_path=excluded.source_path,
		   loaded_at=excluded.loaded_at,
		   sig_verified=excluded.sig_verified,
		   key_id=excluded.key_id,
		   sha256=excluded.sha256`,
		version, effectiveDate, sourcePath, time.Now().UTC().Format(time.RFC3339Nano),
		verifiedInt, keyID, sha256Hex,
	)
	return err
}

// LoadStatCache loads all cached stat entries for repoHash keyed by rel_path.
func (s *Store) LoadStatCache(repoHash string) (map[string]StatCacheEntry, error) {
	rows, err := s.db.Query(
		`SELECT repo_hash, rel_path, dev, ino, size_bytes, mtime_unix_ns, mode, sha256, updated_at
		 FROM stat_cache WHERE repo_hash = ?`, repoHash,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]StatCacheEntry)
	for rows.Next() {
		var e StatCacheEntry
		var dev, ino, mode int64
		if err := rows.Scan(&e.RepoHash, &e.RelPath, &dev, &ino, &e.SizeBytes, &e.MtimeUnixNS, &mode, &e.SHA256, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.Dev = uint64(dev)
		e.Ino = uint64(ino)
		e.Mode = uint32(mode)
		out[e.RelPath] = e
	}
	return out, rows.Err()
}

// CreateSnapshotWithCache persists snapshot metadata, batched snapshot_files (100 rows/stmt),
// and optional stat_cache upserts inside a single BEGIN IMMEDIATE transaction.
func (s *Store) CreateSnapshotWithCache(snap Snapshot, files []SnapshotFile, cacheUpdates []StatCacheEntry) error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return fmt.Errorf("begin immediate: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()

	keepInt := 0
	if snap.Keep {
		keepInt = 1
	}
	_, err = conn.ExecContext(ctx,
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

	if err := insertSnapshotFilesBatched(ctx, conn, snap.ID, files); err != nil {
		return err
	}
	if len(cacheUpdates) > 0 {
		if err := upsertStatCacheBatched(ctx, conn, cacheUpdates); err != nil {
			return err
		}
	}

	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	committed = true
	return nil
}

func buildMultiRowPlaceholders(cols, rows int) string {
	var b strings.Builder
	row := "(" + strings.TrimSuffix(strings.Repeat("?,", cols), ",") + ")"
	b.Grow(rows * (len(row) + 1))
	for i := 0; i < rows; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(row)
	}
	return b.String()
}

var (
	snapshotFileFullQuery = `INSERT INTO snapshot_files(snapshot_id, rel_path, entry_type, sha256, symlink_target, size_bytes, mode, mtime_unix_ns) VALUES ` + buildMultiRowPlaceholders(8, snapshotBatchSize)
	statCacheFullQuery    = `INSERT INTO stat_cache(repo_hash, rel_path, dev, ino, size_bytes, mtime_unix_ns, mode, sha256, updated_at) VALUES ` + buildMultiRowPlaceholders(9, snapshotBatchSize) +
		` ON CONFLICT(repo_hash, rel_path) DO UPDATE SET dev=excluded.dev, ino=excluded.ino, size_bytes=excluded.size_bytes, mtime_unix_ns=excluded.mtime_unix_ns, mode=excluded.mode, sha256=excluded.sha256, updated_at=excluded.updated_at`
)

func insertSnapshotFilesBatched(ctx context.Context, conn *sql.Conn, snapID string, files []SnapshotFile) error {
	if len(files) == 0 {
		return nil
	}
	var fullStmt *sql.Stmt
	defer func() {
		if fullStmt != nil {
			_ = fullStmt.Close()
		}
	}()

	args := make([]any, 0, snapshotBatchSize*8)
	for i := 0; i < len(files); i += snapshotBatchSize {
		end := i + snapshotBatchSize
		if end > len(files) {
			end = len(files)
		}
		chunk := files[i:end]
		args = args[:0]
		for _, f := range chunk {
			var shaVal, symVal any
			if f.SHA256 != "" {
				shaVal = f.SHA256
			}
			if f.SymlinkTarget != "" {
				symVal = f.SymlinkTarget
			}
			args = append(args, snapID, f.RelPath, f.EntryType, shaVal, symVal, f.SizeBytes, int64(f.Mode), f.MtimeUnixNS)
		}
		if len(chunk) == snapshotBatchSize {
			if fullStmt == nil {
				var err error
				fullStmt, err = conn.PrepareContext(ctx, snapshotFileFullQuery)
				if err != nil {
					return err
				}
			}
			if _, err := fullStmt.ExecContext(ctx, args...); err != nil {
				return err
			}
		} else {
			q := `INSERT INTO snapshot_files(snapshot_id, rel_path, entry_type, sha256, symlink_target, size_bytes, mode, mtime_unix_ns) VALUES ` + buildMultiRowPlaceholders(8, len(chunk))
			if _, err := conn.ExecContext(ctx, q, args...); err != nil {
				return err
			}
		}
	}
	return nil
}

func upsertStatCacheBatched(ctx context.Context, conn *sql.Conn, entries []StatCacheEntry) error {
	if len(entries) == 0 {
		return nil
	}
	var fullStmt *sql.Stmt
	defer func() {
		if fullStmt != nil {
			_ = fullStmt.Close()
		}
	}()

	args := make([]any, 0, snapshotBatchSize*9)
	for i := 0; i < len(entries); i += snapshotBatchSize {
		end := i + snapshotBatchSize
		if end > len(entries) {
			end = len(entries)
		}
		chunk := entries[i:end]
		args = args[:0]
		for _, e := range chunk {
			args = append(args, e.RepoHash, e.RelPath, int64(e.Dev), int64(e.Ino), e.SizeBytes, e.MtimeUnixNS, int64(e.Mode), e.SHA256, e.UpdatedAt)
		}
		if len(chunk) == snapshotBatchSize {
			if fullStmt == nil {
				var err error
				fullStmt, err = conn.PrepareContext(ctx, statCacheFullQuery)
				if err != nil {
					return err
				}
			}
			if _, err := fullStmt.ExecContext(ctx, args...); err != nil {
				return err
			}
		} else {
			q := `INSERT INTO stat_cache(repo_hash, rel_path, dev, ino, size_bytes, mtime_unix_ns, mode, sha256, updated_at) VALUES ` +
				buildMultiRowPlaceholders(9, len(chunk)) +
				` ON CONFLICT(repo_hash, rel_path) DO UPDATE SET dev=excluded.dev, ino=excluded.ino, size_bytes=excluded.size_bytes, mtime_unix_ns=excluded.mtime_unix_ns, mode=excluded.mode, sha256=excluded.sha256, updated_at=excluded.updated_at`
			if _, err := conn.ExecContext(ctx, q, args...); err != nil {
				return err
			}
		}
	}
	return nil
}
