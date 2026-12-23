package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read fixture %s: %v", src, err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatalf("copy fixture %s -> %s: %v", src, dst, err)
	}
}

func TestFreshDBNoBakV0AndChecksumsVerified(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Must NOT create .bak-v0 on brand-new DB.
	if _, err := os.Stat(dbPath + ".bak-v0"); !os.IsNotExist(err) {
		t.Fatalf("unexpected .bak-v0 created on fresh DB")
	}
	backups, err := ListBackups(dbPath)
	if err != nil || len(backups) != 0 {
		t.Fatalf("expected 0 backups on fresh DB, got %+v err=%v", backups, err)
	}

	uv, err := st.UserVersion()
	if err != nil || uv != MaxMigrationVersion {
		t.Fatalf("user_version = %d, want %d (err=%v)", uv, MaxMigrationVersion, err)
	}
	rep, err := st.Verify()
	if err != nil || !rep.OK {
		t.Fatalf("Verify failed: %+v err=%v", rep, err)
	}
	if len(rep.LegacyUnhashed) != 0 {
		t.Fatalf("fresh DB should have checksums for v1..v5, got legacy=%v", rep.LegacyUnhashed)
	}

	// Tampering with checksum must fail Verify().
	if _, err := st.db.Exec("UPDATE schema_migrations SET checksum = 'deadbeef' WHERE version = 5"); err != nil {
		t.Fatal(err)
	}
	repBad, err := st.Verify()
	if err != nil || repBad.OK || len(repBad.ChecksumIssues) == 0 {
		t.Fatalf("expected checksum mismatch failure, got %+v err=%v", repBad, err)
	}
}

func TestGoldenFixtureUpgradesV1ToV5(t *testing.T) {
	for _, fromVer := range []int{1, 2, 3, 4} {
		t.Run(fmt.Sprintf("v%d_to_v5", fromVer), func(t *testing.T) {
			fixture := filepath.Join("testdata", fmt.Sprintf("schema_v%d.db", fromVer))
			if _, err := os.Stat(fixture); err != nil {
				t.Fatalf("missing golden fixture %s: %v", fixture, err)
			}
			dbPath := filepath.Join(t.TempDir(), "state.db")
			copyFile(t, fixture, dbPath)

			st, err := Open(dbPath)
			if err != nil {
				t.Fatalf("Open(v%d fixture) failed: %v", fromVer, err)
			}
			defer st.Close()

			// Verify schema version and PRAGMA user_version synced to 5.
			sv, err := st.SchemaVersion()
			if err != nil || sv != MaxMigrationVersion {
				t.Fatalf("SchemaVersion = %d, want %d (err=%v)", sv, MaxMigrationVersion, err)
			}
			uv, err := st.UserVersion()
			if err != nil || uv != MaxMigrationVersion {
				t.Fatalf("UserVersion = %d, want %d (err=%v)", uv, MaxMigrationVersion, err)
			}

			// Verify pre-migration atomic backup created with 0600 mode.
			bakPath := fmt.Sprintf("%s.bak-v%d", dbPath, fromVer)
			info, err := os.Stat(bakPath)
			if err != nil {
				t.Fatalf("expected pre-migration backup %s: %v", bakPath, err)
			}
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				t.Fatalf("backup mode = %o, want 0600", info.Mode().Perm())
			}

			// Verify seeded historical rows survived intact.
			sessID := fmt.Sprintf("s_v%d", fromVer)
			sess, err := st.GetSession(sessID)
			if err != nil || sess.TotalCostND <= 0 {
				t.Fatalf("session %s lost or corrupted: %+v err=%v", sessID, sess, err)
			}
			snapID := fmt.Sprintf("snap_v%d", fromVer)
			snap, err := st.GetSnapshot(snapID)
			if err != nil || snap.FileCount <= 0 {
				t.Fatalf("snapshot %s lost: %+v err=%v", snapID, snap, err)
			}
			calls, err := st.ListAPICalls(SpendFilter{SessionID: sessID})
			if err != nil || len(calls) != 1 {
				t.Fatalf("api_calls lost for %s: %+v err=%v", sessID, calls, err)
			}
			if fromVer >= 2 {
				runs, err := st.ListCanaryRuns(10)
				if err != nil || len(runs) != 1 {
					t.Fatalf("canary_runs lost: %+v err=%v", runs, err)
				}
			}
			if fromVer >= 3 {
				cache, err := st.LoadStatCache(fmt.Sprintf("rh_v%d", fromVer))
				if err != nil || len(cache) != 1 {
					t.Fatalf("stat_cache lost: %+v err=%v", cache, err)
				}
			}
			if fromVer >= 4 {
				bundles, err := st.ListPolicyBundles()
				if err != nil || len(bundles) != 1 {
					t.Fatalf("policy_bundles lost: %+v err=%v", bundles, err)
				}
			}

			// Verify pre-v5 history rows were NOT rewritten (checksum='' preserved for <=4, populated for v5).
			vr, err := st.Verify()
			if err != nil || !vr.OK {
				t.Fatalf("Verify failed after v%d->v5: %+v err=%v", fromVer, vr, err)
			}
			if len(vr.LegacyUnhashed) != fromVer {
				t.Fatalf("expected %d legacy unhashed pre-v5 rows, got %v", fromVer, vr.LegacyUnhashed)
			}
		})
	}
}

func TestDowngradeRefusalV99(t *testing.T) {
	// Case A: schema_migrations reports v99.
	dbA := filepath.Join(t.TempDir(), "future_mig.db")
	rawA, err := sql.Open("sqlite", dbA)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rawA.Exec("CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL);")
	_, _ = rawA.Exec("INSERT INTO schema_migrations VALUES (99, '2030-01-01T00:00:00Z');")
	_ = rawA.Close()

	beforeA, _ := os.ReadFile(dbA)
	_, err = Open(dbA)
	if err == nil || !IsDowngradeError(err) || !strings.Contains(err.Error(), "upgrade aguard") {
		t.Fatalf("expected DowngradeError with upgrade hint for schema_migrations v99, got %v", err)
	}
	afterA, _ := os.ReadFile(dbA)
	if string(beforeA) != string(afterA) {
		t.Fatalf("downgrade refusal mutated DB bytes!")
	}

	// Case B: PRAGMA user_version reports 99 even without schema_migrations row.
	dbB := filepath.Join(t.TempDir(), "future_uv.db")
	rawB, err := sql.Open("sqlite", dbB)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rawB.Exec("PRAGMA user_version = 99;")
	_, _ = rawB.Exec("CREATE TABLE dummy (id INTEGER PRIMARY KEY);")
	_ = rawB.Close()

	_, err = Open(dbB)
	if err == nil || !IsDowngradeError(err) {
		t.Fatalf("expected DowngradeError for PRAGMA user_version=99, got %v", err)
	}
}

func TestBackupRotationKeepsNewest3(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	for i := 1; i <= 5; i++ {
		p := fmt.Sprintf("%s.bak-v%d", dbPath, i)
		if _, _, err := st.Backup(p); err != nil {
			t.Fatal(err)
		}
		ts := time.Now().Add(time.Duration(i) * time.Minute)
		_ = os.Chtimes(p, ts, ts)
	}
	if err := PruneBackups(dbPath, MaxRetainedBackups); err != nil {
		t.Fatal(err)
	}
	backups, err := ListBackups(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 3 {
		t.Fatalf("expected 3 retained backups, got %d: %+v", len(backups), backups)
	}
	if !strings.HasSuffix(backups[0].Name, ".bak-v5") {
		t.Fatalf("expected newest backup bak-v5 first, got %s", backups[0].Name)
	}
}
