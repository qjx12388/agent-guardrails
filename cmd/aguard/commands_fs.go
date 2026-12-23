package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/agent-guardrails/aguard/internal/diffundo"
	"github.com/agent-guardrails/aguard/internal/pricing"
	"github.com/agent-guardrails/aguard/internal/snapshot"
	"github.com/agent-guardrails/aguard/internal/store"
)

func cmdSnapshot(args []string) int {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	label := fs.String("label", "manual", "snapshot trigger/label (e.g. pre-turn, manual)")
	repoFlag := fs.String("repo", "", "repository path (default current dir / git root)")
	cow := fs.String("cow-backend", "", "auto|apfs_clonefile|reflink|cas")
	workers := fs.Int("workers", 0, "parallel snapshot worker count (0 = auto)")
	noStatCache := fs.Bool("no-stat-cache", false, "force full SHA-256 re-hash on every file")
	keep := fs.Bool("keep", false, "mark snapshot exempt from gc")
	includeGit := fs.Bool("include-git", false, "include .git metadata")
	allowUnsafe := fs.Bool("allow-unsafe-root", false, "allow snapshotting / or $HOME")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	repoRoot, err := snapshot.DetectRepoRoot(*repoFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard snapshot: %v\n", err)
		return 1
	}
	env, code := openRuntime(repoRoot)
	if code != 0 {
		return code
	}
	defer env.store.Close()

	reqCoW := env.cfg.CowBackend
	if *cow != "" {
		reqCoW = *cow
	}
	reqWorkers := env.cfg.SnapshotWorkers
	if *workers > 0 {
		reqWorkers = *workers
	}
	res, err := snapshot.Create(snapshot.Options{
		RepoRoot:        repoRoot,
		HomeDir:         env.cfg.HomeDir,
		Store:           env.store,
		SessionID:       os.Getenv("AGUARD_SESSION_ID"),
		Trigger:         *label,
		RequestedCoW:    reqCoW,
		Exclude:         env.cfg.Exclude,
		IncludeGit:      *includeGit,
		AllowUnsafeRoot: *allowUnsafe,
		MaxFiles:        env.cfg.MaxFiles,
		MaxRepoMB:       env.cfg.MaxRepoMB,
		Keep:            *keep,
		Workers:         reqWorkers,
		NoStatCache:     *noStatCache,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard snapshot: %v\n", err)
		return 1
	}
	for _, w := range res.Warnings {
		fmt.Fprintf(os.Stderr, "[aguard] %s\n", w)
	}
	if *asJSON {
		type snapshotOut struct {
			SchemaVersion string `json:"schema_version"`
			store.Snapshot
		}
		b, _ := json.MarshalIndent(snapshotOut{SchemaVersion: "1", Snapshot: res.Snapshot}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("Created snapshot %s (backend=%s, files=%d, size=%s, trigger=%s)\n",
		res.Snapshot.ID, res.Snapshot.CowBackend, res.Snapshot.FileCount,
		formatBytes(res.Snapshot.ApparentBytes), res.Snapshot.Trigger)
	return 0
}

func cmdHistory(args []string) int {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	limit := fs.Int("limit", 20, "max snapshots to list")
	all := fs.Bool("all", false, "show snapshots across all repos")
	repoFlag := fs.String("repo", "", "repository path (default current dir / git root)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	repoHash := ""
	repoRoot := ""
	if !*all {
		var err error
		repoRoot, err = snapshot.DetectRepoRoot(*repoFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard history: %v\n", err)
			return 1
		}
		repoHash = snapshot.RepoHash(repoRoot)
	}
	env, code := openRuntime(repoRoot)
	if code != 0 {
		return code
	}
	defer env.store.Close()

	snaps, err := env.store.ListSnapshots(repoHash, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard history: %v\n", err)
		return 1
	}
	if *asJSON {
		if snaps == nil {
			snaps = []store.Snapshot{}
		}
		b, _ := json.MarshalIndent(map[string]any{
			"schema_version": "1",
			"snapshots":      snaps,
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if len(snaps) == 0 {
		fmt.Println("No snapshots recorded.")
		return 0
	}
	fmt.Printf("%-32s %-20s %-10s %-15s %6s %10s %10s %s\n", "SNAPSHOT_ID", "CREATED_AT", "TRIGGER", "BACKEND", "FILES", "DELTA", "COST", "SESSION")
	for _, s := range snaps {
		delta := "-"
		if !*all && repoRoot != "" {
			if dr, err := diffundo.Diff(env.cfg.HomeDir, repoRoot, env.store, &s, "", env.cfg.Exclude, false, 0); err == nil {
				delta = fmt.Sprintf("+%d/~%d/-%d", dr.Added, dr.Modified, dr.Deleted)
			}
		}
		sess := "-"
		if s.SessionID.Valid {
			sess = s.SessionID.String
		}
		ts := s.CreatedAt
		if len(ts) > 19 {
			ts = ts[:19]
		}
		cost := "-"
		if s.SessionCostND > 0 {
			cost = pricing.FormatNano(s.SessionCostND)
		}
		fmt.Printf("%-32s %-20s %-10s %-15s %6d %10s %10s %s\n",
			s.ID, ts, s.Trigger, s.CowBackend, s.FileCount, delta, cost, sess)
	}
	return 0
}

func cmdDiff(args []string) int {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	pathGlob := fs.String("path", "", "filter diff to matching path glob")
	statOnly := fs.Bool("stat", false, "summary counts only")
	maxLines := fs.Int("max-lines", 400, "maximum diff text lines to output")
	repoFlag := fs.String("repo", "", "repository path")
	asJSON := fs.Bool("json", false, "output JSON")
	diffBools := map[string]bool{"-stat": true, "--stat": true, "-json": true, "--json": true}
	diffVals := map[string]bool{"-path": true, "--path": true, "-max-lines": true, "--max-lines": true, "-repo": true, "--repo": true}
	if err := fs.Parse(reorderFlagArgs(args, diffBools, diffVals)); err != nil {
		return 2
	}
	snapID := ""
	if fs.NArg() > 0 {
		snapID = fs.Arg(0)
	}

	repoRoot, err := snapshot.DetectRepoRoot(*repoFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard diff: %v\n", err)
		return 1
	}
	env, code := openRuntime(repoRoot)
	if code != 0 {
		return code
	}
	defer env.store.Close()

	var snap *store.Snapshot
	if snapID != "" {
		snap, err = env.store.GetSnapshot(snapID)
	} else {
		snap, err = env.store.LatestSnapshot(snapshot.RepoHash(repoRoot), true)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard diff: %v\n", err)
		return 1
	}

	res, err := diffundo.Diff(env.cfg.HomeDir, repoRoot, env.store, snap, *pathGlob, env.cfg.Exclude, !*statOnly, *maxLines)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard diff: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("Diff vs %s (+%d added, ~%d modified, -%d deleted, %d mode-only)\n",
		res.SnapshotID, res.Added, res.Modified, res.Deleted, res.ModeOnly)
	for _, ch := range res.Changes {
		switch ch.Kind {
		case "added":
			fmt.Printf("  + %s\n", ch.RelPath)
		case "deleted":
			fmt.Printf("  - %s\n", ch.RelPath)
		case "modified":
			fmt.Printf("  ~ %s\n", ch.RelPath)
		case "mode":
			fmt.Printf("  m %s (%o -> %o)\n", ch.RelPath, ch.OldMode, ch.NewMode)
		}
		if !*statOnly && ch.DiffText != "" {
			fmt.Print(ch.DiffText)
		}
	}
	return 0
}

func cmdUndo(args []string) int {
	fs := flag.NewFlagSet("undo", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "preview rollback without modifying disk")
	pathGlob := fs.String("path", "", "restrict rollback to matching path glob")
	yes := fs.Bool("yes", false, "skip confirmation prompt")
	repoFlag := fs.String("repo", "", "repository path")
	cow := fs.String("cow-backend", "", "backend for mandatory pre-undo snapshot")
	asJSON := fs.Bool("json", false, "output JSON")
	undoBools := map[string]bool{"-dry-run": true, "--dry-run": true, "-yes": true, "--yes": true, "-json": true, "--json": true}
	undoVals := map[string]bool{"-path": true, "--path": true, "-repo": true, "--repo": true, "-cow-backend": true, "--cow-backend": true}
	if err := fs.Parse(reorderFlagArgs(args, undoBools, undoVals)); err != nil {
		return 2
	}
	snapID := ""
	if fs.NArg() > 0 {
		snapID = fs.Arg(0)
	}

	repoRoot, err := snapshot.DetectRepoRoot(*repoFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard undo: %v\n", err)
		return 1
	}
	if filepath.Clean(repoRoot) == string(filepath.Separator) {
		fmt.Fprintln(os.Stderr, "aguard undo: refusing to run undo against filesystem root")
		return 2
	}
	env, code := openRuntime(repoRoot)
	if code != 0 {
		return code
	}
	defer env.store.Close()

	reqCoW := env.cfg.CowBackend
	if *cow != "" {
		reqCoW = *cow
	}

	// If not --yes and not --dry-run and stdin is a TTY, preview & confirm when deleting >10 files.
	if !*dryRun && !*yes && isTerminal(os.Stdin) {
		plan, err := diffundo.Undo(diffundo.UndoOptions{
			HomeDir: env.cfg.HomeDir, RepoRoot: repoRoot, Store: env.store,
			SnapshotID: snapID, PathGlob: *pathGlob, DryRun: true, Exclude: env.cfg.Exclude, CowBackend: reqCoW,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "aguard undo: %v\n", err)
			return 1
		}
		if plan.Deleted > 10 {
			fmt.Printf("Undo %s will restore %d, recreate %d, and delete %d newly created files. Proceed? [y/N]: ",
				plan.TargetSnapshotID, plan.Restored, plan.Recreated, plan.Deleted)
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			ans := strings.ToLower(strings.TrimSpace(line))
			if ans != "y" && ans != "yes" {
				fmt.Println("Aborted.")
				return 0
			}
		}
	}

	res, err := diffundo.Undo(diffundo.UndoOptions{
		HomeDir:    env.cfg.HomeDir,
		RepoRoot:   repoRoot,
		Store:      env.store,
		SnapshotID: snapID,
		PathGlob:   *pathGlob,
		DryRun:     *dryRun,
		Exclude:    env.cfg.Exclude,
		CowBackend: reqCoW,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard undo: %v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.MarshalIndent(res, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	if res.DryRun {
		fmt.Printf("Dry-run undo to %s (no files modified): restore=%d recreate=%d delete=%d\n",
			res.TargetSnapshotID, res.Restored, res.Recreated, res.Deleted)
		for _, a := range res.Actions {
			fmt.Printf("  %-9s %s\n", a.Action, a.RelPath)
		}
		return 0
	}
	fmt.Printf("Rolled back to %s (pre-undo safety snapshot: %s): restore=%d recreate=%d delete=%d\n",
		res.TargetSnapshotID, res.PreUndoID, res.Restored, res.Recreated, res.Deleted)
	return 0
}

func cmdGC(args []string) int {
	fs := flag.NewFlagSet("gc", flag.ContinueOnError)
	apply := fs.Bool("apply", false, "actually delete expired snapshots, orphan blobs, and old logs")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	env, code := openRuntime("")
	if code != 0 {
		return code
	}
	defer env.store.Close()

	allSnaps, err := env.store.ListSnapshots("", 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "aguard gc: %v\n", err)
		return 1
	}
	cutoff := time.Now().UTC().Add(-time.Duration(env.cfg.RetentionDays) * 24 * time.Hour)
	perRepoCount := make(map[string]int)
	var candidateSnaps []store.Snapshot
	keepSet := make(map[string]bool)

	for _, s := range allSnaps {
		if s.Keep {
			keepSet[s.ID] = true
			continue
		}
		perRepoCount[s.RepoHash]++
		created, err := time.Parse(time.RFC3339Nano, s.CreatedAt)
		expired := err == nil && created.Before(cutoff)
		overLimit := env.cfg.MaxSnapshotsPerRepo > 0 && perRepoCount[s.RepoHash] > env.cfg.MaxSnapshotsPerRepo
		if expired || overLimit {
			candidateSnaps = append(candidateSnaps, s)
		} else {
			keepSet[s.ID] = true
		}
	}

	var reclaimBytes int64
	if *apply {
		for _, s := range candidateSnaps {
			if s.CowBackend != snapshot.BackendCAS && s.StoragePath != "" && s.StoragePath != snapshot.BackendCAS {
				snapDir := filepath.Dir(s.StoragePath)
				reclaimBytes += dirSizeBytes(snapDir)
				_ = os.RemoveAll(snapDir)
			}
			_ = env.store.DeleteSnapshot(s.ID)
		}
	} else {
		for _, s := range candidateSnaps {
			if s.CowBackend != snapshot.BackendCAS && s.StoragePath != "" && s.StoragePath != snapshot.BackendCAS {
				reclaimBytes += dirSizeBytes(filepath.Dir(s.StoragePath))
			}
		}
	}

	// Determine orphan CAS blobs.
	survivingSHAs := make(map[string]struct{})
	if *apply {
		survivingSHAs, _ = env.store.AllReferencedCASSHAs()
	} else {
		for _, s := range allSnaps {
			if !keepSet[s.ID] || s.CowBackend != snapshot.BackendCAS {
				continue
			}
			files, _ := env.store.GetSnapshotFiles(s.ID)
			for _, f := range files {
				if f.EntryType == "file" && f.SHA256 != "" {
					survivingSHAs[f.SHA256] = struct{}{}
				}
			}
		}
	}

	var orphanObjects []string
	var orphanBytes int64
	_ = filepath.WalkDir(env.cfg.ObjectsDir(), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".obj-tmp-") {
			if info, err := d.Info(); err == nil {
				orphanObjects = append(orphanObjects, p)
				orphanBytes += info.Size()
			}
			return nil
		}
		if _, ok := survivingSHAs[name]; !ok {
			if info, err := d.Info(); err == nil {
				orphanObjects = append(orphanObjects, p)
				orphanBytes += info.Size()
			}
		}
		return nil
	})
	reclaimBytes += orphanBytes

	if *apply {
		for _, p := range orphanObjects {
			_ = os.Chmod(p, 0o600)
			_ = os.Remove(p)
		}
	}

	// Old session logs.
	logCutoff := time.Now().UTC().Add(-time.Duration(env.cfg.MaxLogDays) * 24 * time.Hour)
	var oldLogs []string
	var oldLogBytes int64
	if entries, err := os.ReadDir(env.cfg.LogsDir()); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			if info.ModTime().Before(logCutoff) {
				p := filepath.Join(env.cfg.LogsDir(), e.Name())
				oldLogs = append(oldLogs, p)
				oldLogBytes += info.Size()
				if *apply {
					_ = os.Remove(p)
				}
			}
		}
	}
	reclaimBytes += oldLogBytes

	sort.Strings(orphanObjects)
	if *asJSON {
		backups, _ := store.ListBackups(env.cfg.DBPath())
		newestBackup := ""
		if len(backups) > 0 {
			newestBackup = backups[0].Name
		}
		b, _ := json.MarshalIndent(map[string]any{
			"schema_version":         "1",
			"applied":                *apply,
			"candidate_snapshots":    len(candidateSnaps),
			"orphan_blobs":           len(orphanObjects),
			"old_logs":               len(oldLogs),
			"reclaimable_bytes":      reclaimBytes,
			"newest_backup_retained": newestBackup,
		}, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	mode := "dry-run (pass --apply to delete)"
	if *apply {
		mode = "applied"
	}
	fmt.Printf("aguard gc [%s]: snapshots=%d orphan_blobs=%d old_logs=%d reclaimable=%s\n",
		mode, len(candidateSnaps), len(orphanObjects), len(oldLogs), formatBytes(reclaimBytes))
	return 0
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}
