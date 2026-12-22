package diffundo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agent-guardrails/aguard/internal/snapshot"
	"github.com/agent-guardrails/aguard/internal/store"
)

func TestSnapshotDiffUndoMatrix(t *testing.T) {
	backends := []string{snapshot.BackendCAS, snapshot.BackendAPFSClonefile}
	for _, backend := range backends {
		t.Run(backend, func(t *testing.T) {
			home := t.TempDir()
			repo := t.TempDir()
			outside := filepath.Join(t.TempDir(), "outside_secret.txt")
			if err := os.WriteFile(outside, []byte("HOST_SECRET_ORIGINAL"), 0o600); err != nil {
				t.Fatal(err)
			}

			st, err := store.Open(filepath.Join(home, "state.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()

			// Populate workspace with untracked, tracked, CJK+space, read-only 0444, node_modules, and outside symlink.
			mustWrite(t, filepath.Join(repo, "untracked.txt"), "untracked original\n", 0o644)
			mustWrite(t, filepath.Join(repo, "tracked.txt"), "tracked v1\n", 0o644)
			mustWrite(t, filepath.Join(repo, "src", "main.go"), "package main\n// v1\n", 0o644)
			mustWrite(t, filepath.Join(repo, "docs", "笔记 with spaces.md"), "中文内容\n", 0o644)
			mustWrite(t, filepath.Join(repo, "readonly.txt"), "locked content\n", 0o444)
			mustWrite(t, filepath.Join(repo, "node_modules", "pkg", "index.js"), "original module\n", 0o644)
			if err := os.Symlink(outside, filepath.Join(repo, "ext_link")); err != nil {
				t.Fatal(err)
			}

			snapRes, err := snapshot.Create(snapshot.Options{
				RepoRoot: repo, HomeDir: home, Store: st, Trigger: "pre-run", RequestedCoW: backend,
			})
			if err != nil {
				t.Fatalf("Create(%s): %v", backend, err)
			}
			snapID := snapRes.Snapshot.ID

			// Verify symlink target was NOT copied or modified.
			if got, _ := os.ReadFile(outside); string(got) != "HOST_SECRET_ORIGINAL" {
				t.Fatalf("outside symlink target modified: %q", string(got))
			}

			// Mutate workspace destructively.
			_ = os.Remove(filepath.Join(repo, "untracked.txt"))
			mustWrite(t, filepath.Join(repo, "tracked.txt"), "bad overwrite\n", 0o644)
			mustWrite(t, filepath.Join(repo, "new.txt"), "extra file\n", 0o644)
			mustWrite(t, filepath.Join(repo, "src", "main.go"), "package main\n// bad\n", 0o644)
			_ = os.Remove(filepath.Join(repo, "docs", "笔记 with spaces.md"))
			_ = os.Chmod(filepath.Join(repo, "readonly.txt"), 0o644)
			mustWrite(t, filepath.Join(repo, "readonly.txt"), "tampered\n", 0o644)
			mustWrite(t, filepath.Join(repo, "node_modules", "pkg", "index.js"), "keep me\n", 0o644)

			// 1. Diff verifies +1 added (new.txt), ~3 modified, -2 deleted (node_modules ignored).
			dr, err := Diff(home, repo, st, &snapRes.Snapshot, "", nil, true, 200)
			if err != nil {
				t.Fatal(err)
			}
			if dr.Added != 1 || dr.Deleted != 2 || dr.Modified != 3 {
				t.Fatalf("unexpected diff counts: %+v", dr)
			}

			// 2. --dry-run makes zero filesystem mutations.
			dry, err := Undo(UndoOptions{
				HomeDir: home, RepoRoot: repo, Store: st, SnapshotID: snapID, DryRun: true, CowBackend: backend,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !dry.DryRun || dry.PreUndoID != "" {
				t.Fatalf("dry-run should not create pre-undo snapshot: %+v", dry)
			}
			if _, err := os.Stat(filepath.Join(repo, "new.txt")); err != nil {
				t.Fatal("dry-run deleted new.txt")
			}

			// 3. Selective --path undo only restores src/*.go.
			if _, err := Undo(UndoOptions{
				HomeDir: home, RepoRoot: repo, Store: st, SnapshotID: snapID, PathGlob: "src/*.go", CowBackend: backend,
			}); err != nil {
				t.Fatalf("selective undo failed: %v", err)
			}
			if got, _ := os.ReadFile(filepath.Join(repo, "src", "main.go")); string(got) != "package main\n// v1\n" {
				t.Fatalf("selective undo did not restore src/main.go: %q", string(got))
			}
			if got, _ := os.ReadFile(filepath.Join(repo, "tracked.txt")); string(got) != "bad overwrite\n" {
				t.Fatalf("selective undo modified tracked.txt: %q", string(got))
			}

			// 4. Full undo restores everything, preserves node_modules, keeps readonly 0444, leaves symlink intact, creates pre-undo.
			uRes, err := Undo(UndoOptions{
				HomeDir: home, RepoRoot: repo, Store: st, SnapshotID: snapID, CowBackend: backend,
			})
			if err != nil {
				t.Fatalf("full undo failed: %v", err)
			}
			if uRes.PreUndoID == "" {
				t.Fatal("expected mandatory pre-undo snapshot ID")
			}
			assertFile(t, filepath.Join(repo, "untracked.txt"), "untracked original\n")
			assertFile(t, filepath.Join(repo, "tracked.txt"), "tracked v1\n")
			assertFile(t, filepath.Join(repo, "docs", "笔记 with spaces.md"), "中文内容\n")
			assertFile(t, filepath.Join(repo, "readonly.txt"), "locked content\n")
			if fi, err := os.Stat(filepath.Join(repo, "readonly.txt")); err != nil || fi.Mode().Perm() != 0o444 {
				t.Fatalf("expected readonly.txt perm 0444, got %v err=%v", fi.Mode().Perm(), err)
			}
			if _, err := os.Stat(filepath.Join(repo, "new.txt")); !os.IsNotExist(err) {
				t.Fatal("expected new.txt removed after undo")
			}
			assertFile(t, filepath.Join(repo, "node_modules", "pkg", "index.js"), "keep me\n")
			assertFile(t, outside, "HOST_SECRET_ORIGINAL")

			// 5. Double-undo using pre-undo snapshot ID brings back new.txt and bad overwrite!
			if _, err := Undo(UndoOptions{
				HomeDir: home, RepoRoot: repo, Store: st, SnapshotID: uRes.PreUndoID, CowBackend: backend,
			}); err != nil {
				t.Fatalf("double undo failed: %v", err)
			}
			assertFile(t, filepath.Join(repo, "new.txt"), "extra file\n")
			assertFile(t, filepath.Join(repo, "tracked.txt"), "bad overwrite\n")
		})
	}
}

func TestUndoAbortsOnCorruptCASBlobBeforeMutatingRepo(t *testing.T) {
	home := t.TempDir()
	repo := t.TempDir()
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	mustWrite(t, filepath.Join(repo, "a.txt"), "alpha original\n", 0o644)
	mustWrite(t, filepath.Join(repo, "b.txt"), "beta original\n", 0o644)

	sr, err := snapshot.Create(snapshot.Options{
		RepoRoot: repo, HomeDir: home, Store: st, Trigger: "pre-run", RequestedCoW: snapshot.BackendCAS,
	})
	if err != nil {
		t.Fatal(err)
	}
	files, _ := st.GetSnapshotFiles(sr.Snapshot.ID)
	var bSHA string
	for _, f := range files {
		if f.RelPath == "b.txt" {
			bSHA = f.SHA256
		}
	}
	// Corrupt blob for b.txt in CAS store.
	blobPath := snapshot.CASObjectPath(home, bSHA)
	_ = os.Chmod(blobPath, 0o600)
	if err := os.WriteFile(blobPath, []byte("CORRUPTED"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Modify both a.txt and b.txt in repo.
	mustWrite(t, filepath.Join(repo, "a.txt"), "alpha modified\n", 0o644)
	mustWrite(t, filepath.Join(repo, "b.txt"), "beta modified\n", 0o644)

	_, err = Undo(UndoOptions{
		HomeDir: home, RepoRoot: repo, Store: st, SnapshotID: sr.Snapshot.ID, CowBackend: snapshot.BackendCAS,
	})
	if err == nil || !strings.Contains(err.Error(), "b.txt") || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("expected corrupt blob abort naming b.txt, got: %v", err)
	}
	// Verify a.txt was NOT mutated before abort!
	assertFile(t, filepath.Join(repo, "a.txt"), "alpha modified\n")
	assertFile(t, filepath.Join(repo, "b.txt"), "beta modified\n")
}

func mustWrite(t *testing.T, p, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(p, perm)
}

func assertFile(t *testing.T, p, want string) {
	t.Helper()
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	if string(got) != want {
		t.Fatalf("%s = %q, want %q", p, string(got), want)
	}
}
