# Changelog

All notable changes to `agent-guardrails` (`aguard`) are documented in this file. Format follows Keep a Changelog; versioning follows SemVer 2.0.0 starting at `v1.0.0`.

## [1.1.1] — 2026-12-23

### Added
- Antigravity CLI (`agy`) harness auto-detection and `agy-safe` wrapper setup (`aguard setup antigravity`).
- Synced 5-language READMEs (`en`, `zh-CN`, `ja`, `ko`, `es`) with PII-free `v1.1.1` desktop screenshots.

### Fixed
- Eliminated macOS WKWebView CSS `transition:` freeze on `.nav-item`, `.btn`, `.gauge-fill`, and `.harness-card`.
- Polished `.btn-danger:hover` / `:focus-visible` states, wrapped `.diff-box` lines cleanly to prevent horizontal clipping, displayed all 6 detected harnesses on Overview, and fixed empty Model Breakdown spacing.
- Made harness configuration atomic, supported trailing flags in `diff`/`undo`/`configure`, and aligned desktop IPC schemas.
- Shipped signed/checksummed macOS ARM64 & x86_64 DMGs, Linux x86_64, Windows x64, and 5-target CLI archives.

## [1.1.0] — 2026-12-22

### Added
- Tauri v2 desktop application (`apps/desktop/`) retaining full CLI mode (`aguard`), with 5 languages (`en`, `zh-CN`, `ja`, `ko`, `es`) and 5 theme modes.
- Auto-detection and reversible safe configuration for locally installed AI coding harnesses.
- Multi-platform GitHub Actions release pipeline bundling `AgentGuardrails.app` + `aguard` CLI (`.dmg`, `.tar.gz`, `.zip`) with embedded `/assets/index-` verification.

## [1.0.0] — 2026-12-22

### Added
- **Frozen v1.x Contract (`F1`):**
  - Normative contract specification in [`docs/CONTRACT.md`](docs/CONTRACT.md) freezing all 20 subcommands, exit codes (`0`, `1`, `2`, `42`, `43`, child pass-through), HTTP `429`/`403` envelopes, `Retry-After` + `X-Aguard-*` headers, and JSONL diagnostics schema (`redacted: true`).
  - Additive `"schema_version": "1"` across structured `--json` / `--format json` CLI outputs and JSONL diagnostic events (`history --json` and `canary list --json` wrapped with `"schema_version": "1"`; VS Code extension updated to accept both legacy array and v1 wrapped shapes).
  - Draft 2020-12 JSON Schemas under `schemas/` (`spend`, `audit`, `history`, `diff`, `gc`, `doctor`, `db_status`, `sync_payload`, `proxy_429`, `diagnostics_jsonl`).
  - Contract verification suite in `cmd/aguard/contract_test.go`.
- **Forward-Compatible SQLite Migration Framework (`F2`):**
  - Replaced inline `migrateV1`–`migrateV4` with declarative ordered registry `internal/store/migrate.go` (`v1..v5`), adding `schema_migrations.checksum` (immutable SHA-256) in `v5` without rewriting `v1..v4` history.
  - Pre-migration atomic `VACUUM INTO` backups (`0600`, newest 3 retained; skipped on brand-new DB creation; newest backup retained by `aguard gc`).
  - `PRAGMA user_version` synchronization and strict read-only downgrade refusal (`exit 1` with upgrade hint if DB version > binary max version).
  - New `aguard db status|verify|backup` commands (`cmd/aguard/commands_db.go`).
  - Golden immutable SQLite upgrade fixtures `internal/store/testdata/schema_v{1,2,3,4}.db` and `internal/store/migrate_test.go`.
- **Security Hardening & Fuzzing (`F3`):**
  - Loopback `Host` header validation (`403 aguard_dns_rebinding_blocked`) and `32 MB` gzip decompression cap in `internal/proxy/proxy.go`.
  - Extended `internal/redact/redact.go` with `github_pat_*`, `xai-*`, `sk-proj-*`, `sk-svcacct-*`, percent-encoded secret decoding pass, and multiline JSON/YAML secret redaction.
  - Guarded `64 KB` stderr ring buffer in `internal/diagnostics/diagnostics.go` against secrets straddling wrap-around or tail slice boundaries.
  - Native Go fuzz targets in `internal/redact/fuzz_test.go`, `internal/diagnostics/fuzz_test.go`, `internal/proxy/fuzz_test.go`, and `internal/ignore/fuzz_test.go`.
  - Honest audit-readiness report in `docs/security-audit-v1.0.md` (external pen-test sign-off marked pending engagement).
- **Policies & ADR (`F4`):**
  - Added `SUPPORT.md`, `SECURITY.md`, `CHANGELOG.md`, `docs/key-rotation.md`, and annotated `docs/adr-001-v0.5-validation-gate.md`.
- **Track A — Team Governance GA (`A1`–`A4`):**
  - Optional `sync` config section (`enabled: false` default) with strict non-widening clamping preventing local `.aguard.yaml` or pulled bundles from enabling sync or overriding endpoints.
  - Metadata-only sync client `internal/sync/` + `aguard sync` (`--dry-run` exact wire-byte preview, strict allowlist structs, `internal/redact` defense-in-depth gate, pull-only Ed25519-verified bundle apply, Slack/GitHub metadata-only canary webhook).
  - Flat per-seat Team Governance server & embedded zero-CDN dashboard under `services/team-dashboard/` (`token_markup_pct: 0`, `$15–$29/seat/mo`, `DisallowUnknownFields` HTTP `400`, bearer auth, org isolation `403`, RBAC admin audit log, JSON/CSV spend exports, pull-only signed bundle endpoint, metadata-only canary alert ingest).

## [0.5.0] — 2026-12-22
- VS Code / Cursor read-only status-bar extension (`editors/vscode-aguard/`, WASM `sql.js` + CLI fallback, safety-first `--dry-run` `/undo`).
- Opt-in same-provider budget-aware model fallback routing (`X-Aguard-Routed-*` headers, hard `429` stop at `100%` cap).
- Shareable non-secret policy bundles (`aguard policy export|verify|apply|show`, domain-separated `aguard-policy-v1\n` Ed25519).
- SQLite schema `v4` (`api_calls.requested_model`, `api_calls.routed_reason`, `policy_bundles`).
- Windows `windows/amd64` alpha (`refs_clone` experimental, Job Object kill, owner-only NTFS DACLs, PowerShell setup, `docs/rfc-windows-ntfs.md`).

## [0.3.0] — 2026-12-22
- Parallel CoW snapshots & 5-field `stat_cache` (SQLite schema `v3`) achieving `< 300 ms` warm p95 on 10k APFS files.
- One-command reversible agent onboarding (`aguard setup claude-code|codex|cursor`).
- Bounded redacted MCP diagnostics (`aguard mcp probe`, `aguard doctor --check-mcp`).
- Domain-separated Ed25519 pricing feed verification (`aguard pricing update --verify-sig`).
- GoReleaser, Homebrew tap formula, and checksum-verified `scripts/install.sh`.

## [0.2.0] — 2026-12-22
- Model instruction-following drift canary runner, diff, JUnit/JSON/Markdown reports (`aguard canary`, SQLite schema `v2`).
- Receipt audit CSV/JSON reconciliation (`aguard audit`), pricing management (`aguard pricing`), and hook snippets (`aguard hooks`).

## [0.1.0] — 2026-12-22
- Initial pure-Go `CGO_ENABLED=0` `aguard` CLI (`init`, `proxy`, `run`, `snapshot`, `spend`, `history`, `diff`, `undo`, `gc`, `logs`, `doctor`).
- Loopback-only metering proxy, exact `int64` nanodollar math, spend/loop circuit breakers (exit `42`/`43`), APFS `clonefile(2)` / `FICLONE` / CAS snapshots, fail-safe `/undo`, SQLite WAL schema `v1`.
