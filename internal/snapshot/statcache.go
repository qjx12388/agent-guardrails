package snapshot

import (
	"os"
	"runtime"
	"time"

	"github.com/agent-guardrails/aguard/internal/store"
)

// RacyStatWindow prevents same-second / coarse-mtime collisions ("racy-git" guard).
const RacyStatWindow = 2 * time.Second

// AutoWorkers returns the default bounded snapshot worker count: min(max(GOMAXPROCS, 2), 8).
func AutoWorkers() int {
	n := runtime.GOMAXPROCS(0)
	if n < 2 {
		return 2
	}
	if n > 8 {
		return 8
	}
	return n
}

func resolveWorkers(requested int) int {
	if requested > 0 {
		if requested > 16 {
			return 16
		}
		return requested
	}
	return AutoWorkers()
}

func statCacheHit(cached store.StatCacheEntry, hasCached bool, key fileStatKey, hasKey bool, snapshotStartNS int64, backend, homeDir string) bool {
	if !hasCached || !hasKey {
		return false
	}
	// Racy-git safety margin: files modified within the last 2s are always re-hashed.
	if key.MtimeUnixNS >= snapshotStartNS-int64(RacyStatWindow) {
		return false
	}
	if cached.Dev != key.Dev ||
		cached.Ino != key.Ino ||
		cached.SizeBytes != key.SizeBytes ||
		cached.MtimeUnixNS != key.MtimeUnixNS ||
		cached.Mode != key.Mode ||
		cached.SHA256 == "" {
		return false
	}
	if backend == BackendCAS {
		if _, err := os.Stat(CASObjectPath(homeDir, cached.SHA256)); err != nil {
			return false
		}
	}
	return true
}
