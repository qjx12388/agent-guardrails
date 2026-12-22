# `agent-guardrails` (`aguard`) — v0.1 Implementation Plan

**Scope:** Full v0.1 MVP covering `FR-01` through `FR-07` (`NFR-01`–`NFR-10`). `FR-08` (`aguard canary run`) is deferred to v0.2 per `REQUIREMENTS.md`; `canary_runs` schema migration is reserved for v0.2.

---

## 1. Go Module & Dependencies

- **Module:** `github.com/agent-guardrails/aguard` (Go `1.23+`, verified on Go `1.26.5` `darwin/arm64`)
- **Build:** `CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/aguard ./cmd/aguard` (target `< 25 MB`)
- **Dependencies (minimal, zero CGo):**
  - `modernc.org/sqlite` — pure-Go SQLite (`WAL`, `busy_timeout=5000`, `foreign_keys=ON`, `synchronous=NORMAL`)
  - `gopkg.in/yaml.v3` — config & pricing YAML parsing
  - `golang.org/x/sys` — Darwin `unix.Clonefile` / Linux `unix.IoctlFileClone` (`FICLONE`) + `statfs`

## 2. Package Layout

```text
projects/agent-guardrails/
├── cmd/aguard/           # CLI subcommand router & commands:
│   │                     #   init, proxy (start|stop|status), run, snapshot,
│   │                     #   spend, audit, history, diff, undo, gc, logs, doctor
├── internal/
│   ├── id/               # Monotonic Crockford-Base32 ULID generator (crypto/rand)
│   ├── redact/           # Mandatory secret redaction pipeline & UTF-8 sanitizer
│   ├── ignore/           # Default excludes, .aguardignore & --path glob matcher
│   ├── config/           # AGUARD_HOME paths (0700/0600), YAML load, non-widening cap clamping
│   ├── pricing/          # Embedded pricing.yaml, override loader, int64 nanodollar math
│   ├── store/            # SQLite WAL engine, §7.3 migrations, atomic reservation ledger
│   ├── diagnostics/      # JSONL session logger, 64 KB stderr ring buffer, exit-133/MCP classifier
│   ├── breaker/          # Pre-flight atomic spend reservation + loop detector
│   ├── proxy/            # Loopback-only HTTP proxy + non-buffering SSE token extractor
│   ├── snapshot/         # CoW snapshot engine (clone_darwin/clone_linux/clone_other + CAS)
│   ├── diffundo/         # history formatting, unified/binary diff, safe atomic undo
│   └── audit/            # Native ledger & CSV/JSON markup audit + outlier statistics
```

## 3. Core Subsystem Designs

### 3.1 SQLite Store & Migrations (`internal/store`)
- Opened with `WAL`, `busy_timeout=5000`, `foreign_keys=ON`, `synchronous=NORMAL`, `SetMaxOpenConns(1)` for serialized in-process writes and `BEGIN IMMEDIATE` transactions for cross-process safety.
- Migration `v1` creates exact §7.3 tables and indexes: `schema_migrations`, `sessions`, `api_calls`, `snapshots`, `snapshot_files`, `pricing_versions`.
- In-flight reservations are persisted as `api_calls` rows with `usage_source='in_flight'` and reconciled atomically on response completion (`exact` or `estimated`), ensuring concurrent goroutines and separate terminals cannot overspend caps.

### 3.2 Nanodollar Pricing Engine (`internal/pricing`)
- Exact `int64` nanodollar arithmetic (`1 USD = 1_000_000_000 nd`). YAML rates are parsed via exact decimal-string conversion (no `float64` in the cost path) and multiplied with `math/big` half-up rounding: `round(tokens * ratePer1MND / 1_000_000)`.
- Embedded baseline `pricing.yaml` overridden by `$AGUARD_HOME/pricing.yaml` when present. Stamped with `version` and `effective_date`; `aguard doctor` warns when `>45d` stale.
- Provider token billing semantics:
  - **OpenAI:** `prompt_tokens` includes `cached_tokens`; `completion_tokens` includes `reasoning_tokens` (subtracted before multiplying distinct rates to avoid double counting).
  - **Anthropic:** `input_tokens`, `cache_read_input_tokens`, `cache_creation_input_tokens`, and `output_tokens` are disjoint.
  - **Gemini:** `promptTokenCount` includes `cachedContentTokenCount`; `thoughtsTokenCount` is billed separately from `candidatesTokenCount`.
- Supports `long_context_threshold` tiering and unknown-model fallback (`warn`: highest-tier rate of provider family flagged `pricing_source="fallback"`; `block`: reject request).

### 3.3 Loopback Proxy & Non-Buffering SSE Parser (`internal/proxy`)
- Strict loopback enforcement (`127.0.0.1` / `::1` / `localhost`); refuses `0.0.0.0` or non-loopback IPs with exit `2`. Zero kernel TLS MITM.
- Routes: `/openai/...`, `/anthropic/...`, `/gemini/...` (preserving query parameters and non-hop-by-hop headers; avoiding duplicate `/v1/v1` when prior base URLs already end in `/v1`).
- Forces `Accept-Encoding: identity` upstream for reliable SSE parsing (also decodes `gzip` transparently if returned). Injects `stream_options: {"include_usage": true}` on streaming OpenAI chat requests unless `--no-inject-usage` is set.
- Incremental chunk-by-chunk forwarding calling `http.Flusher.Flush()` on every read while feeding a bounded SSE line scanner (`bufio` / incremental accumulator, handling arbitrary TCP chunk boundaries):
  - OpenAI Chat Completions & Responses API (`usage` + `response.completed`)
  - Anthropic Messages API (`message_start.message.usage` + `message_delta.usage`)
  - Gemini `usageMetadata`
- Missing usage / mid-stream TCP reset falls back conservatively to `usage_source="estimated"` (`bytes/4` input + output).
- Records metadata only unless `--record-prompts` is explicitly passed.

### 3.4 Atomic Circuit Breaker & Loop Detector (`internal/breaker`)
- Independent caps in nanodollars: `max_prompt_nd` (`$2.00`), `max_session_nd` (`$10.00`), `max_day_nd` (`$25.00`, UTC or configured `day_reset_tz`).
- Repo-local `.aguard.yaml` obeys strict non-widening clamping: values above global `config.yaml` are clamped down with a `config_cap_clamped` warning; redaction/security flags cannot be weakened.
- Pre-flight worst-case estimation uses request payload byte estimate + `min(max_tokens, heuristic_ceiling)`.
- `warn_ratio` (`0.80`) emits one-time warning per scope.
- Loop detector (disable via `--no-loop-detect`):
  1. Identical normalized request-body SHA-256 hash `>= 3` repeats within `60s`.
  2. Burst RPM `>= 40` requests in `60s` without user stdin input.
  3. No-progress burn: `>= 12` consecutive calls and `>= $3.00` session burn with unchanged workspace fingerprint.
- Trip returns HTTP `429` (`Retry-After: 3600`, `X-Aguard-Reason`, `X-Aguard-Session-Id`) in provider-matching JSON envelope (OpenAI/Anthropic error object or Gemini Google RPC `RESOURCE_EXHAUSTED`). Under `aguard run`, signals process group (`-pgid`): `SIGINT` -> `2s` -> `SIGTERM` -> `2s` -> `SIGKILL`, returning exit `42` (budget) or `43` (loop); `--no-kill-on-trip` disables kill.

### 3.5 CoW Shadow Snapshots, `diff`, `undo`, `gc` (`internal/snapshot`, `internal/diffundo`)
- Root detection: git repo root when inside git, else `--cwd`/pwd. Refuses `/` and `$HOME` unless `--allow-unsafe-root`. Guards `max_files` (`50,000`) and `max_repo_mb` (`2,048 MB`) with top-5 largest dirs report.
- Backend selection (`auto`, `apfs_clonefile`, `reflink`, `cas`):
  - macOS (`clone_darwin.go`): checks `statfs` `f_fstypename == "apfs"` and matching `f_fsid`; if cross-volume from `$AGUARD_HOME`, tries `<repo_parent>/.aguard-snapshots/` on same volume before falling back to `cas` with warning. Clones non-excluded files via `unix.Clonefile`.
  - Linux (`clone_linux.go`): same-device check + `unix.IoctlFileClone` (`FICLONE`).
  - Fallback (`cas`): SHA-256 deduplicated object store under `$AGUARD_HOME/objects/<2hex>/<sha256>`.
- Default excludes skip `.git/objects`, `.git/lfs`, `.git/HEAD`, `.git/index`, `.git/refs`, `node_modules`, `.venv`, `venv`, `__pycache__`, `target`, `dist`, `build`, `.next`, `.turbo`, `.cache`, `*.tmp`, `.aguard-snapshots`. Symlinks are recorded as symlinks and never dereferenced outside the repo root.
- `diff`: added/modified/deleted/mode-change summary + bounded unified diff + binary size label.
- `undo`:
  1. Pre-flight integrity verification of every snapshot file/blob before mutating the repo.
  2. Mandatory `pre-undo` safety snapshot (skipped on `--dry-run`).
  3. Three-way reconcile (restore modified, recreate deleted incl. untracked, remove newly created post-snapshot) honoring `--path <glob>` and excludes, using atomic temp-file + `rename(2)` with `0444` read-only file handling and symlink-escape checks.
- `gc`: dry-run by default (`--apply` to delete); enforces `retention_days`, `max_snapshots_per_repo`, `max_storage_mb`, `max_log_days`, preserves `keep=1`, and prunes unreferenced CAS objects.

### 3.6 Secret Redaction & JSONL Diagnostics (`internal/redact`, `internal/diagnostics`)
- Redacts header values (`Authorization`, `Proxy-Authorization`, `x-api-key`, `api-key`, `Cookie`, `Set-Cookie`, `X-Goog-Api-Key`), URL query params (`key`, `api_key`, `token`, `access_token`, `client_secret`, `code`), Bearer tokens, and token regexes (`sk-ant-*`, `sk-*`, `AIza*`, `ghp_*`, JWTs).
- JSONL logs at `$AGUARD_HOME/logs/sessions/<session_id>.jsonl` with `redacted: true`.
- Captures child stderr via 64 KB ring buffer (16 KB sanitized tail persisted on exit/error), annotating exit `133`/`SIGTRAP` and classifying MCP/OAuth markers (`Unrecognized client_id`, `invalid_client`, `oauth`, `JSON-RPC`, `ECONNREFUSED`, `MCP`) as `event_type="mcp_diagnostic"`.

### 3.7 Receipt Audit (`internal/audit`)
- Reads native ledger (`session:<id>` or `--since`) or CSV/JSON exports with configurable `--col-*` flags and built-in Cursor/OpenRouter presets.
- Computes `billed_usd`, `direct_api_usd` (or `[min, max]` range when cache tokens absent), `markup_usd`, `effective_multiplier`, p50/p95/max ratio, top-5 outliers, and optional `--subscription-usd` break-even note. Renders `table|json|markdown`.

## 4. Verification Test Matrix

| Area | Tests |
| :--- | :--- |
| `internal/pricing` | Exact nanodollar math, OpenAI/Anthropic/Gemini cache & reasoning semantics, long-context tiering, unknown model fallback |
| `internal/redact` | Headers, URL params, `sk-`/`sk-ant-`/`AIza`/`ghp_`/JWTs, binary/non-UTF-8 sanitization |
| `internal/config` | `0700`/`0600` perms, loopback rejection (`0.0.0.0`), non-widening `.aguard.yaml` cap clamping |
| `internal/proxy` | Split-chunk SSE tests for OpenAI Chat + Responses, Anthropic, Gemini; non-buffering incremental delivery; `estimated` fallback on mid-stream drop; `?key=` redaction in `proxy_error`; zero prompt leakage |
| `internal/breaker` | 20-goroutine race against `$0.50` cap (zero overspend), prompt/day caps, provider-shaped HTTP `429` + `X-Aguard-Reason`, identical-body loop, RPM burst, no-progress burn |
| `internal/snapshot` & `internal/diffundo` | APFS `clonefile` & forced `cas` matrix: untracked/uncommitted edits, deleted untracked, newly created files, CJK/spaces, `0444` read-only, symlink-outside-repo safety, `node_modules` untouched, double-undo via `pre-undo`, `--path`, `--dry-run`, corrupted blob pre-flight abort, `gc --apply` |
| `internal/diagnostics` & `cmd/aguard` | Exit `133` (`SIGTRAP`) + `Unrecognized client_id` + fake API keys zero-leak test; process-group kill on trip (`42`/`43`, `--no-kill-on-trip`); `audit` `1.20x` markup & `$45.74` outlier test; full CLI smoke test in temp `AGUARD_HOME` |

---

## v0.2 Iteration Plan

**Scope:** `FR-08` regression canaries (`internal/canary/`), `M2`/`M3` pricing management & agent hook helpers, and quantitative `NFR-01`–`NFR-03` benchmarks — preserving 100% of passing v0.1 tests and invariants.

### 1. `FR-08` Regression Canaries (`internal/canary/`, `internal/store/canary.go`, `cmd/aguard/commands_v2.go`)
- **SQLite migration `v2`** (non-breaking, after `v1`): adds `canary_runs` and `canary_case_results` tables with indexes for longitudinal drift tracking.
- **`aguard canary run [-f aguard-canary.yaml] [--format table|json|junit|md]`**:
  - Supports single `model` or `models[]`, `budget_max_usd` (enforced cumulatively through existing `breaker` + embedded loopback `proxy`), and `cases[]` (`id`, `prompt`, optional `fixture_dir` cloned via existing CoW `snapshot` engine into an ephemeral temp dir cleaned up after each trial, `exec_mode: api|agent`, `timeout_s`, `trials`, `pass_rate_min`).
  - Deterministic `assert[]` rules: `must_contain`, `must_not_contain` (literal or regex), `json_schema` (strict JSON validity + required top-level keys), `files_touched_allowlist` (diffs pre/post ephemeral tree to catch instruction disobedience), `command_exit_zero`, `max_cost_usd`, `max_calls`.
  - Valid JUnit XML output (`encoding/xml` `<testsuites>` schema); exit codes `0` (pass), `1` (assertion failure / regression), `42` (budget cap hit).
- **`aguard canary diff <run1> <run2> [--format table|json|md]`**:
  - Matches results by `(case_id, model)`, flagging pass→fail on the same pinned model as `regression`, fail→pass as `improved`, plus exact nanodollar cost and latency deltas. Exits `1` if regressions exist, else `0`.
- **Examples:** `examples/aguard-canary.yaml` and `examples/canary-ci.yml` (nightly GitHub Actions workflow).

### 2. Pricing Management & Agent Hook Helpers (`internal/pricing/update.go`, `cmd/aguard/commands_v2.go`)
- **`aguard pricing show [--json]`**: renders active pricing table version, effective date, source path, staleness age, and exact nanodollar/USD rates per model.
- **`aguard pricing update --file <path> | --url <https-url>`**: strictly opt-in (zero startup network calls), enforces `https://` for `--url`, validates YAML before mutating disk, atomically writes `$AGUARD_HOME/pricing.yaml` (`0600`), and records provenance in `pricing_versions`.
- **`aguard hooks print [--tool claude-code|codex|cursor]`**: emits ready-to-paste `aguard snapshot --label pre-turn` hooks and Cursor BYOK loopback setup snippets.

### 3. Quantitative NFR Benchmarks (`internal/proxy/bench_test.go`, `internal/snapshot/bench_test.go`)
- Local SSE proxy added-latency test (`< 5 ms` p99 target on multi-chunk SSE stream) + throughput benchmark + RSS/`MemStats` footprint check.
- APFS `clonefile` snapshot speed test & benchmark on a synthetic multi-thousand-file repo (with excluded `node_modules/`) + memory footprint check.

### 4. v0.2 Verification Matrix
| Area | Tests |
| :--- | :--- |
| `internal/store` | Non-breaking `v1 -> v2` migration, `canary_runs` / `canary_case_results` CRUD & prefix lookup |
| `internal/canary` | Mock HTTP `api` & `agent` runs, `must_contain`/`must_not_contain` (literal + regex), `json_schema`, `files_touched_allowlist` failure, `command_exit_zero`, `max_cost_usd`, `max_calls`, `trials`/`pass_rate_min`, `budget_max_usd` exit `42`, valid JUnit XML parse, `canary diff` regression detection, live fixture immutability |
| `internal/pricing` | `UpdateFromFile`, invalid YAML abort without clobber, `UpdateFromURL` `https://` enforcement & atomic write, `pricing_versions` persistence |
| `cmd/aguard` | Live CLI smoke for `canary run`, `canary diff`, `pricing show`, `pricing update`, `hooks print` (`claude-code`, `codex`, `cursor`) |
| `NFR-01`–`NFR-03` | Proxy SSE p99 added latency, synthetic multi-thousand-file APFS snapshot timing, `MemStats`/RSS footprint |
