package snapshot

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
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

func ageRepoFiles(tb testing.TB, repo string, age time.Duration) {
	tb.Helper()
	ts := time.Now().Add(-age)
	_ = filepath.WalkDir(repo, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		_ = os.Chtimes(p, ts, ts)
		return nil
	})
}

func percentileDuration(samples []time.Duration, p float64) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	cp := append([]time.Duration(nil), samples...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := int(float64(len(cp)-1) * p)
	return cp[idx]
}

// TestSnapshotAPFS10kNFR02 benchmarks warm (and cold) 10,000-file snapshots on native CoW/APFS
// and enforces the NFR-02 warm p95 < 300ms target (non-race) and HeapAlloc < 40 MB.
func TestSnapshotAPFS10kNFR02(t *testing.T) {
	const fileCount = 10000
	repo := buildSyntheticRepo(t, fileCount)
	// Age file mtimes past the 2s racy-git guard so the first snapshot populates stat_cache.
	ageRepoFiles(t, repo, 10*time.Second)

	home := filepath.Join(t.TempDir(), "aguard-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Cold snapshot (populates stat_cache).
	coldStart := time.Now()
	coldRes, err := Create(Options{
		RepoRoot:     repo,
		HomeDir:      home,
		Store:        st,
		Trigger:      "bench-cold",
		RequestedCoW: "auto",
		MaxFiles:     50000,
		MaxRepoMB:    2048,
	})
	coldElapsed := time.Since(coldStart)
	if err != nil {
		t.Fatalf("cold snapshot failed: %v", err)
	}
	if coldRes.Snapshot.FileCount != fileCount {
		t.Fatalf("cold FileCount = %d, want %d", coldRes.Snapshot.FileCount, fileCount)
	}
	if coldRes.Snapshot.CowBackend != BackendCAS {
		_ = os.RemoveAll(filepath.Dir(coldRes.Snapshot.StoragePath))
	}
	_ = st.DeleteSnapshot(coldRes.Snapshot.ID)

	// Warm snapshots (stat_cache populated, parallel clonefile + batched inserts).
	const warmRuns = 7
	warmSamples := make([]time.Duration, 0, warmRuns)
	var lastTreeSHA string
	for i := 0; i < warmRuns; i++ {
		start := time.Now()
		res, err := Create(Options{
			RepoRoot:     repo,
			HomeDir:      home,
			Store:        st,
			Trigger:      "bench-warm",
			RequestedCoW: "auto",
			MaxFiles:     50000,
			MaxRepoMB:    2048,
		})
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("warm snapshot %d failed: %v", i, err)
		}
		if res.Snapshot.FileCount != fileCount {
			t.Fatalf("warm FileCount = %d, want %d", res.Snapshot.FileCount, fileCount)
		}
		if lastTreeSHA != "" && res.Snapshot.TreeSHA256 != lastTreeSHA {
			t.Fatalf("TreeSHA256 mismatch across identical warm snapshots")
		}
		lastTreeSHA = res.Snapshot.TreeSHA256
		warmSamples = append(warmSamples, elapsed)
		if res.Snapshot.CowBackend != BackendCAS {
			_ = os.RemoveAll(filepath.Dir(res.Snapshot.StoragePath))
		}
		_ = st.DeleteSnapshot(res.Snapshot.ID)
	}
	if coldRes.Snapshot.TreeSHA256 != lastTreeSHA {
		t.Fatalf("warm TreeSHA256 %s != cold %s", lastTreeSHA, coldRes.Snapshot.TreeSHA256)
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	p50 := percentileDuration(warmSamples, 0.50)
	p95 := percentileDuration(warmSamples, 0.95)
	t.Logf("NFR-02 10k Snapshot (%s, workers=%d): cold=%v warm_p50=%v warm_p95=%v samples=%v HeapAlloc=%.2fMB",
		coldRes.Snapshot.CowBackend, AutoWorkers(), coldElapsed, p50, p95, warmSamples, float64(ms.HeapAlloc)/(1024*1024))

	if ms.HeapAlloc > 40*1024*1024 {
		t.Fatalf("NFR-03 HeapAlloc %.2f MB exceeded 40 MB budget", float64(ms.HeapAlloc)/(1024*1024))
	}
	if !raceDetectorEnabled && coldRes.Snapshot.CowBackend == BackendAPFSClonefile && p95 > 300*time.Millisecond {
		t.Fatalf("NFR-02 warm 10k APFS p95=%v exceeded 300ms target", p95)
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
