package snapshot

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/agent-guardrails/aguard/internal/store"
)

func buildSyntheticRepo(tb testing.TB, fileCount int) string {
	tb.Helper()
	repo := tb.TempDir()
	const numDirs = 20
	for d := 0; d < numDirs; d++ {
		if err := os.MkdirAll(filepath.Join(repo, "src", fmt.Sprintf("pkg%02d", d)), 0o755); err != nil {
			tb.Fatal(err)
		}
	}
	payload := []byte("package sample\n// synthetic source line for aguard snapshot benchmark\nfunc Value() int { return 42 }\n")
	for i := 0; i < fileCount; i++ {
		p := filepath.Join(repo, "src", fmt.Sprintf("pkg%02d", i%numDirs), fmt.Sprintf("file_%05d.go", i))
		if err := os.WriteFile(p, payload, 0o644); err != nil {
			tb.Fatal(err)
		}
	}
	// Add excluded node_modules files that must be skipped.
	nmDir := filepath.Join(repo, "node_modules", "heavy")
	if err := os.MkdirAll(nmDir, 0o755); err != nil {
		tb.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		_ = os.WriteFile(filepath.Join(nmDir, fmt.Sprintf("dep_%d.js", i)), []byte("module.exports={};\n"), 0o644)
	}
	return repo
}

// TestSnapshotAPFSAndMemoryNFR02NFR03 measures snapshot latency on a synthetic 3,000-file repo
// (with excluded node_modules/) and verifies memory stays bounded.
func TestSnapshotAPFSAndMemoryNFR02NFR03(t *testing.T) {
	const fileCount = 3000
	repo := buildSyntheticRepo(t, fileCount)
	home := filepath.Join(t.TempDir(), "aguard-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	runtime.GC()
	var beforeMS runtime.MemStats
	runtime.ReadMemStats(&beforeMS)

	start := time.Now()
	res, err := Create(Options{
		RepoRoot:     repo,
		HomeDir:      home,
		Store:        st,
		Trigger:      "bench",
		RequestedCoW: "auto",
		MaxFiles:     50000,
		MaxRepoMB:    2048,
	})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("Create snapshot failed: %v", err)
	}

	var afterMS runtime.MemStats
	runtime.ReadMemStats(&afterMS)

	if res.Snapshot.FileCount != fileCount {
		t.Fatalf("FileCount = %d, want %d (node_modules must be excluded)", res.Snapshot.FileCount, fileCount)
	}
	t.Logf("NFR-02 Snapshot (%d files): backend=%s elapsed=%v",
		fileCount, res.Snapshot.CowBackend, elapsed)
	t.Logf("NFR-03 Memory: HeapAlloc=%.2f MB (delta=%.2f MB) HeapInuse=%.2f MB",
		float64(afterMS.HeapAlloc)/(1024*1024),
		float64(int64(afterMS.HeapAlloc)-int64(beforeMS.HeapAlloc))/(1024*1024),
		float64(afterMS.HeapInuse)/(1024*1024))

	if afterMS.HeapAlloc > 40*1024*1024 {
		t.Fatalf("NFR-03 HeapAlloc %.2f MB exceeded 40 MB budget", float64(afterMS.HeapAlloc)/(1024*1024))
	}
}

func BenchmarkSnapshotAPFS3k(b *testing.B) {
	const fileCount = 3000
	repo := buildSyntheticRepo(b, fileCount)
	home := filepath.Join(b.TempDir(), "aguard-home")
	_ = os.MkdirAll(home, 0o700)
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		res, err := Create(Options{
			RepoRoot:     repo,
			HomeDir:      home,
			Store:        st,
			Trigger:      "bench",
			RequestedCoW: "auto",
			MaxFiles:     50000,
			MaxRepoMB:    2048,
		})
		if err != nil {
			b.Fatal(err)
		}
		if res.Snapshot.CowBackend != BackendCAS {
			_ = os.RemoveAll(filepath.Dir(res.Snapshot.StoragePath))
		}
		_ = st.DeleteSnapshot(res.Snapshot.ID)
	}
}
