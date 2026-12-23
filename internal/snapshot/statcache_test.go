package snapshot

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/store"
)

func TestStatCacheRacyWindowAndInvalidation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stat_cache requires POSIX dev/ino metadata (stat_unix.go)")
	}
	repo := t.TempDir()
	repo, _ = DetectRepoRoot(repo)
	home := filepath.Join(t.TempDir(), "home")
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	fp := filepath.Join(repo, "a.txt")
	if err := os.WriteFile(fp, []byte("aaaa"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Make file old (>2s) so snapshot 1 populates stat_cache.
	oldTime := time.Now().Add(-10 * time.Second)
	if err := os.Chtimes(fp, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	s1, err := Create(Options{RepoRoot: repo, HomeDir: home, Store: st, Trigger: "t1", RequestedCoW: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	cache, err := st.LoadStatCache(RepoHash(repo))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cache["a.txt"]; !ok {
		t.Fatalf("expected old file to be cached in stat_cache")
	}

	// Modify file to same size with fresh mtime (inside 2s racy window) — must always re-hash!
	if err := os.WriteFile(fp, []byte("bbbb"), 0o644); err != nil {
		t.Fatal(err)
	}
	s2, err := Create(Options{RepoRoot: repo, HomeDir: home, Store: st, Trigger: "t2", RequestedCoW: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if s2.Snapshot.TreeSHA256 == s1.Snapshot.TreeSHA256 {
		t.Fatalf("expected TreeSHA256 to change on same-size modification within racy window")
	}

	// Replace file via new inode (same bytes length) with old mtime — inode mismatch must re-hash.
	tmp := filepath.Join(repo, "a.tmp")
	if err := os.WriteFile(tmp, []byte("cccc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, fp); err != nil {
		t.Fatal(err)
	}
	s3, err := Create(Options{RepoRoot: repo, HomeDir: home, Store: st, Trigger: "t3", RequestedCoW: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if s3.Snapshot.TreeSHA256 == s2.Snapshot.TreeSHA256 || s3.Snapshot.TreeSHA256 == s1.Snapshot.TreeSHA256 {
		t.Fatalf("expected TreeSHA256 to change on inode replacement")
	}

	// Mode change with same old mtime must invalidate cache and update tree hash.
	if err := os.Chmod(fp, 0o600); err != nil {
		t.Fatal(err)
	}
	s4, err := Create(Options{RepoRoot: repo, HomeDir: home, Store: st, Trigger: "t4", RequestedCoW: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if s4.Snapshot.TreeSHA256 == s3.Snapshot.TreeSHA256 {
		t.Fatalf("expected TreeSHA256 to change on mode change")
	}

	// VerifyIntegrity must catch tampered snapshot clone even when stat_cache is warm.
	if s4.Snapshot.CowBackend != BackendCAS {
		clonePath := filepath.Join(s4.Snapshot.StoragePath, "a.txt")
		if err := os.WriteFile(clonePath, []byte("XXXX"), 0o600); err != nil {
			t.Fatal(err)
		}
		files, err := st.GetSnapshotFiles(s4.Snapshot.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := VerifyIntegrity(home, &s4.Snapshot, files, nil); err == nil {
			t.Fatalf("expected VerifyIntegrity to fail on tampered clone")
		}
	}

	// CAS backend: missing CAS object must bypass stat_cache hit and re-create object.
	casRepo := t.TempDir()
	cf := filepath.Join(casRepo, "c.txt")
	if err := os.WriteFile(cf, []byte("cas-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(cf, oldTime, oldTime)
	c1, err := Create(Options{RepoRoot: casRepo, HomeDir: home, Store: st, Trigger: "c1", RequestedCoW: BackendCAS})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := st.GetSnapshotFiles(c1.Snapshot.ID)
	objPath := CASObjectPath(home, files[0].SHA256)
	_ = os.Chmod(objPath, 0o600)
	if err := os.Remove(objPath); err != nil {
		t.Fatal(err)
	}
	// Next CAS snapshot must notice missing object and restore it.
	if _, err := Create(Options{RepoRoot: casRepo, HomeDir: home, Store: st, Trigger: "c2", RequestedCoW: BackendCAS}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(objPath); err != nil {
		t.Fatalf("expected missing CAS object to be re-created on cache miss, got %v", err)
	}

	// --no-stat-cache option must succeed cleanly.
	if _, err := Create(Options{RepoRoot: repo, HomeDir: home, Store: st, Trigger: "t5", RequestedCoW: "auto", NoStatCache: true}); err != nil {
		t.Fatal(err)
	}
}

func TestCleanSubtreeCloneSkipsExcludedNested(t *testing.T) {
	repo := t.TempDir()
	repo, _ = DetectRepoRoot(repo)
	home := filepath.Join(t.TempDir(), "home")
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Create clean sibling dir, dirty dir containing nested node_modules, and normal file.
	_ = os.MkdirAll(filepath.Join(repo, "pkg", "clean"), 0o755)
	_ = os.MkdirAll(filepath.Join(repo, "pkg", "app", "node_modules", "dep"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, "pkg", "clean", "a.go"), []byte("package clean\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "pkg", "app", "main.go"), []byte("package app\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repo, "pkg", "app", "node_modules", "dep", "x.js"), []byte("secret"), 0o644)

	res, err := Create(Options{RepoRoot: repo, HomeDir: home, Store: st, Trigger: "nested", RequestedCoW: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Snapshot.FileCount != 2 {
		t.Fatalf("FileCount = %d, want 2 (nested node_modules must be excluded)", res.Snapshot.FileCount)
	}
	if res.Snapshot.CowBackend != BackendCAS {
		if _, err := os.Stat(filepath.Join(res.Snapshot.StoragePath, "pkg", "app", "node_modules")); !os.IsNotExist(err) {
			t.Fatalf("excluded nested node_modules leaked into CoW snapshot tree!")
		}
		if _, err := os.Stat(filepath.Join(res.Snapshot.StoragePath, "pkg", "clean", "a.go")); err != nil {
			t.Fatalf("expected clean subtree file in snapshot: %v", err)
		}
		if _, err := os.Stat(filepath.Join(res.Snapshot.StoragePath, "pkg", "app", "main.go")); err != nil {
			t.Fatalf("expected dirty dir sibling file in snapshot: %v", err)
		}
	}
}
