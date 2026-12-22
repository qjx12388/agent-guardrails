package diffundo

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/agent-guardrails/aguard/internal/config"
	"github.com/agent-guardrails/aguard/internal/ignore"
	"github.com/agent-guardrails/aguard/internal/snapshot"
	"github.com/agent-guardrails/aguard/internal/store"
)

// FileChange describes a difference between a snapshot and the current working tree.
type FileChange struct {
	RelPath  string `json:"rel_path"`
	Kind     string `json:"kind"` // added|modified|deleted|mode
	OldType  string `json:"old_type,omitempty"`
	NewType  string `json:"new_type,omitempty"`
	OldSize  int64  `json:"old_size,omitempty"`
	NewSize  int64  `json:"new_size,omitempty"`
	OldMode  uint32 `json:"old_mode,omitempty"`
	NewMode  uint32 `json:"new_mode,omitempty"`
	IsBinary bool   `json:"is_binary,omitempty"`
	DiffText string `json:"diff_text,omitempty"`
}

// DiffResult summarizes changes between a snapshot and current working tree.
type DiffResult struct {
	SchemaVersion string       `json:"schema_version"`
	SnapshotID    string       `json:"snapshot_id"`
	RepoRoot   string       `json:"repo_root"`
	Added      int          `json:"added"`
	Modified   int          `json:"modified"`
	Deleted    int          `json:"deleted"`
	ModeOnly   int          `json:"mode_only"`
	Changes    []FileChange `json:"changes"`
}

// UndoOptions configures rollback execution.
type UndoOptions struct {
	HomeDir    string
	RepoRoot   string
	Store      *store.Store
	SnapshotID string // empty -> latest pre-run / non-pre-undo
	PathGlob   string
	DryRun     bool
	Exclude    []string
	CowBackend string
}

// UndoAction describes a single planned or executed file rollback action.
type UndoAction struct {
	RelPath string `json:"rel_path"`
	Action  string `json:"action"` // restore|recreate|delete|symlink
}

// UndoResult summarizes an undo run (or dry-run plan).
type UndoResult struct {
	SchemaVersion    string       `json:"schema_version"`
	TargetSnapshotID string       `json:"target_snapshot_id"`
	PreUndoID        string       `json:"pre_undo_snapshot_id,omitempty"`
	DryRun           bool         `json:"dry_run"`
	Restored         int          `json:"restored"`
	Recreated        int          `json:"recreated"`
	Deleted          int          `json:"deleted"`
	Actions          []UndoAction `json:"actions"`
}

type workEntry struct {
	typ           string
	sha256        string
	symlinkTarget string
	size          int64
	mode          uint32
}

// Diff compares snapshot snap against current working tree in repoRoot.
func Diff(homeDir, repoRoot string, st *store.Store, snap *store.Snapshot, pathGlob string, extraExclude []string, includeText bool, maxLines int) (*DiffResult, error) {
	files, err := st.GetSnapshotFiles(snap.ID)
	if err != nil {
		return nil, err
	}
	matcher := ignore.Load(repoRoot, true, extraExclude)
	snapMap := make(map[string]store.SnapshotFile, len(files))
	for _, f := range files {
		if pathGlob != "" && !ignore.MatchPathGlob(pathGlob, f.RelPath) {
			continue
		}
		snapMap[f.RelPath] = f
	}
	curMap, err := scanWorkingTree(repoRoot, matcher, pathGlob)
	if err != nil {
		return nil, err
	}

	allPaths := make(map[string]struct{}, len(snapMap)+len(curMap))
	for k := range snapMap {
		allPaths[k] = struct{}{}
	}
	for k := range curMap {
		allPaths[k] = struct{}{}
	}
	sorted := make([]string, 0, len(allPaths))
	for k := range allPaths {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	res := &DiffResult{
		SchemaVersion: "1",
		SnapshotID:    snap.ID,
		RepoRoot:      repoRoot,
	}
	remainingLines := maxLines
	if remainingLines <= 0 {
		remainingLines = 2000
	}

	for _, rel := range sorted {
		oldF, inSnap := snapMap[rel]
		curF, inCur := curMap[rel]

		if inSnap && !inCur {
			res.Deleted++
			ch := FileChange{RelPath: rel, Kind: "deleted", OldType: oldF.EntryType, OldSize: oldF.SizeBytes, OldMode: oldF.Mode}
			if includeText && oldF.EntryType == "file" && remainingLines > 0 {
				oldBytes, _ := os.ReadFile(snapshot.BlobSourcePath(homeDir, snap, oldF))
				text, bin := formatDiff(rel, oldBytes, nil, oldF.SizeBytes, 0)
				ch.IsBinary = bin
				ch.DiffText, remainingLines = capLines(text, remainingLines)
			}
			res.Changes = append(res.Changes, ch)
			continue
		}
		if !inSnap && inCur {
			res.Added++
			ch := FileChange{RelPath: rel, Kind: "added", NewType: curF.typ, NewSize: curF.size, NewMode: curF.mode}
			if includeText && curF.typ == "file" && remainingLines > 0 {
				newBytes, _ := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
				text, bin := formatDiff(rel, nil, newBytes, 0, curF.size)
				ch.IsBinary = bin
				ch.DiffText, remainingLines = capLines(text, remainingLines)
			}
			res.Changes = append(res.Changes, ch)
			continue
		}

		// Present in both.
		sameContent := oldF.EntryType == curF.typ && oldF.SHA256 == curF.sha256
		sameMode := oldF.Mode == curF.mode
		if sameContent && sameMode {
			continue
		}
		if sameContent && !sameMode {
			res.ModeOnly++
			res.Changes = append(res.Changes, FileChange{
				RelPath: rel, Kind: "mode", OldType: oldF.EntryType, NewType: curF.typ,
				OldSize: oldF.SizeBytes, NewSize: curF.size, OldMode: oldF.Mode, NewMode: curF.mode,
			})
			continue
		}

		res.Modified++
		ch := FileChange{
			RelPath: rel, Kind: "modified", OldType: oldF.EntryType, NewType: curF.typ,
			OldSize: oldF.SizeBytes, NewSize: curF.size, OldMode: oldF.Mode, NewMode: curF.mode,
		}
		if includeText && remainingLines > 0 {
			if oldF.EntryType == "symlink" || curF.typ == "symlink" {
				ch.DiffText, remainingLines = capLines(fmt.Sprintf("--- a/%s (%s:%s)\n+++ b/%s (%s:%s)\n",
					rel, oldF.EntryType, oldF.SymlinkTarget, rel, curF.typ, curF.symlinkTarget), remainingLines)
			} else {
				oldBytes, _ := os.ReadFile(snapshot.BlobSourcePath(homeDir, snap, oldF))
				newBytes, _ := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
				text, bin := formatDiff(rel, oldBytes, newBytes, oldF.SizeBytes, curF.size)
				ch.IsBinary = bin
				ch.DiffText, remainingLines = capLines(text, remainingLines)
			}
		}
		res.Changes = append(res.Changes, ch)
	}
	return res, nil
}

// Undo reconciles repoRoot back to the target snapshot safely:
// 1. Pre-flight SHA-256 verification of all blobs to restore (zero mutations on corruption).
// 2. Mandatory pre-undo safety snapshot (unless DryRun).
// 3. Atomic temp-file + rename restore; symlink-escape safe; excludes untouched.
func Undo(opts UndoOptions) (*UndoResult, error) {
	repoRoot, err := snapshot.DetectRepoRoot(opts.RepoRoot)
	if err != nil {
		return nil, err
	}
	repoHash := snapshot.RepoHash(repoRoot)

	var target *store.Snapshot
	if opts.SnapshotID != "" {
		target, err = opts.Store.GetSnapshot(opts.SnapshotID)
		if err != nil {
			return nil, fmt.Errorf("snapshot %q not found: %w", opts.SnapshotID, err)
		}
	} else {
		target, err = opts.Store.LatestSnapshot(repoHash, true)
		if err != nil {
			return nil, fmt.Errorf("no ready snapshot found for %s: %w", repoRoot, err)
		}
	}
	if target.Status != "ready" {
		return nil, fmt.Errorf("snapshot %s is not ready (status=%s)", target.ID, target.Status)
	}

	files, err := opts.Store.GetSnapshotFiles(target.ID)
	if err != nil {
		return nil, err
	}
	matcher := ignore.Load(repoRoot, true, opts.Exclude)
	filter := func(rel string) bool {
		if matcher.IsExcluded(rel, false) {
			return false
		}
		return ignore.MatchPathGlob(opts.PathGlob, rel)
	}

	// Compute plan.
	snapMap := make(map[string]store.SnapshotFile, len(files))
	for _, f := range files {
		if !filter(f.RelPath) {
			continue
		}
		snapMap[f.RelPath] = f
	}
	curMap, err := scanWorkingTree(repoRoot, matcher, opts.PathGlob)
	if err != nil {
		return nil, err
	}

	// Pre-flight integrity verification BEFORE any mutation (even before pre-undo snapshot).
	if err := snapshot.VerifyIntegrity(opts.HomeDir, target, files, func(rel string) bool {
		f, ok := snapMap[rel]
		if !ok {
			return false
		}
		cur, inCur := curMap[rel]
		return !inCur || cur.typ != f.EntryType || cur.sha256 != f.SHA256
	}); err != nil {
		return nil, err
	}

	res := &UndoResult{
		SchemaVersion:    "1",
		TargetSnapshotID: target.ID,
		DryRun:           opts.DryRun,
	}

	// Collect deterministic actions.
	allKeys := make(map[string]struct{}, len(snapMap)+len(curMap))
	for k := range snapMap {
		allKeys[k] = struct{}{}
	}
	for k := range curMap {
		allKeys[k] = struct{}{}
	}
	sorted := make([]string, 0, len(allKeys))
	for k := range allKeys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)

	type op struct {
		rel    string
		action string
		snapF  store.SnapshotFile
	}
	var ops []op
	for _, rel := range sorted {
		sf, inSnap := snapMap[rel]
		cf, inCur := curMap[rel]
		if !inSnap && inCur {
			ops = append(ops, op{rel: rel, action: "delete"})
			res.Deleted++
			res.Actions = append(res.Actions, UndoAction{RelPath: rel, Action: "delete"})
			continue
		}
		if inSnap && !inCur {
			act := "recreate"
			if sf.EntryType == "symlink" {
				act = "symlink"
			}
			ops = append(ops, op{rel: rel, action: act, snapF: sf})
			res.Recreated++
			res.Actions = append(res.Actions, UndoAction{RelPath: rel, Action: act})
			continue
		}
		if sf.EntryType != cf.typ || sf.SHA256 != cf.sha256 || sf.Mode != cf.mode {
			act := "restore"
			if sf.EntryType == "symlink" {
				act = "symlink"
			}
			ops = append(ops, op{rel: rel, action: act, snapF: sf})
			res.Restored++
			res.Actions = append(res.Actions, UndoAction{RelPath: rel, Action: act})
		}
	}

	if opts.DryRun {
		return res, nil
	}

	// Mandatory pre-undo safety snapshot before touching a single file.
	preUndo, err := snapshot.Create(snapshot.Options{
		RepoRoot:     repoRoot,
		HomeDir:      opts.HomeDir,
		Store:        opts.Store,
		Trigger:      "pre-undo",
		RequestedCoW: opts.CowBackend,
		Exclude:      opts.Exclude,
	})
	if err != nil {
		return nil, fmt.Errorf("create mandatory pre-undo snapshot: %w", err)
	}
	res.PreUndoID = preUndo.Snapshot.ID

	// Execute delete actions first so files replaced by dirs/symlinks clear cleanly.
	for _, o := range ops {
		if o.action != "delete" {
			continue
		}
		dst, err := safeJoinWithinRepo(repoRoot, o.rel)
		if err != nil {
			return res, fmt.Errorf("undo aborted (pre-undo=%s): %w", res.PreUndoID, err)
		}
		ensureWritableParent(repoRoot, dst)
		if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
			return res, fmt.Errorf("undo delete %s failed (pre-undo=%s): %w", o.rel, res.PreUndoID, err)
		}
		pruneEmptyParents(repoRoot, filepath.Dir(dst))
	}

	// Execute restore/recreate/symlink actions.
	for _, o := range ops {
		if o.action == "delete" {
			continue
		}
		dst, err := safeJoinWithinRepo(repoRoot, o.rel)
		if err != nil {
			return res, fmt.Errorf("undo aborted (pre-undo=%s): %w", res.PreUndoID, err)
		}
		if err := clearConflictingAncestors(repoRoot, o.rel); err != nil {
			return res, fmt.Errorf("undo parent safety %s failed (pre-undo=%s): %w", o.rel, res.PreUndoID, err)
		}
		ensureWritableParent(repoRoot, dst)

		if o.snapF.EntryType == "symlink" {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return res, fmt.Errorf("undo symlink mkdir %s failed (pre-undo=%s): %w", o.rel, res.PreUndoID, err)
			}
			_ = os.RemoveAll(dst)
			if err := os.Symlink(o.snapF.SymlinkTarget, dst); err != nil {
				return res, fmt.Errorf("undo symlink %s failed (pre-undo=%s): %w", o.rel, res.PreUndoID, err)
			}
			continue
		}

		src := snapshot.BlobSourcePath(opts.HomeDir, target, o.snapF)
		mode := os.FileMode(o.snapF.Mode) & os.ModePerm
		if mode == 0 {
			mode = 0o644
		}
		if err := snapshot.CloneOrCopyTo(src, dst, mode); err != nil {
			return res, fmt.Errorf("undo restore %s failed (pre-undo=%s): %w", o.rel, res.PreUndoID, err)
		}
	}

	return res, nil
}

// safeJoinWithinRepo joins rel to repoRoot and verifies no existing parent component
// is a symlink escaping repoRoot.
func safeJoinWithinRepo(repoRoot, rel string) (string, error) {
	if strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		clean := filepath.Clean(filepath.FromSlash(rel))
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			return "", fmt.Errorf("refusing unsafe relative path %q", rel)
		}
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	cur := repoRoot
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "" || parts[i] == "." {
			continue
		}
		cur = filepath.Join(cur, parts[i])
		info, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				break
			}
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			// Refuse traversing a symlink parent during undo.
			target, _ := os.Readlink(cur)
			return "", fmt.Errorf("refusing to traverse symlink directory %q -> %q during undo", cur, target)
		}
	}
	return filepath.Join(repoRoot, filepath.FromSlash(rel)), nil
}

// clearConflictingAncestors unlinks a regular file or symlink sitting where a snapshot directory belongs.
func clearConflictingAncestors(repoRoot, rel string) error {
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	cur := repoRoot
	for i := 0; i < len(parts)-1; i++ {
		if parts[i] == "" || parts[i] == "." {
			continue
		}
		cur = filepath.Join(cur, parts[i])
		info, err := os.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			if err := os.Remove(cur); err != nil {
				return err
			}
		}
	}
	return nil
}

func ensureWritableParent(repoRoot, dst string) {
	parent := filepath.Dir(dst)
	if strings.HasPrefix(parent, repoRoot) {
		if info, err := os.Stat(parent); err == nil && info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(parent, info.Mode().Perm()|0o200)
		}
	}
	_ = config.MakeWritable(dst)
}

func pruneEmptyParents(repoRoot, dir string) {
	cleanRoot := filepath.Clean(repoRoot)
	cur := filepath.Clean(dir)
	for cur != cleanRoot && strings.HasPrefix(cur, cleanRoot+string(filepath.Separator)) {
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(cur); err != nil {
			return
		}
		cur = filepath.Dir(cur)
	}
}

func scanWorkingTree(repoRoot string, matcher *ignore.Matcher, pathGlob string) (map[string]workEntry, error) {
	out := make(map[string]workEntry)
	err := filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil || rel == "." {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if matcher.IsExcluded(relSlash, d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if pathGlob != "" && !ignore.MatchPathGlob(pathGlob, relSlash) {
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return nil
			}
			sum := sha256.Sum256([]byte(target))
			out[relSlash] = workEntry{
				typ:           "symlink",
				sha256:        hex.EncodeToString(sum[:]),
				symlinkTarget: target,
				size:          int64(len(target)),
				mode:          uint32(info.Mode().Perm()),
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		sha, size, err := snapshot.HashFile(p)
		if err != nil {
			return nil
		}
		out[relSlash] = workEntry{
			typ:    "file",
			sha256: sha,
			size:   size,
			mode:   uint32(info.Mode().Perm()),
		}
		return nil
	})
	return out, err
}

func isBinary(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	check := data
	if len(check) > 8192 {
		check = check[:8192]
	}
	if bytes.IndexByte(check, 0) >= 0 {
		return true
	}
	return !utf8.Valid(check)
}

func formatDiff(rel string, oldData, newData []byte, oldSize, newSize int64) (string, bool) {
	if isBinary(oldData) || isBinary(newData) {
		return fmt.Sprintf("binary file differs (%d -> %d bytes)\n", oldSize, newSize), true
	}
	oldLines := splitLines(string(oldData))
	newLines := splitLines(string(newData))
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", rel, rel)
	if len(oldLines) == 0 && len(newLines) > 0 {
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(newLines))
		for _, l := range newLines {
			b.WriteByte('+')
			b.WriteString(l)
			b.WriteByte('\n')
		}
		return b.String(), false
	}
	if len(newLines) == 0 && len(oldLines) > 0 {
		fmt.Fprintf(&b, "@@ -1,%d +0,0 @@\n", len(oldLines))
		for _, l := range oldLines {
			b.WriteByte('-')
			b.WriteString(l)
			b.WriteByte('\n')
		}
		return b.String(), false
	}
	// Trim common prefix/suffix for crisp unified diff on small/medium files.
	p := 0
	for p < len(oldLines) && p < len(newLines) && oldLines[p] == newLines[p] {
		p++
	}
	s := 0
	for s < len(oldLines)-p && s < len(newLines)-p && oldLines[len(oldLines)-1-s] == newLines[len(newLines)-1-s] {
		s++
	}
	ctxStart := p - 2
	if ctxStart < 0 {
		ctxStart = 0
	}
	oldEnd := len(oldLines) - s
	newEnd := len(newLines) - s
	ctxEndOld := oldEnd + 2
	if ctxEndOld > len(oldLines) {
		ctxEndOld = len(oldLines)
	}
	ctxEndNew := newEnd + 2
	if ctxEndNew > len(newLines) {
		ctxEndNew = len(newLines)
	}
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", ctxStart+1, ctxEndOld-ctxStart, ctxStart+1, ctxEndNew-ctxStart)
	for i := ctxStart; i < p; i++ {
		b.WriteByte(' ')
		b.WriteString(oldLines[i])
		b.WriteByte('\n')
	}
	for i := p; i < oldEnd; i++ {
		b.WriteByte('-')
		b.WriteString(oldLines[i])
		b.WriteByte('\n')
	}
	for i := p; i < newEnd; i++ {
		b.WriteByte('+')
		b.WriteString(newLines[i])
		b.WriteByte('\n')
	}
	for i := oldEnd; i < ctxEndOld; i++ {
		b.WriteByte(' ')
		b.WriteString(oldLines[i])
		b.WriteByte('\n')
	}
	return b.String(), false
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

func capLines(text string, remaining int) (string, int) {
	lines := strings.Split(text, "\n")
	if len(lines) <= remaining {
		return text, remaining - len(lines)
	}
	kept := append(lines[:remaining], "... (diff truncated by --max-lines)")
	return strings.Join(kept, "\n") + "\n", 0
}
