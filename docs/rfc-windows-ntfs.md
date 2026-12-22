# RFC: Windows NTFS / Content-Addressed Store & ReFS Block-Clone Feasibility (`v0.5` Alpha)

- **Status:** Implemented (`windows/amd64` **Alpha**) — GA decision deferred to `v1.0` after real Windows hardware benchmarks
- **Author:** `agent-guardrails` engineering
- **Target Binary:** `aguard_0.5.0_windows_amd64.zip` (static `CGO_ENABLED=0`, unsigned alpha)

## 1. Problem Statement

On macOS (`APFS clonefile(2)`) and Linux (`btrfs`/`XFS` `FICLONE`), `aguard` achieves sub-300 ms warm shadow snapshots on 10k-file repos without touching `.git`. Classic Windows **NTFS** does not expose an equivalent zero-copy user-space file-clone primitive.

This RFC evaluates snapshot storage backends, process-group termination, file permissions, and path handling for Windows 11 / Windows Server so `v0.5` ships an honest, CI-tested `windows/amd64` alpha without compromising safety invariants.

## 2. Snapshot Backend Comparison

| Backend | OS / Filesystem | Zero-Copy? | Mutable-Restore Safety | `v0.5` Status |
| :--- | :--- | :---: | :--- | :--- |
| **Option A — ReFS Dev Drive Block Cloning** (`FSCTL_DUPLICATE_EXTENTS_TO_FILE`) | Windows 11 Dev Drive / Server ReFS (same volume, cluster-aligned extents) | Yes | Safe (OS CoW extent refcounts) | **Experimental flag** (`--cow-backend=refs_clone`, implemented in `internal/snapshot/clone_windows.go`) |
| **Option B — Content-Addressed SHA-256 Store (`cas`)** | All NTFS, ReFS, exFAT volumes | No (byte copy + dedup) | Safe (immutable SHA-256 blobs + `VerifyIntegrity` before undo) | **Default** on Windows (`DetectNativeCoW` returns `cas` for NTFS) |
| **Option C — Hardlink Snapshot Trees** | NTFS | Yes | **Unsafe** (in-place editor writes silently mutate historical snapshots unless read-only ACLs break tooling) | **Rejected** |

### Why `refs_clone` Is Gated in `v0.5`
- ReFS Dev Drive is **not** enabled by default on typical developer machines; most repos live on `C:\` (NTFS).
- `FSCTL_DUPLICATE_EXTENTS_TO_FILE` requires cluster-aligned `ByteCount` (`4096` bytes typical; `64 KiB` on larger ReFS cluster configs) and same-volume handles, then truncating EOF back to exact original length.
- In `v0.5`, `--cow-backend=refs_clone` invokes the real Windows ioctl when `GetVolumeInformationW` reports `ReFS` on matching volumes, and cleanly falls back to `cas` with a warning on classic NTFS.

## 3. Process-Group Termination (`exit 42` / `43`)

POSIX `-pgid` signal escalation (`SIGINT → SIGTERM → SIGKILL`) does not exist on Windows. In `cmd/aguard/proc_windows.go`:
1. Child processes launch with `CREATE_NEW_PROCESS_GROUP`.
2. `attachManagedProc` creates a **Windows Job Object** with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` and assigns the child via `AssignProcessToJobObject`.
3. On budget (`42`) or loop (`43`) trip, `KillGraceful` sends `CTRL_BREAK_EVENT`, waits `grace`, then invokes `TerminateJobObject(job, 1)` to kill descendant subagent trees cleanly (e.g., Node/Python MCP child processes).

## 4. Permissions, Read-Only Attributes & Long Paths

- **Owner-Only NTFS DACLs (`internal/config/perms_windows.go`):** POSIX `0700`/`0600` chmod bits do not isolate files from other local users on NTFS. `EnsureHome` and `WriteAtomic` apply a protected owner-only DACL (`SE_DACL_PROTECTED | DACL_SECURITY_INFORMATION`) granting `GENERIC_ALL` solely to the current process token user SID.
- **Read-Only Attribute Handling:** `config.MakeWritable` clears `FILE_ATTRIBUTE_READONLY` via `GetFileAttributes` / `SetFileAttributes` before atomic replacement or deletion during `aguard undo`.
- **Long Paths (`>260` chars) & Reserved Names:** `windowsLongPath` prepends `\\?\` (or `\\?\UNC\`) for paths exceeding 240 characters. Path comparisons and `.aguardignore` rules normalize separators via `filepath.ToSlash` and compare volume roots case-insensitively (`strings.EqualFold`).

## 5. PowerShell Onboarding

`aguard setup codex --shell powershell` inserts a fenced `# >>> aguard codex >>>` `function codex-safe` wrapper into `$PROFILE` (or `~/Documents/PowerShell/Microsoft.PowerShell_profile.ps1`).

## 6. Benchmark Methodology & Status

> **Honest Alpha Note:** Cross-compilation and static checks are verified on macOS/Linux hosts, and `windows-latest` CI is configured in `.github/workflows/ci.yml`. Real Windows hardware numbers below are **pending `windows-latest` / Dev Drive CI execution** — do not treat extrapolated values as measured results.

| Scenario | Repo Size | Backend | Cold p95 | Warm p95 (with `stat_cache`) | Undo p95 | Status |
| :--- | :--- | :--- | :---: | :---: | :---: | :--- |
| Windows 11 NTFS (`windows-latest` runner) | 3,000 files | `cas` | TBD | TBD | TBD | Pending `windows-latest` CI run |
| Windows 11 NTFS (`windows-latest` runner) | 10,000 files | `cas` | TBD | TBD | TBD | Pending `windows-latest` CI run |
| Windows 11 Dev Drive ReFS | 10,000 files | `refs_clone` | TBD | TBD | TBD | Pending Dev Drive hardware run |

### `v1.0` GA Promotion Criteria
Promote Windows from **alpha** to **GA** only if:
1. `windows-latest` CI passes 100% of core safety tests (`init`, loopback enforcement, Job Object kill exit `42`/`43`, `cas` snapshot/diff/undo with read-only & Unicode paths, `redact`).
2. Warm 3k-file NTFS `cas` snapshot p95 is `< 2.5 s` (or Dev Drive `refs_clone` p95 is `< 500 ms` with verified restore integrity).
3. Zero data-loss or orphaned child-process incidents across >= 5 Windows dogfood users.
