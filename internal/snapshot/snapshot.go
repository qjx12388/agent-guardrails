package snapshot

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agent-guardrails/aguard/internal/id"
	"github.com/agent-guardrails/aguard/internal/ignore"
	"github.com/agent-guardrails/aguard/internal/store"
)

const (
	BackendAPFSClonefile = "apfs_clonefile"
	BackendReflink       = "reflink"
	BackendReFSClone     = "refs_clone"
	BackendCAS           = "cas"
)

// Options configures a snapshot capture.
type Options struct {
	RepoRoot        string
	HomeDir         string
	Store           *store.Store
	SessionID       string
	Trigger         string // pre-run|pre-turn|pre-undo|manual|interval
	RequestedCoW    string // auto|apfs_clonefile|reflink|cas
	Exclude         []string
	IncludeGit      bool
	AllowUnsafeRoot bool
	MaxFiles        int
	MaxRepoMB       int64
	Keep            bool
	Workers         int  // 0 = auto (min(max(GOMAXPROCS, 2), 8))
	NoStatCache     bool // true forces full SHA-256 re-hash on every file
}

// Result contains metadata and warnings from creating a snapshot.
type Result struct {
	Snapshot store.Snapshot
	Warnings []string
}

// DetectRepoRoot returns the git root if inside a git repository, else cleaned abs startDir.
func DetectRepoRoot(startDir string) (string, error) {
	if startDir == "" {
		var err error
		startDir, err = os.Getwd()
		if err != nil {
			return "", err
		}
	}
	abs, err := filepath.Abs(startDir)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	cur := abs
	for {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		cur = parent
	}
}

// RepoHash returns SHA-256 hex of the canonical repo path.
func RepoHash(repoRoot string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(repoRoot)))
	return hex.EncodeToString(sum[:])
}

// CheckUnsafeRoot refuses `/` and `$HOME` unless explicitly allowed.
func CheckUnsafeRoot(repoRoot string, allowUnsafe bool) error {
	if allowUnsafe {
		return nil
	}
	clean := filepath.Clean(repoRoot)
	if clean == "/" {
		return fmt.Errorf("refusing to snapshot filesystem root %q (pass --allow-unsafe-root to override)", clean)
	}
	if h, err := os.UserHomeDir(); err == nil {
		hClean := filepath.Clean(h)
		if real, err := filepath.EvalSymlinks(hClean); err == nil {
			hClean = real
		}
		if clean == hClean {
			return fmt.Errorf("refusing to snapshot home directory %q (pass --allow-unsafe-root to override)", clean)
		}
	}
	return nil
}

// SelectBackend chooses the optimal snapshot backend and tree storage directory.
func SelectBackend(repoRoot, homeDir, requested, repoHash, snapID string) (backend string, storagePath string, warnings []string) {
	req := strings.ToLower(strings.TrimSpace(requested))
	if req == "" {
		req = "auto"
	}
	if req == BackendCAS {
		return BackendCAS, BackendCAS, nil
	}

	homeSnapBase := filepath.Join(homeDir, "snapshots", repoHash, snapID, "tree")
	if b, sameVol, fsType, err := DetectNativeCoW(repoRoot, homeDir); err == nil && b != BackendCAS && sameVol {
		if req == "auto" && b != BackendReFSClone {
			return b, homeSnapBase, nil
		}
		if req == b {
			return b, homeSnapBase, nil
		}
	} else if err == nil && !sameVol && b == BackendCAS {
		// Cross-volume check: try <repo_parent>/.aguard-snapshots/ if same volume & writable.
		parentDir := filepath.Dir(repoRoot)
		if parentDir != "/" && parentDir != repoRoot {
			altRoot := filepath.Join(parentDir, ".aguard-snapshots")
			if ab, aSame, _, aerr := DetectNativeCoW(repoRoot, parentDir); aerr == nil && ab != BackendCAS && aSame {
				if mkErr := os.MkdirAll(altRoot, 0o700); mkErr == nil {
					if req == "auto" || req == ab {
						warnings = append(warnings, fmt.Sprintf("snapshot_warn: %s is on a different volume than %s; storing CoW trees under %s", homeDir, repoRoot, altRoot))
						return ab, filepath.Join(altRoot, repoHash, snapID, "tree"), warnings
					}
				}
			}
		}
		if fsType != "" {
			warnings = append(warnings, fmt.Sprintf("snapshot_warn: falling back to content-addressed store (fs=%s, same_volume=%v)", fsType, sameVol))
		}
	}

	if req == BackendAPFSClonefile || req == BackendReflink || req == BackendReFSClone {
		warnings = append(warnings, fmt.Sprintf("snapshot_warn: requested backend %q unavailable on this repo/volume; falling back to cas", req))
	}
	return BackendCAS, BackendCAS, warnings
}

// Create captures a working-tree shadow snapshot using APFS clonefile, Linux reflink, or CAS.
func Create(opts Options) (*Result, error) {
	snapshotStartNS := time.Now().UnixNano()
	repoRoot, err := DetectRepoRoot(opts.RepoRoot)
	if err != nil {
		return nil, err
	}
	if err := CheckUnsafeRoot(repoRoot, opts.AllowUnsafeRoot); err != nil {
		return nil, err
	}
	if opts.Trigger == "" {
		opts.Trigger = "manual"
	}
	if opts.MaxFiles <= 0 {
		opts.MaxFiles = 50000
	}
	if opts.MaxRepoMB <= 0 {
		opts.MaxRepoMB = 2048
	}

	repoHash := RepoHash(repoRoot)
	snapID := id.Short("snap_")
	backend, storagePath, warnings := SelectBackend(repoRoot, opts.HomeDir, opts.RequestedCoW, repoHash, snapID)
	workers := resolveWorkers(opts.Workers)

	var (
		cache       map[string]store.StatCacheEntry
		cacheErr    error
		cacheDone   chan struct{}
		cacheJoined bool
	)
	if !opts.NoStatCache && opts.Store != nil {
		cacheDone = make(chan struct{})
		go func() {
			defer close(cacheDone)
			cache, cacheErr = opts.Store.LoadStatCache(repoHash)
		}()
		defer func() {
			if !cacheJoined {
				<-cacheDone
			}
		}()
	}

	includeDefaults := true
	matcher := ignore.Load(repoRoot, includeDefaults, opts.Exclude)
	if opts.IncludeGit {
		// Still keep .aguard-snapshots excluded; allow .git entries via fresh matcher without .git rules.
		var filtered []string
		for _, p := range ignore.DefaultPatterns {
			if !strings.HasPrefix(p, ".git/") {
				filtered = append(filtered, p)
			}
		}
		filtered = append(filtered, opts.Exclude...)
		matcher = ignore.Load(repoRoot, false, filtered)
	}

	type scannedEntry struct {
		absPath string
		relPath string
		info    fs.FileInfo
		typ     string
	}
	var entries []scannedEntry
	dirtyDirs := map[string]bool{"": true} // root "" marked dirty conservatively unless clean below
	allDirs := make(map[string]struct{})
	markAncestorsDirty := func(relSlash string) {
		cur := relSlash
		for {
			slash := strings.LastIndexByte(cur, '/')
			if slash <= 0 {
				dirtyDirs[""] = true
				return
			}
			cur = cur[:slash]
			if dirtyDirs[cur] {
				return
			}
			dirtyDirs[cur] = true
		}
	}
	var totalBytes int64
	dirSizes := make(map[string]int64)
	dirCounts := make(map[string]int)
	maxBytes := opts.MaxRepoMB * 1024 * 1024
	repoRootPrefix := repoRoot
	if !strings.HasSuffix(repoRootPrefix, string(filepath.Separator)) {
		repoRootPrefix += string(filepath.Separator)
	}

	walkErr := filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				warnings = append(warnings, fmt.Sprintf("snapshot_warn: vanished during scan: %s", p))
				if rel, rerr := filepath.Rel(repoRoot, p); rerr == nil && rel != "." {
					markAncestorsDirty(filepath.ToSlash(rel))
				}
				return nil
			}
			return nil
		}
		if p == repoRoot {
			return nil
		}
		var rel string
		if strings.HasPrefix(p, repoRootPrefix) {
			rel = p[len(repoRootPrefix):]
		} else {
			var rerr error
			rel, rerr = filepath.Rel(repoRoot, p)
			if rerr != nil || rel == "." {
				return nil
			}
		}
		relSlash := filepath.ToSlash(rel)
		ft := d.Type()
		isDir := ft.IsDir()
		if matcher.IsExcludedDirect(relSlash, isDir) {
			markAncestorsDirty(relSlash)
			if isDir {
				return fs.SkipDir
			}
			return nil
		}
		if isDir {
			allDirs[relSlash] = struct{}{}
			return nil
		}
		// Classify via readdir d_type first (zero lstat syscalls on APFS/ext4/xfs);
		// os.Lstat runs in parallel across workers below without dereferencing symlinks.
		entryType := "file"
		if ft&os.ModeSymlink != 0 {
			entryType = "symlink"
		} else if !ft.IsRegular() {
			markAncestorsDirty(relSlash)
			return nil
		}
		entries = append(entries, scannedEntry{absPath: p, relPath: relSlash, typ: entryType})
		topDir := "."
		if slash := strings.IndexByte(relSlash, '/'); slash > 0 {
			topDir = relSlash[:slash]
		}
		dirCounts[topDir]++

		if len(entries) > opts.MaxFiles {
			return fmt.Errorf("repo exceeds max_files (%d); add heavy directories to .aguardignore (top dirs: %s)", opts.MaxFiles, formatTopDirCounts(dirCounts))
		}
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	if len(entries) > 0 {
		statWorkers := workers * 2
		if statWorkers < 8 {
			statWorkers = 8
		}
		if statWorkers > 16 {
			statWorkers = 16
		}
		if statWorkers > len(entries) {
			statWorkers = len(entries)
		}
		statInfos := make([]fs.FileInfo, len(entries))
		statErrs := make([]error, len(entries))
		var statIdx atomic.Int64
		var statWg sync.WaitGroup
		statWg.Add(statWorkers)
		for i := 0; i < statWorkers; i++ {
			go func() {
				defer statWg.Done()
				for {
					idx := int(statIdx.Add(1) - 1)
					if idx >= len(entries) {
						return
					}
					statInfos[idx], statErrs[idx] = os.Lstat(entries[idx].absPath)
				}
			}()
		}
		statWg.Wait()

		filtered := entries[:0]
		for i, e := range entries {
			if err := statErrs[i]; err != nil {
				markAncestorsDirty(e.relPath)
				if os.IsNotExist(err) {
					warnings = append(warnings, fmt.Sprintf("snapshot_warn: vanished during lstat: %s", e.relPath))
				}
				continue
			}
			info := statInfos[i]
			if info.Mode()&os.ModeSymlink != 0 {
				e.typ = "symlink"
			} else if !info.Mode().IsRegular() {
				markAncestorsDirty(e.relPath)
				continue
			} else {
				e.typ = "file"
				totalBytes += info.Size()
				topDir := "."
				if slash := strings.IndexByte(e.relPath, '/'); slash > 0 {
					topDir = e.relPath[:slash]
				}
				dirSizes[topDir] += info.Size()
			}
			e.info = info
			filtered = append(filtered, e)
		}
		entries = filtered
		if totalBytes > maxBytes {
			return nil, fmt.Errorf("repo exceeds max_repo_mb (%d MB); add heavy directories to .aguardignore (top dirs: %s)", opts.MaxRepoMB, formatTopDirs(dirSizes))
		}
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].relPath < entries[j].relPath })

	if backend != BackendCAS {
		if err := os.MkdirAll(storagePath, 0o700); err != nil {
			warnings = append(warnings, fmt.Sprintf("snapshot_warn: cannot create CoW dir %s (%v); falling back to cas", storagePath, err))
			backend = BackendCAS
			storagePath = BackendCAS
		}
	}

	objectsDir := filepath.Join(opts.HomeDir, "objects")
	clonedSubtrees := make(map[string]struct{})
	if backend == BackendCAS {
		if err := os.MkdirAll(objectsDir, 0o700); err != nil {
			return nil, fmt.Errorf("create objects dir: %w", err)
		}
	} else {
		// On APFS, atomically clone highest clean subtrees (zero excluded/non-regular descendants)
		// in a single clonefile(2) syscall each, eliminating thousands of per-file metadata locks.
		if backend == BackendAPFSClonefile && len(allDirs) > 0 {
			var cleanRoots []string
			for d := range allDirs {
				if dirtyDirs[d] {
					continue
				}
				parent := ""
				if slash := strings.LastIndexByte(d, '/'); slash > 0 {
					parent = d[:slash]
				}
				if dirtyDirs[parent] {
					cleanRoots = append(cleanRoots, d)
				}
			}
			sort.Strings(cleanRoots)
			for _, relDir := range cleanRoots {
				dstDir := filepath.Join(storagePath, filepath.FromSlash(relDir))
				if err := os.MkdirAll(filepath.Dir(dstDir), 0o700); err != nil {
					continue
				}
				if err := cloneDirCoW(filepath.Join(repoRoot, filepath.FromSlash(relDir)), dstDir); err == nil {
					clonedSubtrees[relDir] = struct{}{}
				} else {
					// Fall back to per-file cloning for this subtree.
					markAncestorsDirty(relDir)
					dirtyDirs[relDir] = true
				}
			}
		}

		// Pre-create unique parent dirs only for files not already covered by a cloned subtree.
		dirCache := make(map[string]struct{})
		var needDirs []string
		for _, e := range entries {
			if e.typ != "file" {
				continue
			}
			if isUnderClonedSubtree(e.relPath, clonedSubtrees) {
				continue
			}
			slash := strings.LastIndexByte(e.relPath, '/')
			if slash <= 0 {
				continue
			}
			relDir := e.relPath[:slash]
			if _, ok := dirCache[relDir]; !ok {
				dirCache[relDir] = struct{}{}
				needDirs = append(needDirs, relDir)
			}
		}
		if len(needDirs) > 0 {
			sort.Strings(needDirs)
			created := make(map[string]struct{}, len(needDirs))
			for _, relDir := range needDirs {
				if _, ok := created[relDir]; ok {
					continue
				}
				fullDir := filepath.Join(storagePath, filepath.FromSlash(relDir))
				if err := os.MkdirAll(fullDir, 0o700); err != nil {
					return nil, fmt.Errorf("mkdir snapshot parent %s: %w", fullDir, err)
				}
				cur := relDir
				for {
					created[cur] = struct{}{}
					slash := strings.LastIndexByte(cur, '/')
					if slash <= 0 {
						break
					}
					cur = cur[:slash]
				}
			}
		}
	}

	type workResult struct {
		file      store.SnapshotFile
		cacheUpd  store.StatCacheEntry
		hasCache  bool
		skip      bool
		warning   string
		err       error
		cloneFail bool
	}

	results := make([]workResult, len(entries))
	updatedAt := time.Now().UTC().Format(time.RFC3339Nano)
	racyCutoffNS := snapshotStartNS - int64(RacyStatWindow)

	if cacheDone != nil {
		<-cacheDone
		cacheJoined = true
		if cacheErr != nil {
			warnings = append(warnings, fmt.Sprintf("snapshot_warn: failed to load stat_cache (%v); hashing all files", cacheErr))
			cache = nil
		}
	}

	var (
		nextIdx     atomic.Int64
		cloneFailed atomic.Bool
		fatalErr    atomic.Bool
		wg          sync.WaitGroup
	)
	if workers > len(entries) && len(entries) > 0 {
		workers = len(entries)
	}
	if workers < 1 {
		workers = 1
	}

	runWorker := func() {
		defer wg.Done()
		for {
			if fatalErr.Load() || (backend != BackendCAS && cloneFailed.Load()) {
				return
			}
			idx := int(nextIdx.Add(1) - 1)
			if idx >= len(entries) {
				return
			}
			e := entries[idx]
			if e.typ == "symlink" {
				target, err := os.Readlink(e.absPath)
				if err != nil {
					if os.IsNotExist(err) {
						results[idx].skip = true
						continue
					}
					results[idx].skip = true
					results[idx].warning = fmt.Sprintf("snapshot_warn: readlink failed for %s: %v", e.relPath, err)
					continue
				}
				tsum := sha256.Sum256([]byte(target))
				tHex := hex.EncodeToString(tsum[:])
				results[idx].file = store.SnapshotFile{
					SnapshotID:    snapID,
					RelPath:       e.relPath,
					EntryType:     "symlink",
					SHA256:        tHex,
					SymlinkTarget: target,
					SizeBytes:     int64(len(target)),
					Mode:          uint32(e.info.Mode().Perm()),
					MtimeUnixNS:   e.info.ModTime().UnixNano(),
				}
				continue
			}

			key, hasKey := extractStatKey(e.info)
			var cached store.StatCacheEntry
			var hasCached bool
			if cache != nil {
				cached, hasCached = cache[e.relPath]
			}
			hit := !opts.NoStatCache && statCacheHit(cached, hasCached, key, hasKey, snapshotStartNS, backend, opts.HomeDir)

			var shaHex string
			var size int64
			var err error
			if backend == BackendCAS {
				if hit {
					shaHex = cached.SHA256
					size = e.info.Size()
				} else {
					shaHex, size, err = storeCASObject(objectsDir, e.absPath)
				}
			} else {
				dst := filepath.Join(storagePath, filepath.FromSlash(e.relPath))
				if !isUnderClonedSubtree(e.relPath, clonedSubtrees) {
					if cerr := cloneFileCoWNew(e.absPath, dst, e.info.Mode().Perm()); cerr != nil {
						if errors.Is(cerr, os.ErrNotExist) {
							results[idx].skip = true
							results[idx].warning = fmt.Sprintf("snapshot_warn: file vanished during capture: %s", e.relPath)
							continue
						}
						results[idx].cloneFail = true
						results[idx].warning = fmt.Sprintf("snapshot_warn: clonefile failed on %s (%v); falling back to cas", e.relPath, cerr)
						cloneFailed.Store(true)
						return
					}
				}
				if hit {
					shaHex = cached.SHA256
					size = e.info.Size()
				} else {
					shaHex, size, err = hashFile(dst)
				}
			}
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					results[idx].skip = true
					results[idx].warning = fmt.Sprintf("snapshot_warn: file vanished during capture: %s", e.relPath)
					continue
				}
				results[idx].err = fmt.Errorf("snapshot file %s: %w", e.relPath, err)
				fatalErr.Store(true)
				return
			}
			results[idx].file = store.SnapshotFile{
				SnapshotID:  snapID,
				RelPath:     e.relPath,
				EntryType:   "file",
				SHA256:      shaHex,
				SizeBytes:   size,
				Mode:        uint32(e.info.Mode().Perm()),
				MtimeUnixNS: e.info.ModTime().UnixNano(),
			}
			// Only populate stat_cache for entries strictly outside the 2s racy-git window.
			if !hit && hasKey && key.MtimeUnixNS < racyCutoffNS {
				results[idx].hasCache = true
				results[idx].cacheUpd = store.StatCacheEntry{
					RepoHash:    repoHash,
					RelPath:     e.relPath,
					Dev:         key.Dev,
					Ino:         key.Ino,
					SizeBytes:   size,
					MtimeUnixNS: key.MtimeUnixNS,
					Mode:        key.Mode,
					SHA256:      shaHex,
					UpdatedAt:   updatedAt,
				}
			}
		}
	}

	if len(entries) > 0 {
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go runWorker()
		}
		wg.Wait()
	}

	// Graceful fallback to CAS if native CoW failed mid-snapshot (e.g. ENOTSUP).
	if cloneFailed.Load() {
		for _, r := range results {
			if r.cloneFail && r.warning != "" {
				warnings = append(warnings, r.warning)
				break
			}
		}
		_ = os.RemoveAll(filepath.Dir(storagePath))
		backend = BackendCAS
		storagePath = BackendCAS
		if mkErr := os.MkdirAll(objectsDir, 0o700); mkErr != nil {
			return nil, mkErr
		}
		results = make([]workResult, len(entries))
		nextIdx.Store(0)
		fatalErr.Store(false)
		cloneFailed.Store(false)
		if len(entries) > 0 {
			wg.Add(workers)
			for i := 0; i < workers; i++ {
				go runWorker()
			}
			wg.Wait()
		}
	}

	manifest := make([]store.SnapshotFile, 0, len(entries))
	cacheUpdates := make([]store.StatCacheEntry, 0, len(entries))
	var apparentBytes int64
	var fileCount int64
	treeHash := sha256.New()
	var lineBuf []byte

	for _, r := range results {
		if r.err != nil {
			if backend != BackendCAS {
				_ = os.RemoveAll(filepath.Dir(storagePath))
			}
			return nil, r.err
		}
		if r.warning != "" {
			warnings = append(warnings, r.warning)
		}
		if r.skip || r.file.RelPath == "" {
			continue
		}
		manifest = append(manifest, r.file)
		if r.hasCache {
			cacheUpdates = append(cacheUpdates, r.cacheUpd)
		}
		lineBuf = lineBuf[:0]
		lineBuf = append(lineBuf, r.file.RelPath...)
		lineBuf = append(lineBuf, '|')
		lineBuf = append(lineBuf, r.file.EntryType...)
		lineBuf = append(lineBuf, '|')
		lineBuf = append(lineBuf, r.file.SHA256...)
		lineBuf = append(lineBuf, '|')
		lineBuf = strconv.AppendUint(lineBuf, uint64(r.file.Mode), 8)
		lineBuf = append(lineBuf, '\n')
		_, _ = treeHash.Write(lineBuf)
		if r.file.EntryType == "file" {
			apparentBytes += r.file.SizeBytes
		}
		fileCount++
	}

	var sessNull sql.NullString
	if opts.SessionID != "" {
		sessNull = sql.NullString{String: opts.SessionID, Valid: true}
	}
	snap := store.Snapshot{
		ID:            snapID,
		RepoHash:      repoHash,
		RepoPath:      repoRoot,
		SessionID:     sessNull,
		Trigger:       opts.Trigger,
		CowBackend:    backend,
		StoragePath:   storagePath,
		TreeSHA256:    hex.EncodeToString(treeHash.Sum(nil)),
		FileCount:     fileCount,
		ApparentBytes: apparentBytes,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Keep:          opts.Keep,
		Status:        "ready",
	}
	if err := opts.Store.CreateSnapshotWithCache(snap, manifest, cacheUpdates); err != nil {
		if backend != BackendCAS {
			_ = os.RemoveAll(filepath.Dir(storagePath))
		}
		return nil, fmt.Errorf("save snapshot metadata: %w", err)
	}
	return &Result{Snapshot: snap, Warnings: warnings}, nil
}

func isUnderClonedSubtree(relPath string, cloned map[string]struct{}) bool {
	if len(cloned) == 0 {
		return false
	}
	cur := relPath
	for {
		slash := strings.LastIndexByte(cur, '/')
		if slash <= 0 {
			return false
		}
		cur = cur[:slash]
		if _, ok := cloned[cur]; ok {
			return true
		}
	}
}

func backfillCAS(repoRoot, objectsDir string, manifest []store.SnapshotFile) error {
	for _, m := range manifest {
		if m.EntryType != "file" {
			continue
		}
		if _, _, err := storeCASObject(objectsDir, filepath.Join(repoRoot, filepath.FromSlash(m.RelPath))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// CASObjectPath returns ~/.agent-guardrails/objects/<2hex>/<sha256>.
func CASObjectPath(homeDir, shaHex string) string {
	if len(shaHex) < 2 {
		return filepath.Join(homeDir, "objects", shaHex)
	}
	return filepath.Join(homeDir, "objects", shaHex[:2], shaHex)
}

func storeCASObject(objectsDir, srcPath string) (string, int64, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	tmp, err := os.CreateTemp(objectsDir, ".obj-tmp-*")
	if err != nil {
		return "", 0, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(h, tmp), f)
	if err != nil {
		_ = tmp.Close()
		return "", 0, err
	}
	// Skip 0400 on Windows: FILE_ATTRIBUTE_READONLY blocks concurrent rename dedup and os.RemoveAll/GC.
	if runtime.GOOS != "windows" {
		if err := tmp.Chmod(0o400); err != nil {
			_ = tmp.Close()
			return "", 0, err
		}
	}
	if err := tmp.Close(); err != nil {
		return "", 0, err
	}

	shaHex := hex.EncodeToString(h.Sum(nil))
	shardDir := filepath.Join(objectsDir, shaHex[:2])
	dst := filepath.Join(shardDir, shaHex)
	if _, err := os.Stat(dst); err == nil {
		// Already deduplicated on disk.
		return shaHex, n, nil
	}
	if err := os.MkdirAll(shardDir, 0o700); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		if _, statErr := os.Stat(dst); statErr == nil {
			return shaHex, n, nil
		}
		return "", 0, err
	}
	cleanup = false
	return shaHex, n, nil
}

// HashFile computes SHA-256 hex digest and size of path.
func HashFile(path string) (string, int64, error) {
	return hashFile(path)
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// BlobSourcePath resolves the backing file path for a snapshot file entry.
func BlobSourcePath(homeDir string, snap *store.Snapshot, f store.SnapshotFile) string {
	if snap.CowBackend == BackendCAS {
		return CASObjectPath(homeDir, f.SHA256)
	}
	return filepath.Join(snap.StoragePath, filepath.FromSlash(f.RelPath))
}

// VerifyIntegrity checks that every regular file matching the predicate exists and
// matches its recorded SHA-256 hash BEFORE undo mutates the repo.
func VerifyIntegrity(homeDir string, snap *store.Snapshot, files []store.SnapshotFile, filter func(relPath string) bool) error {
	for _, f := range files {
		if f.EntryType != "file" {
			continue
		}
		if filter != nil && !filter(f.RelPath) {
			continue
		}
		src := BlobSourcePath(homeDir, snap, f)
		actualSHA, _, err := hashFile(src)
		if err != nil {
			return fmt.Errorf("snapshot integrity check failed: missing blob for %s (sha256=%s, path=%s): %w", f.RelPath, f.SHA256, src, err)
		}
		if actualSHA != f.SHA256 {
			return fmt.Errorf("snapshot integrity check failed: corrupt blob for %s (expected=%s actual=%s path=%s)", f.RelPath, f.SHA256, actualSHA, src)
		}
	}
	return nil
}

func formatTopDirs(dirSizes map[string]int64) string {
	type kv struct {
		dir  string
		size int64
	}
	items := make([]kv, 0, len(dirSizes))
	for k, v := range dirSizes {
		items = append(items, kv{k, v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].size > items[j].size })
	if len(items) > 5 {
		items = items[:5]
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s=%dMB", it.dir, it.size/(1024*1024)))
	}
	return strings.Join(parts, ", ")
}

func formatTopDirCounts(dirCounts map[string]int) string {
	type kv struct {
		dir   string
		count int
	}
	items := make([]kv, 0, len(dirCounts))
	for k, v := range dirCounts {
		items = append(items, kv{k, v})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].count > items[j].count })
	if len(items) > 5 {
		items = items[:5]
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s=%dfiles", it.dir, it.count))
	}
	return strings.Join(parts, ", ")
}

// CloneOrCopyTo clones via native CoW when possible, otherwise copies bytes to dst atomically.
func CloneOrCopyTo(src, dst string, mode os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Ensure existing read-only directory/file won't block rename.
	if info, err := os.Lstat(dst); err == nil {
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
		} else if info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(dst, info.Mode().Perm()|0o200)
		}
	}
	tmp, err := os.CreateTemp(dir, ".aguard-restore-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_ = tmp.Close()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := cloneFileCoW(src, tmpName, mode); err != nil {
		// Copy bytes fallback.
		sf, oerr := os.Open(src)
		if oerr != nil {
			return oerr
		}
		df, oerr := os.OpenFile(tmpName, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if oerr != nil {
			_ = sf.Close()
			return oerr
		}
		_, cerr := io.Copy(df, sf)
		_ = sf.Close()
		if cerr != nil {
			_ = df.Close()
			return cerr
		}
		if err := df.Close(); err != nil {
			return err
		}
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
