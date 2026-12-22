# `agent-guardrails` (`aguard`) — Product & Engineering Requirements (PRD / SRS)

| Metadata | Value |
| :--- | :--- |
| **Document Version** | `1.0` (Engineering-Ready Baseline) |
| **Date** | `2026-12-22` |
| **Product / CLI Binary** | `agent-guardrails` / `aguard` |
| **Source Opportunity Clusters** | `OPP-04` (Rank #3, Score `81.3/100`) & `OPP-05` (Rank #5, Score `78.0/100`) |
| **Target Platforms (v0.1)** | macOS (`arm64`, `amd64`), Linux (`amd64`, `arm64`) |
| **License / Distribution** | OSS Local CLI (Free) → Optional Flat-Fee Team Governance Dashboard |
| **Status** | Draft for MVP Kickoff |

---

## 1. Executive Summary & Positioning

**`agent-guardrails`** (CLI binary: **`aguard`**) is a **local-first spend firewall and copy-on-write shadow-filesystem `/undo` safety wrapper** for AI coding agents — including **Claude Code**, **Codex CLI**, **Cursor** (BYOK / custom base-URL mode), and **MCP / IDE toolchains**.

Developers adopting autonomous coding agents face two compounding, high-severity failures documented across **19 verified negative reviews** (`avg severity 3.95/5`):
1. **Unbounded, opaque spend (`OPP-04`, `n=9`, `avg 3.89/5`):** Agentic subagent loops, hidden reasoning-effort drains, opaque intermediary token markups, and invisible quota caps produce sudden **$250/day – $2,000/week** bills with zero pre-execution hard caps or transparent per-call receipts.
2. **Irreversible mutations & silent failures (`OPP-05`, `n=10`, `avg 4.00/5`):** CLI coding agents delete untracked files and overwrite uncommitted work with no `/undo`, silent server-side model updates regress instruction-following, IDE extensions crash with zero logs, and MCP OAuth handshakes fail opaquely.

### Positioning Statement

> For software engineers and engineering teams running autonomous AI coding agents locally, **`aguard`** is a single static Go binary that wraps any CLI/IDE agent to enforce **hard dollar spend caps**, detect **runaway loops**, record **transparent direct-API cost receipts**, capture **instant copy-on-write snapshots of untracked and uncommitted files** for 1-command `/undo`, and emit **redacted crash/MCP diagnostics** — with **zero cloud dependency, zero kernel TLS MITM, zero secret exfiltration, and zero `%` token markup**.

### Core Wedge (v0.1 — 2 Weeks to Ship)

- **Drop-in env-override proxy (`OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE`):** No root CA certificate installation, no VPN/TUN kernel hooks, no custom IDE fork.
- **Git-independent CoW `/undo` (`aguard run -- <agent-cmd>`):** Protects untracked and uncommitted files using APFS clonefile (`cp -c`) on macOS and `cp --reflink=auto` on Linux btrfs/xfs (with content-addressed fallback).
- **Local-only SQLite + JSONL audit store (`~/.agent-guardrails/`):** Metadata, token counts, costs, and redacted diagnostics only by default; prompt recording is strictly opt-in.

---

## 2. Evidence Grounding

All requirements trace directly to **19 verified negative reviews** extracted from `data/negative_reviews.json` and synthesized in `reports/negative_reviews_innovation_report.md`:

- **`OPP-04` (AI FinOps Firewall & Transparent Usage-Metering Proxy):** `9` reviews (`EN=9`, `CN=0`, avg severity **`3.89/5`**) — Platforms: Hacker News (`4`), Apple App Store US (`3`), GitHub Issues (`1`), Discourse Forum (`1`).
- **`OPP-05` (Deterministic AI Agent Sandbox, Undo & Context-Verification Harness):** `10` reviews (`EN=6`, `CN=4`, avg severity **`4.00/5`**) — Platforms: GitHub Issues (`4`), Apple App Store China (`3`), V2EX (`1`), Hacker News (`1`), StackExchange (`1`).
- **Combined:** `19` reviews (`EN=15`, `CN=4`, avg severity **`3.95/5`**); Domains: `SaaS, AI & Developer Tools` (`18`), `Everyday Services & E-Commerce Experience` (`1`).

### 2.1 Complete Verified Evidence Table (19 / 19 Reviews)

| Review ID | Cluster | Lang | Platform | Product | Date | Sev | Pain Signal (verbatim from dataset) |
| :--- | :---: | :---: | :--- | :--- | :---: | :---: | :--- |
| [`EN-RF-020`](https://news.ycombinator.com/item?id=47622599) | `OPP-04` | `en` | Hacker News | Cursor AI Code Editor | 2026-04-03 | `5/5` | Runaway AI IDE token billing making seats costlier than hiring staff |
| [`EN-RF-021`](https://news.ycombinator.com/item?id=46968970) | `OPP-04` | `en` | Hacker News | Cursor AI Code Editor | 2026-02-11 | `5/5` | Opaque, wildly unpredictable pay-per-token AI billing and markup |
| [`EN-EA-017`](https://itunes.apple.com/us/review?id=6448311069&type=Purple%20Software) | `OPP-04` | `en` | Apple App Store US | ChatGPT | 2026-12-20 | `4/5` | Opaque usage-quota consolidation locking active paid AI chats without user disclosure |
| [`EN-EA-018`](https://itunes.apple.com/us/review?id=1232780281&type=Purple%20Software) | `OPP-04` | `en` | Apple App Store US | Notion: Notes, Tasks, AI | 2026-11-28 | `4/5` | Misleading in-app AI upgrade prompt leading to unintended tier purchase without refund |
| [`EN-EA-023`](https://itunes.apple.com/us/review?id=1668000334&type=Purple%20Software) | `OPP-04` | `en` | Apple App Store US | Perplexity: AI Agent & Search | 2026-12-18 | `4/5` | Runaway agent steps rapidly exhausting annual plan credits and locking out further use |
| [`EN-RF-023`](https://news.ycombinator.com/item?id=47998691) | `OPP-04` | `en` | Hacker News | Vercel / Deno Deploy Hosting | 2026-05-03 | `4/5` | Unexpected serverless hosting bills driven by traffic/bot spikes |
| [`EN-RF-027`](https://community.openai.com/t/request-for-an-official-status-update-on-gpt-6-3-astra-usage-metering-issues/1435476) | `OPP-04` | `en` | Discourse Forum | OpenAI ChatGPT / GPT-6.3 Astra | 2026-12-17 | `4/5` | Sudden opaque usage-limit drain and lack of vendor status communication |
| [`EN-EA-028`](https://github.com/microsoft/vscode-copilot-release/issues/7343) | `OPP-04` | `en` | GitHub Issues | GitHub Copilot (VS Code) | 2025-04-05 | `3/5` | Opaque AI agent usage caps halting developer workflow with zero visible meter |
| [`EN-RF-022`](https://news.ycombinator.com/item?id=35249845) | `OPP-04` | `en` | Hacker News | ChatGPT Plus | 2023-03-21 | `2/5` | Subscription pricing mismatch versus direct pay-as-you-go API value |
| [`EN-EA-024`](https://github.com/anthropics/claude-code/issues/42796) | `OPP-05` | `en` | GitHub Issues | Claude Code | 2026-04-02 | `5/5` | Severe AI coding-agent instruction-following regression breaking trust on complex engineering tasks |
| [`EN-EA-025`](https://github.com/openai/codex/issues/9203) | `OPP-05` | `en` | GitHub Issues | Codex CLI | 2026-01-14 | `5/5` | Missing rollback/undo safety net after unintended file deletions and edits by AI coding CLI |
| [`EN-RF-063`](https://travel.stackexchange.com/questions/193584/can-i-claim-that-we-were-bumped-after-the-air-nz-chatbot-cancelled-my-flight-wit) | `OPP-05` | `en` | StackExchange | Air New Zealand & Oscar Chatbot | 2025-03-02 | `5/5` | Airline chatbot/agent mishandling resulting in accidental no-show rebooking |
| [`CN-PL-028`](https://itunes.apple.com/cn/review?id=6474233312&type=Purple%20Software) | `OPP-05` | `zh` | Apple App Store China | Kimi 智能助手 | 2026-12-17 | `4/5` | Basic factual hallucinations compounded by frequent server-busy outages |
| [`CN-PL-029`](https://www.v2ex.com/t/1190955) | `OPP-05` | `zh` | V2EX | Kimi k2.5 | 2026-02-05 | `4/5` | Weak coding and planning accuracy on multi-step engineering tasks |
| [`EN-EA-026`](https://github.com/continuedev/continue/issues/6612) | `OPP-05` | `en` | GitHub Issues | Continue (VS Code Extension) | 2025-07-14 | `4/5` | Extension update crashing IDE host process with absent error logging |
| [`EN-EA-027`](https://github.com/supabase/supabase/issues/43662) | `OPP-05` | `en` | GitHub Issues | Supabase MCP Server | 2026-03-11 | `4/5` | Broken OAuth MCP authentication blocking AI-IDE database integration |
| [`CN-PL-030`](https://itunes.apple.com/cn/review?id=6466733523&type=Purple%20Software) | `OPP-05` | `zh` | Apple App Store China | 千问 / 通义 (Qwen) | 2026-12-20 | `3/5` | Poor visual focus/region detection in multimodal math problem solving |
| [`CN-PL-031`](https://itunes.apple.com/cn/review?id=6446882473&type=Purple%20Software) | `OPP-05` | `zh` | Apple App Store China | 文心 / 文小言 (ERNIE Bot) | 2026-12-19 | `3/5` | Context-blind content moderation causing false-positive refusals |
| [`EN-RF-026`](https://news.ycombinator.com/item?id=45441267) | `OPP-05` | `en` | Hacker News | GitHub Copilot | 2025-10-01 | `3/5` | Subpar AI code autocomplete quality for paid tier |

### 2.2 Signal-to-Scope Traceability & Honest Scope Filtering

Not every review in `OPP-04`/`OPP-05` is solvable by a local CLI wrapper. The table below maps what `aguard` **directly addresses** vs. what it **intentionally excludes** to prevent scope creep:

| Pain Pattern | Cited Review IDs | Addressed by `aguard`? | Mechanism / Rationale |
| :--- | :--- | :---: | :--- |
| Runaway subagent loops & `$0.05–$45.74` per-call shocks | `EN-RF-020`, `EN-RF-021`, `EN-EA-023` | **Yes (v0.1)** | `FR-01`–`FR-03`: live metering, hard USD caps, loop detector |
| Opaque usage caps, reasoning-effort drain, flat-vs-API delta | `EN-EA-028`, `EN-RF-027`, `EN-RF-022`, `EN-EA-017` | **Partial (v0.1)** | Direct metering + `aguard audit` receipt comparison for API-key traffic; closed consumer apps cannot be proxied without TLS MITM |
| Deleted untracked files & destructive uncommitted edits | `EN-EA-025` (`+514` reactions) | **Yes (v0.1)** | `FR-04`–`FR-05`: CoW shadow snapshots + `diff`/`undo` |
| Silent extension crashes (`exit 133`) & MCP OAuth errors | `EN-EA-026`, `EN-EA-027` | **Yes (v0.1)** | `FR-07`: structured JSONL crash/exit/MCP handshake diagnostics |
| Silent model instruction-following regression & coding quality drift | `EN-EA-024` (`+2,072` reactions), `CN-PL-029`, `EN-RF-026`, `CN-PL-028` | **Yes (v0.2)** | `FR-08`: `aguard canary run` YAML regression suite across pinned models |
| Unconfirmed high-stakes non-coding bot mutations | `EN-RF-063` | **Adjacent Signal** | Confirms principle of reversible/confirmed agent mutations; consumer booking confirmation cards are out of scope |
| In-app SaaS upgrade dark pattern, serverless hosting spikes, multimodal OCR, moderation | `EN-EA-018`, `EN-RF-023`, `CN-PL-030`, `CN-PL-031` | **Out of Scope** | Outside local coding-agent runtime boundary (tracked in Section 6) |

---

## 3. Target Users & Core Jobs-to-be-Done (JTBD)

| Persona | Profile | Primary Pain | Core JTBD |
| :--- | :--- | :--- | :--- |
| **P1 — Power Solo Engineer / Indie Builder** | Uses Claude Code, Codex CLI, or Cursor BYOK daily on real repos; spends `$50–$600/mo` out of pocket | Surprise API overages, losing untracked scratch files/notes when an agent runs `rm` or rewrites files | *"When I let an autonomous coding agent loose on a dirty working tree overnight or mid-sprint, I want a hard dollar stop and instant `/undo` (including untracked files) so one bad loop never ruins my day or my credit card."* |
| **P2 — Staff Engineer / Team Tech Lead** | Manages 5–50 engineers adopting multi-vendor AI coding tools; responsible for burn rate & code quality | `$2k/wk` seat outliers, impossible-to-reconcile vendor bills vs. direct API rates, silent model regressions degrading PR quality | *"When my team mixes Claude Code, Codex, and Cursor across models, I want auditable per-call direct-API receipts, enforceable per-session budgets, and automated canary checks so I can prove ROI and catch regressions before devs lose trust."* |
| **P3 — DevTools / Platform Engineer (IDE & MCP Maintainer)** | Debugs failing local agent runs, broken MCP servers (`supabase`, etc.), and crashing editor extensions | Zero root-cause logs when an extension host exits with `133` or MCP OAuth returns `Unrecognized client_id` | *"When an agent or MCP tool fails silently during a task, I want a single redacted JSONL trace with exit codes, HTTP statuses, and handshake errors so I can diagnose it in minutes instead of guessing."* |

---

## 4. Functional Requirements — MVP (v0.1) & v0.2 Stretch

Priority notation uses **P0 (Must — v0.1 MVP blocker)** and **P1 (Should — v0.1 fast-follow or v0.2 stretch)**.

### 4.1 CLI Command Surface Overview

| Command | Version | Summary |
| :--- | :---: | :--- |
| `aguard init` | v0.1 (P0) | Create `~/.agent-guardrails/` (`0700`), default `config.yaml`, bundled pricing table, SQLite DB, and optional `.aguardignore` in repo root. |
| `aguard run [flags] -- <cmd> [args...]` | v0.1 (P0) | Take pre-run CoW snapshot, start embedded loopback proxy (or attach to daemon), inject `*_BASE_URL` env vars, run child process with live spend ticker on stderr, log structured diagnostics. |
| `aguard proxy start \| stop \| status` | v0.1 (P0) | Run standalone loopback metering proxy (`127.0.0.1:<port>`) for Cursor BYOK, VS Code extensions, or persistent IDE sessions; prints exact `export` env vars. |
| `aguard spend [--today \| --session <id> \| --since <dur>]` | v0.1 (P0) | Display token counts, USD spend, cache-read savings, provider/model breakdown, and circuit-breaker events (`--json` supported). |
| `aguard audit --input <csv\|json> [--provider <p>]` | v0.1 (P0) | Compare vendor/intermediary billing export (or `aguard` session ledger) against direct-API pricing table; emit markup delta report. |
| `aguard history [--limit N] [--repo <path>]` | v0.1 (P0) | List snapshots with ID, timestamp, label/trigger (`pre-run`/`pre-turn`/`pre-undo`), file counts, CoW backend, and session spend. |
| `aguard diff [snapshot-id] [--path <glob>]` | v0.1 (P0) | Show added, modified, and deleted files (including untracked) plus unified diff between snapshot and current working tree. |
| `aguard undo [snapshot-id] [--dry-run] [--path <glob>] [--yes]` | v0.1 (P0) | Roll back working tree to snapshot (default: latest pre-run snapshot), automatically creating a `pre-undo` safety snapshot first. |
| `aguard gc [--apply]` | v0.1 (P0) | Prune expired snapshots and logs per retention/disk quota policy (`--dry-run` default unless `--apply` passed). |
| `aguard logs [--session <id>] [--errors-only] [--tail]` | v0.1 (P1) | Inspect redacted JSONL diagnostics for exit codes, proxy failures, breaker trips, and MCP OAuth/handshake errors. |
| `aguard doctor` | v0.1 (P1) | Verify CoW support (`APFS` / `reflink` / `fallback`), loopback bind, pricing table staleness, file permissions, and agent env-override detection. |
| `aguard canary run [-f aguard-canary.yaml] [--format json\|junit\|md]` | v0.2 (P1) | Execute pinned-model YAML prompt + deterministic assertion suite to detect instruction-following drift. |

---

### `FR-01` — Localhost LLM API Metering Reverse Proxy & Pricing Table *(P0 / Must — v0.1)*

**Purpose:** Intercept LLM API calls via standard env-var overrides (`OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE`, plus configurable alias `GOOGLE_GEMINI_BASE_URL`) with zero kernel TLS MITM, meter input/output/cached/reasoning tokens in real time, and surface live USD spend.

**Requirements:**
1. Bind strictly to loopback (`127.0.0.1:<ephemeral-or-configured-port>`); refuse non-loopback bind addresses (`0.0.0.0`, LAN IP) in v0.1.
2. Support provider-scoped route prefixes (`/openai/v1/...`, `/anthropic/v1/...`, `/gemini/v1beta/...`) so a single proxy instance handles multi-provider sessions simultaneously; preserve upstream path, query parameters, HTTP method, and non-hop-by-hop headers verbatim.
3. Parse token usage from **both non-streaming JSON responses and SSE (`text/event-stream`) streams** without buffering the entire response body:
   - **OpenAI Chat Completions & Responses API:** extract `usage.prompt_tokens`, `usage.completion_tokens`, `usage.prompt_tokens_details.cached_tokens`, `usage.completion_tokens_details.reasoning_tokens` (and `response.completed` events). Automatically inject `stream_options: {"include_usage": true}` on streaming chat requests when absent (configurable via `--no-inject-usage`).
   - **Anthropic Messages API:** extract `message_start.message.usage` (`input_tokens`, `cache_creation_input_tokens`, `cache_read_input_tokens`) and `message_delta.usage` (`output_tokens`).
   - **Gemini GenerateContent / StreamGenerateContent:** extract `usageMetadata` (`promptTokenCount`, `candidatesTokenCount`, `cachedContentTokenCount`, `thoughtsTokenCount`).
4. Load a **versioned local pricing table** (embedded baseline YAML + user-updatable `~/.agent-guardrails/pricing.yaml` with `schema_version`, `effective_date`, per-model `input_per_1m`, `output_per_1m`, `cache_read_per_1m`, `cache_write_per_1m`, `reasoning_per_1m`, and optional `long_context_threshold` tiering). Never require network access at startup; optional manual refresh via `aguard pricing update` only if user invokes it.
5. Output live spend status to `stderr` (single-line TTY status when interactive, periodic line-delimited updates when non-TTY, or suppressed with `--quiet`), e.g.:
   `[aguard] session=s_01JF cost=$0.42/$5.00 day=$1.88/$25.00 tok=41.2k/3.8k model=claude-sonnet-4-6 calls=7`
   When `--record-prompts` is **off** (default), persist metadata only: timestamp, provider, model, HTTP status, token counts, computed USD, request hash, duration, and TTFB.

**Edge Cases:**
- **Missing `usage` field (client disconnects mid-stream or provider omits usage):** Record `usage_source="estimated"` using conservative byte-ratio estimation (`chars / 4` fallback on sent payload + streamed delta bytes) and flag the receipt as estimated rather than silently counting `$0.00`.
- **Unknown model ID (day-0 release not in local pricing table):** Configurable `--on-unknown-model=warn|block` (default: `warn`); under `warn`, apply configurable fallback conservative rate (default: highest-tier rate of that provider family, flagged `pricing_source="fallback"`), print one-time stderr warning, and never crash the proxy.
- **Compressed upstream responses (`gzip`, `br`, `zstd`):** Either forward `Accept-Encoding: identity` for JSON/SSE usage parsing or transparently decode on a tee reader without breaking client forwarding.
- **Client uses proprietary bundled endpoint / OAuth plan that ignores `*_BASE_URL`:** Document clearly in `aguard doctor` and `--help`; do not silently claim `$0.00` — display `proxy_calls=0 (client may have bypassed *_BASE_URL)`.

**Acceptance Criteria:**
- `AC-01a`: Given mock OpenAI, Anthropic, and Gemini SSE streams, `aguard` extracts exact input, output, cached, and reasoning token counts within `0` token error and forwards chunks incrementally as they arrive.
- `AC-01b`: Computed USD matches `(tokens / 1e6) * rate` rounded via integer **nanodollars** (`int64`, `1 USD = 1e9` units — zero IEEE-754 float drift) against `pricing.yaml` fixture.
- `AC-01c`: `aguard run` rejects `host=0.0.0.0` in config with exit code `2` and actionable error message.
- `AC-01d`: With `--record-prompts` unset, zero prompt or completion text appears in SQLite or JSONL logs.

---

### `FR-02` — Intermediary-Markup vs. Direct-API Receipt Audit *(P0 / Must — v0.1)*

**Purpose:** Expose opaque retail token markups and unexplained per-call variance (`$0.05` vs `$45.74`, `EN-RF-021`, `EN-RF-020`, `EN-RF-022`).

**Requirements:**
1. `aguard audit --input <file>` accepts:
   - Native `aguard` ledger (`--input session:<id>` or `--since 30d`).
   - Generic CSV/JSON billing exports (with column mapping flags `--col-model`, `--col-input`, `--col-output`, `--col-cache-read`, `--col-billed-usd`, `--col-timestamp`, plus built-in preset profiles for common Cursor/OpenRouter CSV schemas, defaulting gracefully with clear error if required columns are missing).
2. Output per-call and aggregate comparison table:
   - `billed_usd` vs. `direct_api_usd` (computed using pinned `pricing.yaml` version and effective date).
   - `markup_usd = billed_usd - direct_api_usd` and `effective_multiplier = billed_usd / direct_api_usd`.
   - Top 5 costliest outlier calls and p50 / p95 / max per-call cost variance ratio (`max / p50`).
3. Support `--format table|json|markdown` and `--pricing-version <date>` for reproducible historical audits.

**Edge Cases:**
- Missing cache-token columns in vendor CSV → report range (`direct_api_min_usd` assuming cached vs. `direct_api_max_usd` assuming uncached) and label assumptions explicitly.
- Subscription flat-fee comparison (`--subscription-usd 20`) → print break-even note comparing monthly API-equivalent cost vs. flat subscription (`EN-RF-022`).

**Acceptance Criteria:**
- `AC-02a`: Auditing a synthetic 100-row Cursor-style CSV with a known `1.20x` markup and one `$45.74` outlier reports `effective_multiplier = 1.20 ± 0.01`, identifies the exact outlier row, and names the exact `pricing_version` used.
- `AC-02b`: Missing required CSV column exits with code `2` and lists detected header names.

---

### `FR-03` — Hard Spend Circuit Breakers & Runaway Agent-Loop Detection *(P0 / Must — v0.1)*

**Purpose:** Stop runaway bills *before* the next API call executes (`EN-RF-020`, `EN-RF-021`, `EN-EA-023`, `EN-EA-028`).

**Requirements:**
1. Enforce **three independent hard USD caps** (configurable globally in `config.yaml`, tighter-only in repo `.aguard.yaml`, or per-run CLI flags):
   - `--max-prompt-usd` (single API request / estimated upper bound for next call, default: `$2.00`).
   - `--max-session-usd` (cumulative spend in current `aguard run` session, default: `$10.00`).
   - `--max-day-usd` (rolling UTC calendar-day or local-day sum across all local sessions in SQLite, default: `$25.00`).
2. **Pre-flight atomic reservation:** Before forwarding an upstream request, estimate input token cost from payload size + worst-case `min(max_tokens, cap)` (if `max_tokens` absent, use configured heuristic ceiling), atomically check `committed_usd + in_flight_reserved_usd + est_usd <= cap` under an SQLite/in-memory mutex, and reconcile on response completion. Prevents concurrent subagent fan-out from blowing past the cap in parallel!
3. **Warning threshold:** Emit prominent stderr warning (and optional macOS/Linux desktop notification when enabled) at `80%` of session or daily cap (configurable via `warn_ratio`).
4. **Hard trip behavior:** When any cap or loop rule trips:
   - Return **HTTP `429 Too Many Requests`** to the agent with a provider-matching JSON error body (`{"error":{"type":"aguard_budget_exceeded","message":"..."}}` for OpenAI/Anthropic; standard Google RPC error JSON for Gemini) and headers `Retry-After: 3600`, `X-Aguard-Reason: budget_session_exceeded|budget_prompt_exceeded|budget_day_exceeded|loop_detected`.
   - Under `aguard run`, also terminate the child agent cleanly after a short grace period (`--abort-grace=2s`): `SIGINT` → wait `2s` → `SIGTERM` → wait `2s` → `SIGKILL` (process-group kill `-pgid` so spawned subagents die too). Use `--no-kill-on-trip` if user prefers HTTP 429-only soft halt inside interactive TUIs.
   - Exit code **`42`** for budget breaker trip; **`43`** for runaway loop trip.
5. **Runaway Agent-Loop Detector** (enabled by default; disable explicitly with `--no-loop-detect`):
   - **Identical-request hash loop:** ≥ `N` identical normalized request-body SHA-256 hashes (ignoring volatile headers/IDs) within rolling window `W` (default: `3` repeats in `60s`).
   - **Rapid tool-call / subagent burst:** ≥ `M` upstream API requests in `60s` exceeding configured rate (default: `40 req/min`) without user stdin input.
   - **No-progress burn loop:** ≥ `K` consecutive requests AND `≥ $X` session burn (default: `12` calls and `$3.00`) while workspace mtime/file-hash shows zero edits (prevents infinite read/retry spin).
6. **Non-widening repo config rule:** A repository-local `.aguard.yaml` may *tighten* (lower) spend limits or add ignore patterns, **never raise** caps above the user's global `~/.agent-guardrails/config.yaml` (prevents untrusted cloned repos from silently disabling spend protection!).

**Edge Cases:**
- Legitimate large refactoring burst with intentional high request rate: user passes `--max-rpm 120` or `--no-loop-detect` explicitly on CLI.
- Mid-flight response finishes slightly over estimate (e.g., long reasoning tokens): never drop already-returned user tokens; log actual cost, update ledger immediately, and block the *next* request cleanly.
- Clock skew / timezone DST across daily reset: default daily ledger uses `YYYY-MM-DD` UTC (configurable `day_reset_tz`).

**Acceptance Criteria:**
- `AC-03a`: With `--max-session-usd 0.50` and 5 concurrent requests each costing `$0.20`, at most 2 requests reach the mock upstream; the remaining ≥3 return HTTP `429` with `X-Aguard-Reason: budget_session_exceeded`, and committed spend never exceeds `$0.50` (for deterministic known `max_tokens`).
- `AC-03b`: Sending 3 identical POST bodies within 10s triggers HTTP `429` with `X-Aguard-Reason: loop_detected` and exit code `43` (or `429`-only with `--no-kill-on-trip`).
- `AC-03c`: A repo-local `.aguard.yaml` setting `max_session_usd: 500` when global config sets `max_session_usd: 10` leaves effective cap at `$10` and logs a `config_cap_clamped` warning.
- `AC-03d`: On trip during `aguard run`, child process and child subprocesses in its process group are terminated cleanly within `5s` (`abort-grace` + escalation).

---

### `FR-04` — `aguard run` Wrapper & Copy-on-Write Shadow Snapshots *(P0 / Must — v0.1)*

**Purpose:** Guarantee rollback safety for **untracked, uncommitted, and modified workspace files** before an agent touches disk (`EN-EA-025`).

**Requirements:**
1. Capture a complete shadow snapshot of the workspace root (detected git repo root if inside git, otherwise `--cwd` / current directory) **before launching the child agent command** (`trigger="pre-run"`).
2. Support snapshot modes via `--snapshot-mode`:
   - `run` (default, v0.1): snapshot once immediately before launching `<agent-cmd>`.
   - `turn` (opt-in wrapper hook): expose `aguard snapshot --label pre-turn` for agent lifecycle hooks (e.g., Claude Code/Codex pre-tool/user-prompt hooks) AND watch interactive Enter/stdin turns when `--pty` hook is configured.
   - `interval`: optional background CoW checkpoint every `Ns` (e.g., `--snapshot-interval=60s`) when dirty changes exist, skipping duplicate no-op snapshots.
3. **CoW Backend Selection Order (auto-detected, overridable via `--cow-backend`):**
   - **macOS APFS:** native `clonefile(2)` syscall (preferred, zero subprocess spawn) or `cp -c -R` fallback when directory semantics require it. Store shadow trees under `~/.agent-guardrails/snapshots/<repo_hash>/<snapshot_id>/tree/` — **same-volume check required**; if `~/.agent-guardrails` resides on a different volume than the repo, place snapshot blobs under `<repo_parent>/.aguard-snapshots/` or automatically warn and fall back to content-addressed store (never silently perform slow full copies on APFS!).
   - **Linux btrfs / xfs / overlay-reflink:** `FICLONE` `ioctl` (with `cp --reflink=auto` compatibility check). Same-mountpoint check required.
   - **Fallback (ext4, tmpfs, cross-volume):** Content-addressed SHA-256 object store (`~/.agent-guardrails/objects/<2hex>/<sha256>`) with per-snapshot JSON/SQLite manifest referencing file hashes, mode bits, and mtime; unchanged files are never re-copied.
4. **Exclusions (configurable):**
   - Default built-in exclusions (overridable in config / `.aguardignore`, gitignore-style glob syntax): `.git/objects`, `.git/lfs`, `node_modules`, `.venv`, `venv`, `__pycache__`, `target`, `dist`, `build`, `.next`, `.turbo`, `.cache`, `*.tmp`, `.aguard-snapshots`.
   - **Critical rule:** `.git/HEAD`, `.git/index`, `.git/refs`? Default **do NOT mutate `.git/` during undo** (preserve git commit history & refs unless `--include-git` is explicitly requested!). Only working-tree files outside excluded dirs are snapshotted/restored.
   - Capture **untracked files and gitignored user files that are NOT in the exclusion list** (e.g., `.env.local`, scratch notes, new source files, generated specs).
5. **Symlink & Safety Guardrails:**
   - Record symlinks **as symlinks** (never dereference symlink targets outside the repo root).
   - Refuse to snapshot `/` or `$HOME` directly unless `--allow-unsafe-root` is passed.
   - Warn/abort if non-excluded file count exceeds `max_files` (default: `50,000`) or total apparent size exceeds `max_repo_mb` (default: `2,048 MB`), printing the top 5 largest directories so users can add them to `.aguardignore`.

**Edge Cases:**
- Repo has spaces, Unicode, or CJK filenames → handle UTF-8 paths cleanly with zero shell interpolation.
- File deleted/created concurrently during snapshot (e.g., IDE autosave) → tolerate `ENOENT` on vanish during scan, log warning in snapshot metadata, never fail whole run.
- Read-only files (`0444`) → preserve original permissions in snapshot manifest; temporarily ensure write permission during restore, then re-apply exact original mode.
- Child exits cleanly while user ran no edits → snapshot still exists for audit/history or deduped as identical tree hash on `interval` mode.

**Acceptance Criteria:**
- `AC-04a`: Before `aguard run -- sh -c 'rm untracked.txt && echo bad > tracked.txt && echo extra > new.txt'`, `aguard` creates a snapshot capturing `untracked.txt` (untracked), `tracked.txt` (uncommitted edits included), and records pre-run manifest.
- `AC-04b`: On APFS same-volume repo with 10,000 source files (excluding `node_modules`), snapshot completes in `<300 ms` p95 and consumes negligible extra disk blocks (verified via `du`/block allocation delta).
- `AC-04c`: A symlink pointing to `/etc/hosts` or outside the repo root is stored as a symlink entry only; the target file is neither copied nor modified.
- `AC-04d`: Running `aguard run` on `ext4`/cross-volume transparently uses the content-addressed SHA-256 fallback and deduplicates unchanged files across consecutive snapshots.

---

### `FR-05` — `aguard diff`, `aguard undo [id]`, and `aguard history` *(P0 / Must — v0.1)*

**Purpose:** Instant, zero-surprise inspection and reversible rollback of destructive agent changes (`EN-EA-025`).

**Requirements:**
1. **`aguard history`:** Lists snapshots for current repo (default last 20, `--all`, `--json`) showing: `snapshot_id`, `created_at`, `trigger`, `cow_backend`, `file_count`, `added/modified/deleted` vs. current working tree, `linked_session_id`, and `session_cost_usd`.
2. **`aguard diff [snapshot-id]`** (default: latest non-`pre-undo` snapshot):
   - Shows summary counts (`+added`, `~modified`, `-deleted`, mode changes) plus unified text diff (binary files labeled `binary file differs (X -> Y bytes)`).
   - Supports `--path <glob>` to inspect a subset, `--stat` for summary-only, and `--max-lines` cap.
3. **`aguard undo [snapshot-id]`** (default: latest pre-run snapshot):
   - **Pre-undo safety snapshot:** ALWAYS takes a `trigger="pre-undo"` snapshot of the *current* working tree before applying any rollback — so running `aguard undo` twice or passing the `pre-undo` ID restores the undone changes!
   - **Preview-safe:** `--dry-run` prints exact files to restore, revert, or remove without touching disk.
   - **Three-way working-tree reconciliation:**
     - Files modified since snapshot → restored to snapshot content + original mode via atomic temp-file write + `rename(2)` (or CoW clone + rename).
     - Files deleted since snapshot (including **untracked** files) → recreated with parent directories + original mode.
     - Files newly created *after* snapshot (not in excluded dirs) → deleted (or moved to snapshot trash during `pre-undo`, recoverable via `pre-undo` snapshot!).
   - **Selective restore:** `--path <glob>` restricts rollback to matching paths only.
   - **Confirmation:** Interactive TTY prompts `[y/N]` when deleting `>10` newly created files or when `--dry-run` is not passed; `--yes` skips prompt for scripting.
   - Excluded paths (`node_modules`, `.git/objects`, `.git/refs`, `.git/HEAD`, etc.) are **never touched** during undo.

**Edge Cases:**
- Target snapshot contains files whose directory path was replaced by a symlink or regular file → unlink conflicting placeholder before recreating dir/file safely (refusing to follow symlink outside repo root).
- Snapshot corrupted/missing blob → fail fast **before** mutating any working-tree file (pre-flight integrity verify of all files to restore).
- Disk full mid-restore → atomic per-file rename ensures zero half-written truncated files; error output names exact snapshot ID and `pre-undo` ID for recovery.

**Acceptance Criteria:**
- `AC-05a`: After `rm untracked.txt && echo bad > tracked.txt && echo extra > new.txt`, `aguard undo --yes` restores exact byte-for-byte contents of `untracked.txt` and `tracked.txt`, removes `new.txt`, leaves `node_modules/` untouched, and creates a `pre-undo` snapshot restoring `new.txt` if undone.
- `AC-05b`: `aguard undo --dry-run` makes zero filesystem mutations and returns exit code `0`.
- `AC-05c`: Corrupting one blob in the content-addressed store causes `aguard undo` to abort *prior* to modifying any repo file with non-zero exit code and exact corrupted path/hash.
- `AC-05d`: `aguard undo --path 'src/*.go'` restores only matching Go files and leaves other modified files untouched.

---

### `FR-06` — Local State, Configuration & SQLite Store (`~/.agent-guardrails/`) *(P0 / Must — v0.1)*

**Purpose:** Durable, self-contained local persistence with bounded disk usage and predictable config precedence.

**Requirements:**
1. Directory layout created with `0700` permissions (files `0600`):
   - `~/.agent-guardrails/config.yaml` — global defaults (caps, excludes, retention, proxy port range, redaction settings).
   - `~/.agent-guardrails/pricing.yaml` — versioned local pricing table (overrides embedded defaults).
   - `~/.agent-guardrails/state.db` — pure-Go SQLite (`modernc.org/sqlite`) in `WAL` mode with `busy_timeout=5000`, `foreign_keys=ON`, `synchronous=NORMAL`.
   - `~/.agent-guardrails/snapshots/` and `~/.agent-guardrails/objects/` — CoW trees / content-addressed blobs (plus same-volume `.aguard-snapshots/` pointer when needed).
   - `~/.agent-guardrails/logs/sessions/<session_id>.jsonl` — structured diagnostic logs (`FR-07`).
2. **Configuration precedence (strict non-widening for spend caps):**
   1. Explicit CLI flags (highest, user-typed)
   2. `~/.agent-guardrails/config.yaml` (user global ceiling)
   3. Repo-local `<repo>/.aguard.yaml` (may *lower* caps, *add* exclusions, *add* canary suites; may *never* raise caps or weaken security/redaction flags)
   4. Built-in safe defaults
3. **Retention & Garbage Collection (`aguard gc`):**
   - Configurable `retention_days` (default `14`), `max_snapshots_per_repo` (default `50`), `max_storage_mb` (default `5120`), `max_log_days` (default `30`).
   - Unreferenced content-addressed blobs pruned atomically inside GC after verifying no live snapshot row references them.
   - `aguard gc` prints reclaimable bytes and candidate snapshot count; deletes only with `--apply`.
   - Non-blocking background warning if total storage exceeds `max_storage_mb` during `aguard run`.

**Edge Cases:**
- Concurrent `aguard run` invocations in two terminal tabs → SQLite WAL + `busy_timeout` + unique ULID/UUIDv7 session and snapshot IDs prevent lock errors or collisions.
- `AGUARD_HOME` env override supported for isolated testing and CI without touching `~/.agent-guardrails/`.

**Acceptance Criteria:**
- `AC-06a`: `AGUARD_HOME=/tmp/test-aguard aguard init` creates directory with mode `0700`, `state.db` with WAL enabled, `config.yaml`, and `pricing.yaml` with mode `0600`.
- `AC-06b`: Two simultaneous `aguard run` sessions share daily spend ledger accurately with zero `SQLITE_BUSY` failures across 50 concurrent API calls.
- `AC-06c`: `aguard gc --apply` deletes expired snapshots and orphan blobs while preserving snapshots referenced by `keep=true` or within `max_snapshots_per_repo`.

---

### `FR-07` — Structured Session, Crash & MCP Diagnostics Log *(P1 / Should — v0.1)*

**Purpose:** Eliminate silent IDE/CLI extension crashes and opaque MCP OAuth failures (`EN-EA-026`, `EN-EA-027`).

**Requirements:**
1. Every `aguard run` and `aguard proxy` session appends structured JSONL events to `~/.agent-guardrails/logs/sessions/<session_id>.jsonl` with fields: `ts`, `session_id`, `event_type`, `severity`, `component` (`wrapper|proxy|snapshot|breaker|child|mcp`), `message`, `data` (structured map), and `redacted: true`.
2. Capture mandatory diagnostic event types:
   - `session_start` / `session_end` (command basename, repo hash, CoW backend, env-override vars injected — *never* raw API key values or full argv if `--redact-args` flags detect tokens).
   - `child_exit` (exact exit code, POSIX signal e.g. `SIGTRAP`/`SIGSEGV`/`SIGKILL`, exit `133` macOS/Chromium trap annotation, duration, stderr tail up to 16 KB redacted).
   - `proxy_error` (upstream DNS/TLS/timeout/5xx/HTTP status, reset mid-stream).
   - `budget_warn` / `budget_trip` / `loop_trip`.
   - `snapshot_created` / `snapshot_warn` / `undo_executed`.
   - `mcp_diagnostic` (when `--capture-stderr` is enabled or on non-zero child exit: pattern-match stderr for MCP handshake/OAuth markers such as `Unrecognized client_id`, `invalid_client`, `oauth`, `JSON-RPC`, `ECONNREFUSED`, `MCP`, extracting concise structured error trace into the JSONL record).
3. **Mandatory Secret Redaction Pipeline** applied to *all* log messages, stderr tails, headers, and error traces before writing to disk:
   - Strip/replace values of `Authorization`, `Proxy-Authorization`, `x-api-key`, `api-key`, `Cookie`, `Set-Cookie`, `X-Goog-Api-Key`.
   - Scrub URL query parameters named `key`, `api_key`, `token`, `access_token`, `client_secret`, `code`.
   - Regex-scrub common key shapes: `sk-[A-Za-z0-9_-]{16,}`, `sk-ant-[A-Za-z0-9_-]{16,}`, `AIza[A-Za-z0-9_-]{20,}`, `ghp_[A-Za-z0-9]{20,}`, `eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+` (JWTs).
4. `aguard logs [--session <id>] [--errors-only] [--component <c>] [--tail]` formats readable output or raw `--json`.
5. `aguard doctor` checks loopback binding, CoW backend + same-volume check, pricing table age (`>45d` warning), permissions (`0700`/`0600`), and known CLI agent binary detection (`claude`, `codex`, `cursor`).

**Edge Cases:**
- Child prints binary junk to stderr → sanitize non-UTF-8 bytes safely; cap stderr tail ring buffer at `64 KB` in memory (`16 KB` persisted on exit/error) so noisy builds never spike RAM.
- Child exits via signal (e.g., `SIGTRAP` / exit `133` as in `EN-EA-026`) → emit clear hint (e.g., `signal=SIGTRAP (exit 133): native crash or Electron/V8 trap`).

**Acceptance Criteria:**
- `AC-07a`: Running a mock command that prints `{"message":"Unrecognized client_id"}` + `Authorization: Bearer sk-ant-api03-TESTSECRET1234567890` and exits `133` produces a JSONL record containing `event_type="mcp_diagnostic"`, `exit_code=133`, `Unrecognized client_id`, and **zero occurrence** of `TESTSECRET`.
- `AC-07b`: Passing a Gemini URL with `?key=AIzaSyDummySecretKey123456789012` through the proxy logs `key=[REDACTED]` in any `proxy_error` event while forwarding the real key upstream.
- `AC-07c`: `aguard doctor` reports CoW backend status (`apfs_clonefile`, `reflink`, or `content_addressed_fallback`), pricing table age, and DB health with exit code `0` (or `1` if hard misconfiguration exists).

---

### `FR-08` — Lightweight `aguard canary run` Regression Suite *(P1 / Could — v0.2 Stretch)*

**Purpose:** Detect silent server-side model instruction-following drift across pinned models (`EN-EA-024`, `CN-PL-029`, `CN-PL-028`, `EN-RF-026`).

**Requirements:**
1. Accept a lightweight YAML file (`aguard-canary.yaml`, overridable with `-f`):
   - `model` (pinned model ID, e.g., `claude-sonnet-4-6-20260115` or list of models for comparison)
   - `budget_max_usd` (hard cap for the canary run itself, reusing `FR-03`)
   - `cases[]`: `id`, `prompt`, optional `fixture_dir` (isolated temp copy using CoW!), `exec_mode` (`api` direct prompt or `agent` CLI command), `timeout_s`, and deterministic `assert[]` rules:
     - `must_contain` / `must_not_contain` (substring or regex)
     - `json_schema` (valid JSON + required keys)
     - `files_touched_allowlist` (fails if agent edits outside allowed paths — catches instruction disobedience!)
     - `command_exit_zero` (e.g., `go test ./...` passes inside fixture)
     - `max_cost_usd` & `max_calls`
2. Store canary run summaries (pass/fail per case, model ID, latency, tokens, cost, git SHA) in SQLite `canary_runs` table (v0.2 migration) for longitudinal drift diffing (`aguard canary diff <run1> <run2>`).
3. Emit `--format table|json|junit|md` suitable for nightly GitHub Actions; exit code `0` (all passed), `1` (assertion failure/regression), `42` (budget cap hit).

**Edge Cases:**
- Non-deterministic LLM outputs → support `trials: N` and `pass_at_k` / `pass_rate_min` threshold (e.g., `>= 2/3` pass) to avoid flaky CI alerts.
- Fixture mutation isolation → always execute `agent` canary cases inside an ephemeral temp directory cloned via CoW, never touching the live repo.

**Acceptance Criteria:**
- `AC-08a`: A 3-case YAML suite running against mock HTTP responses passes deterministically, enforces `budget_max_usd`, emits valid JUnit XML, and returns exit `1` when an assertion (including `files_touched_allowlist`) fails.
- `AC-08b`: Comparing two stored runs flags a pass→fail transition on the same pinned `model` ID as a `regression`.

---

## 5. Non-Functional Requirements

| Category | ID | Requirement | Target / Verification Metric |
| :--- | :---: | :--- | :--- |
| **Proxy Latency** | `NFR-01` | Streaming reverse proxy overhead (excluding upstream network & TTFB) | **`< 5 ms` p99** added latency; zero full-body buffering on SSE streams |
| **Snapshot Speed** | `NFR-02` | Pre-run shadow snapshot on same-volume macOS APFS (`10,000` files, ~150 MB after default excludes) | **`< 300 ms` p95** (`clonefile(2)` / `cp -c`); Linux btrfs/xfs reflink **`< 1.5 s` p95**; content-addressed fallback cold `< 4 s`, warm incremental `< 800 ms` |
| **Memory Footprint** | `NFR-03` | Resident Set Size (RSS) during active streaming proxy + wrapper session | **`< 40 MB` RSS** peak under normal streaming load (`< 15 MB` idle proxy); stderr buffer capped at `64 KB` |
| **Binary Footprint** | `NFR-04` | Single static cross-compiled binary (`CGO_ENABLED=0`, stripped `-s -w`) | **`< 25 MB`** per target (`darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`); zero external runtimes |
| **Precision** | `NFR-05` | Cost arithmetic | Exact `int64` **nanodollars** (`1 USD = 1e9`); zero floating-point accumulation drift |
| **Security & Loopback** | `NFR-06` | Network & secret isolation | Loopback-only (`127.0.0.1`); `0700` dir / `0600` file perms; redact `Authorization`, `x-api-key`, `api-key`, `Proxy-Authorization`, `X-Goog-Api-Key`, URL `key=` params, and known token regexes in all logs & receipts |
| **Privacy Default** | `NFR-07` | Zero code/prompt exfiltration | Metadata/tokens/cost only by default; `--record-prompts` strictly opt-in; **zero telemetry phoning home**; no cloud account required |
| **Crash Safety** | `NFR-08` | Power-loss / `SIGKILL` resilience | SQLite `WAL` + `busy_timeout=5000`; atomic write-to-temp + `rename(2)` on undo/config/pricing updates; pre-flight blob verification before undo mutates repo |
| **Offline Resilience** | `NFR-09` | Network-disconnected operation | `init`, `snapshot`, `diff`, `undo`, `history`, `spend`, `audit`, `logs`, `gc`, `doctor` operate 100% offline using embedded/local pricing table |
| **Concurrency** | `NFR-10` | Parallel subagent calls & multi-terminal runs | Zero race conditions (`go test -race` clean); atomic spend reservation under mutex + WAL prevents parallel overspend |

---

## 6. Out of Scope & Banned Anti-Patterns

### 6.1 Explicit Non-Goals (v0.1)

- **No cloud SaaS control plane or SOC2 portal** (reserved for future paid Team Dashboard tier after CLI validation).
- **No custom IDE fork or VS Code extension fork** (works alongside existing CLIs/IDEs via env overrides and standalone proxy).
- **No forced kernel TLS MITM or root CA certificate installation** in v0.1 (explicitly avoids invasive security posture; limitation on closed bundled-subscription IDE traffic is documented honestly).
- **No `%` token markup monetization or token reselling** (flat per-seat team pricing only; never become the middleman users hate in `EN-RF-021`).
- **No Windows native NTFS/VSS snapshot support in v0.1** (deferred post-v0.2; v0.1 targets macOS + Linux).
- **No serverless hosting proxy / CDN caching linter** (e.g., Vercel/Deno egress spikes in `EN-RF-023`).
- **No SaaS paywall copy auditing, multimodal OCR cropping, or moderation classifiers** (`EN-EA-018`, `CN-PL-030`, `CN-PL-031`), and no non-coding consumer booking confirmation cards (`EN-RF-063`).

### 6.2 Banned Anti-Patterns

| Anti-Pattern | Why Banned |
| :--- | :--- |
| Logging raw API keys, auth headers, or prompt bodies by default | Direct security breach risk; violates developer trust and `NFR-06`/`NFR-07`. |
| Failing open (allowing requests) when a hard spend cap is breached | Defeats the core spend-firewall guarantee (`FR-03`). |
| Destructive `aguard undo` without a `pre-undo` safety snapshot | Turning a safety tool into a second data-loss vector (`EN-EA-025`). |
| Silently dereferencing symlinks outside repo root during snapshot/undo | Arbitrary host-file read/overwrite vulnerability. |
| Buffering entire SSE response bodies in memory before streaming | Breaks perceived agent latency (`NFR-01`) and balloons RSS (`NFR-03`). |
| Letting cloned repo `.aguard.yaml` raise global spend caps | Supply-chain bypass allowing untrusted repos to drain API keys. |
| Requiring login, account signup, or telemetry opt-out to run local CLI | Breaks local-first OSS adoption and trust. |
| Charging a `%` fee on proxied token volume | Reproduces the intermediary-markup resentment documented in `EN-RF-020`/`EN-RF-021`. |

---

## 7. System Architecture & Tech Stack

### 7.1 Tech Stack

- **Language & Build:** **Go `1.23+`**, `CGO_ENABLED=0`, static cross-compilation (`darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`).
- **Database:** Pure-Go SQLite via **`modernc.org/sqlite`** (zero CGo, single-file portability, WAL mode).
- **HTTP / Proxy:** Go stdlib `net/http` + custom streaming `httputil.ReverseProxy` director/tee (no heavy web framework).
- **CLI & Config:** Lean stdlib `flag`/subcommand router (or `github.com/spf13/cobra`) + `gopkg.in/yaml.v3`.
- **Snapshot Backends:**
  - macOS APFS: `golang.org/x/sys/unix` (`Clonefile`) with `cp -c -R` fallback.
  - Linux btrfs/xfs: `golang.org/x/sys/unix` (`FICLONE` ioctl) with `cp --reflink=auto` fallback.
  - Fallback: stdlib `crypto/sha256` content-addressed object store.
- **Conceptual Package Layout (v0.1 target; no code exists yet):**
  `cmd/aguard/`, `internal/config/`, `internal/store/`, `internal/pricing/`, `internal/proxy/`, `internal/breaker/`, `internal/snapshot/`, `internal/diffundo/`, `internal/diagnostics/`, `internal/redact/`, `internal/audit/`, `internal/canary/` (v0.2).

### 7.2 High-Level Architecture Diagram

```mermaid
flowchart LR
    subgraph User["Developer Machine (Local Only)"]
        CLI["aguard CLI Wrapper"]
        Agent["Coding Agent (Claude Code / Codex / Cursor BYOK)"]
        FS["Working Tree (Tracked + Untracked Files)"]
    end

    subgraph Core["aguard Runtime (Single Go Binary)"]
        Snap["CoW Snapshot Engine (APFS / Reflink / CAS)"]
        Proxy["Loopback Metering Proxy (127.0.0.1:PORT)"]
        Breaker["Circuit Breaker & Loop Detector"]
        Price["Local Pricing Table (pricing.yaml)"]
        Redact["Secret Redaction Pipeline"]
        DB["SQLite Store (state.db, WAL)"]
        Log["Diagnostics Log (JSONL)"]
    end

    subgraph Store["~/.agent-guardrails/ (0700)"]
        Objects["Shadow Trees / SHA-256 Objects"]
    end

    subgraph Up["Upstream LLM APIs"]
        OAI["OpenAI API"]
        ANT["Anthropic API"]
        GEM["Gemini API"]
    end

    CLI -->|"1. Pre-run snapshot"| Snap
    Snap <-->|"clonefile / reflink / diff / undo"| FS
    Snap <-->|"store / read"| Objects
    Snap -->|"metadata"| DB
    CLI -->|"2. Inject *_BASE_URL & exec"| Agent
    Agent -->|"HTTP / SSE (API requests)"| Proxy
    Proxy <-->|"reserve / reconcile / 429 check"| Breaker
    Breaker <-->|"session & day ledger"| DB
    Breaker -->|"token rates"| Price
    Proxy -->|"stream pass-through"| OAI
    Proxy -->|"stream pass-through"| ANT
    Proxy -->|"stream pass-through"| GEM
    Agent -->|"exit code & stderr tail"| CLI
    CLI --> Redact
    Proxy --> Redact
    Redact --> Log
```

### 7.3 Local SQLite Schema (`~/.agent-guardrails/state.db`)

Pragmas executed on open: `PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000; PRAGMA foreign_keys=ON; PRAGMA synchronous=NORMAL;`

```sql
CREATE TABLE IF NOT EXISTS schema_migrations (
    version     INTEGER PRIMARY KEY,
    applied_at  TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    id                 TEXT    PRIMARY KEY,          -- ULID/UUIDv7
    repo_hash          TEXT    NOT NULL,             -- SHA-256 of canonical repo root
    repo_path          TEXT    NOT NULL,
    command_name       TEXT    NOT NULL,             -- basename only by default
    started_at         TEXT    NOT NULL,             -- RFC3339Nano UTC
    ended_at           TEXT,
    exit_code          INTEGER,
    signal_name        TEXT,
    pre_snapshot_id    TEXT,
    max_prompt_nd      INTEGER NOT NULL,             -- nanodollars (1 USD = 1e9)
    max_session_nd     INTEGER NOT NULL,
    max_day_nd         INTEGER NOT NULL,
    total_cost_nd      INTEGER NOT NULL DEFAULT 0,
    total_calls        INTEGER NOT NULL DEFAULT 0,
    breaker_state      TEXT    NOT NULL DEFAULT 'ok', -- ok|warn|budget_trip|loop_trip
    FOREIGN KEY (pre_snapshot_id) REFERENCES snapshots(id) ON DELETE SET NULL
);

CREATE TABLE IF NOT EXISTS api_calls (
    id                 TEXT    PRIMARY KEY,
    session_id         TEXT    NOT NULL,
    day_bucket         TEXT    NOT NULL,             -- YYYY-MM-DD (UTC or config tz)
    ts                 TEXT    NOT NULL,
    provider           TEXT    NOT NULL,             -- openai|anthropic|gemini
    model              TEXT    NOT NULL,
    endpoint_path      TEXT    NOT NULL,
    request_sha256     TEXT    NOT NULL,             -- normalized body hash for loop detect
    http_status        INTEGER NOT NULL,
    is_stream          INTEGER NOT NULL DEFAULT 0,
    input_tokens       INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0,
    reasoning_tokens   INTEGER NOT NULL DEFAULT 0,
    reserved_nd        INTEGER NOT NULL DEFAULT 0,
    cost_nd            INTEGER NOT NULL DEFAULT 0,
    usage_source       TEXT    NOT NULL,             -- exact|estimated
    pricing_source     TEXT    NOT NULL,             -- table|fallback
    pricing_version    TEXT    NOT NULL,
    duration_ms        INTEGER NOT NULL DEFAULT 0,
    ttfb_ms            INTEGER,
    blocked_reason     TEXT,                         -- NULL or X-Aguard-Reason value
    FOREIGN KEY (session_id) REFERENCES sessions(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_api_calls_day ON api_calls(day_bucket, blocked_reason);
CREATE INDEX IF NOT EXISTS idx_api_calls_session_ts ON api_calls(session_id, ts);
CREATE INDEX IF NOT EXISTS idx_api_calls_hash_ts ON api_calls(session_id, request_sha256, ts);

CREATE TABLE IF NOT EXISTS snapshots (
    id                 TEXT    PRIMARY KEY,
    repo_hash          TEXT    NOT NULL,
    repo_path          TEXT    NOT NULL,
    session_id         TEXT,
    trigger            TEXT    NOT NULL,             -- pre-run|pre-turn|pre-undo|manual|interval
    cow_backend        TEXT    NOT NULL,             -- apfs_clonefile|reflink|cas
    storage_path       TEXT    NOT NULL,             -- tree path (CoW) or 'cas'
    tree_sha256        TEXT    NOT NULL,
    file_count         INTEGER NOT NULL,
    apparent_bytes     INTEGER NOT NULL,
    created_at         TEXT    NOT NULL,
    keep               INTEGER NOT NULL DEFAULT 0,
    status             TEXT    NOT NULL DEFAULT 'ready' -- pending|ready|corrupt|pruned
);
CREATE INDEX IF NOT EXISTS idx_snapshots_repo_ts ON snapshots(repo_hash, created_at DESC);

CREATE TABLE IF NOT EXISTS snapshot_files (
    snapshot_id        TEXT    NOT NULL,
    rel_path           TEXT    NOT NULL,
    entry_type         TEXT    NOT NULL,             -- file|symlink|dir
    sha256             TEXT,                         -- NULL for dir; target hash/text for symlink
    symlink_target     TEXT,
    size_bytes         INTEGER NOT NULL DEFAULT 0,
    mode               INTEGER NOT NULL,
    mtime_unix_ns      INTEGER NOT NULL,
    PRIMARY KEY (snapshot_id, rel_path),
    FOREIGN KEY (snapshot_id) REFERENCES snapshots(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_snapshot_files_sha ON snapshot_files(sha256) WHERE sha256 IS NOT NULL;

CREATE TABLE IF NOT EXISTS pricing_versions (
    version            TEXT    PRIMARY KEY,
    effective_date     TEXT    NOT NULL,
    source_path        TEXT    NOT NULL,
    loaded_at          TEXT    NOT NULL
);

-- v0.2 migration reserved: canary_runs (id, model, suite_sha256, git_sha, pass_count, fail_count, cost_nd, created_at)
```

### 7.4 Proxy HTTP & Diagnostic Contracts

**Injected Environment Variables (`aguard run`):**
- `OPENAI_BASE_URL=http://127.0.0.1:<port>/openai/v1` (forwards to upstream `https://api.openai.com/v1` or prior `OPENAI_BASE_URL`)
- `ANTHROPIC_BASE_URL=http://127.0.0.1:<port>/anthropic` (forwards to upstream `https://api.anthropic.com` or prior `ANTHROPIC_BASE_URL`)
- `GEMINI_API_BASE=http://127.0.0.1:<port>/gemini` (forwards to upstream `https://generativelanguage.googleapis.com` or prior `GEMINI_API_BASE`; optional alias `GOOGLE_GEMINI_BASE_URL` mirrored when enabled)
- `AGUARD_SESSION_ID=<session_id>` (informational for hook scripts)

**Circuit-Breaker HTTP `429` Response Contract:**
```json
{
  "error": {
    "type": "aguard_budget_exceeded",
    "code": "budget_session_exceeded",
    "message": "aguard blocked request: session cap $10.00 reached (committed $9.84 + reserved $0.42). Run `aguard spend` or raise --max-session-usd."
  }
}
```
Response headers: `Content-Type: application/json`, `Retry-After: 3600`, `X-Aguard-Reason: budget_prompt_exceeded|budget_session_exceeded|budget_day_exceeded|loop_detected`, `X-Aguard-Session-Id: <id>`. *(For `/gemini/...`, wrap in Google RPC envelope `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"..."}}`.)*

**JSONL Diagnostic Event Shape:**
```json
{"ts":"2026-12-22T05:10:01.123Z","session_id":"01JFXYZ...","event_type":"mcp_diagnostic","severity":"error","component":"mcp","message":"Detected MCP OAuth client error in stderr","data":{"exit_code":133,"signal":"SIGTRAP","matched_pattern":"Unrecognized client_id","stderr_tail":"...[REDACTED]..."},"redacted":true}
```

**CLI Exit Codes:** `0` success (or child exit `0`), `1` runtime/IO/canary assertion failure, `2` invalid CLI args or insecure config, `42` spend circuit-breaker trip, `43` runaway loop trip, or pass-through child exit code when non-zero and no breaker tripped.

---

## 8. Milestones & Delivery Plan

| Phase | Timeline | Deliverables | Concrete Exit Gate |
| :--- | :--- | :--- | :--- |
| **M1 — MVP (v0.1)** | **Weeks 1–2** | `aguard init`, `proxy`, `run`, `spend`, `audit`, `history`, `diff`, `undo`, `gc`; env-override proxy (`OpenAI`/`Anthropic`/`Gemini`), SSE metering, nanodollar SQLite ledger, 3-tier caps + HTTP 429 + loop detector, APFS/reflink/CAS CoW snapshots, secret redaction | All `P0` `AC-01`–`AC-06` green on macOS `arm64` & Linux `amd64`; `go test -race` clean; `<5 ms` proxy p99 & `<300 ms` APFS 10k-file snapshot benchmarks pass; `<40 MB` RSS; zero-secret-leak test passes |
| **M2 — Alpha (v0.1.x)** | **Weeks 3–4** | `FR-07` (`aguard logs`, `aguard doctor`, MCP/exit-133 stderr classifier), pre-turn hook snippet docs for Claude Code & Codex CLI, Cursor BYOK setup guide, Homebrew tap + GitHub Releases checksummed binaries (`darwin`/`linux`, `arm64`/`amd64`), 10–25 dogfood users | Tested end-to-end against real Claude Code, Codex CLI, and Cursor BYOK sessions; zero data-loss incidents in dogfooding; median snapshot time `<300 ms` on real monorepo subset; README + quickstart `<2 min` time-to-first-`/undo` |
| **M3 — Stretch (v0.2)** | **Weeks 5–8** | `FR-08` (`aguard canary run` + `canary diff` + JUnit GitHub Action template), shareable non-secret policy YAML export, pricing table signed refresh (`aguard pricing update`), Windows support RFC evaluation, Team Dashboard architecture RFC | Canary suite detects synthetic instruction-following regression across 2 pinned mock/live models; CI GitHub Action verified; ≥15% of active users test canary or multi-session budgets (informs kill/pivot gate below) |

---

## 9. Verification & Testing Strategy

| Layer | Scope & Test Cases | Pass Criteria |
| :--- | :--- | :--- |
| **Unit Tests** | Nanodollar pricing math (incl. cache read/write, reasoning tokens, long-context tiering); OpenAI/Anthropic/Gemini SSE chunk parsers (split-chunk TCP boundaries); header/query-key/regex secret redactor; `.aguardignore` matcher; loop-detector hash & window logic; config non-widening cap clamping | `>85%` coverage on `internal/pricing`, `internal/breaker`, `internal/redact`, `internal/proxy`; zero float math in cost path; `go test -race ./...` passes |
| **Proxy & Circuit-Breaker Integration** | `httptest` mock upstream servers for all 3 providers (streaming + non-streaming + 5xx + timeout + missing `usage`); 20-goroutine concurrent request burst racing against `$0.50` cap; loop detection with identical bodies & no-progress burn; HTTP `429` schema validation per provider | Committed spend never exceeds hard cap on deterministic `max_tokens`; exact `X-Aguard-Reason` header & JSON envelope per provider; graceful abort kills spawned child process group within `5s` |
| **APFS / CoW / CAS Rollback Tests** | Real filesystem test matrix (APFS `clonefile`, Linux `reflink` in CI container/btrfs loopback image when available, forced `--cow-backend=cas` fallback): untracked files, uncommitted edits, deleted untracked files, newly created files, CJK/space filenames, read-only `0444` files, symlink pointing outside repo root, excluded `node_modules/` untouched, double-`undo` (`undo` of `pre-undo`), `--path` selective undo, `--dry-run` immutability | Byte-for-byte SHA-256 tree match post-undo; symlink target untouched; `node_modules/` mtime/contents untouched; `undo --dry-run` zero writes |
| **Fault Injection & Crash Resilience** | `SIGKILL` injected mid-snapshot and mid-undo; corrupted CAS blob prior to undo; upstream TCP reset mid-SSE stream; disk-quota exhaustion simulation; malformed/truncated SQLite WAL check; child process emitting exit `133` (`SIGTRAP`) + `Unrecognized client_id` + fake API keys (`sk-ant-...`, `sk-proj-...`, `AIza...`, `Bearer ...`) | Zero half-written restored files; corrupted blob aborts *before* touching repo; mid-stream reset records `usage_source="estimated"`; zero occurrences of fake secret strings across entire `AGUARD_HOME` |
| **Benchmarks & Static Build Audit** | Synthetic 10,000-file repo benchmark (`testing.B` + wall-clock script); local SSE echo benchmark for proxy p99 overhead and peak RSS (`runtime.MemStats` + OS `maxrss`); release build checks (`CGO_ENABLED=0`, `file`/`ldd`/`otool -L` confirming zero dynamic non-OS deps) | `<5 ms` p99 proxy overhead; `<300 ms` p95 APFS snapshot; `<40 MB` peak RSS; static binary `<25 MB` |

---

## 10. Validation, Monetization, Risks & Kill Criteria

### 10.1 30-Day Post-Launch Validation Metrics

Aligned with `OPP-04` and `OPP-05` report targets (measured via public GitHub/release signals, opt-in feedback forms, and design-partner interviews — **zero silent CLI telemetry**):

| Metric | 30-Day Target | Signal |
| :--- | :---: | :--- |
| GitHub Stars (OSS CLI) | `>= 1,000` | Resonance of combined spend-firewall + `/undo` wedge |
| Release Binary Downloads / Homebrew Installs | `>= 1,500` | Organic developer pull (HN / GitHub / Claude & Codex issues) |
| Active Weekly Design-Partner Users (interviewed / Discord) | `>= 30` | Repeat retention beyond one-off curiosity |
| Paid Team Governance Trial Signups / LOIs (`$15–$29/seat/mo`) | `>= 50` seats or `>= 5` team LOIs | Validates willingness to pay flat SaaS (zero `%` markup) |
| Real Incident Saves (voluntarily reported) | `>= 10` (loop stops or untracked `/undo` saves) | Proof of high-severity hard-dollar / data-loss ROI |

### 10.2 Monetization Ladder

1. **Free OSS Local CLI (`aguard`):** Full spend firewall, CoW `/undo`, receipt audit, diagnostics, and local canary runner — permanently free, local-first, no login required.
2. **Paid Team Governance & Budget Dashboard (`$15–$29 / seat / month` flat):** Shared org/team budget policies, cross-developer spend ledger (aggregated metadata only — no source code or prompts), model-regression canary alerting (Slack/GitHub), policy drift gates, and exportable audit CSV/JSON. **Explicit promise: NEVER charge a `%` of token spend.**

### 10.3 Key Risks & Mitigations

| Risk | Likelihood | Impact | Mitigation |
| :--- | :---: | :---: | :--- |
| **Native `/undo` & spend caps shipped by OpenAI / Anthropic / Cursor** | High | High | Differentiate on **vendor-neutral cross-agent ledger** (`Claude + Codex + Cursor`), **untracked/gitignored CoW snapshots**, **direct-API markup audit (`FR-02`)**, and **multi-model canary regression CI (`FR-08`)**. |
| **Closed clients ignoring `*_BASE_URL` env overrides** (e.g., bundled Cursor Pro credits, desktop/iOS consumer apps) | High | Medium | Target CLI & BYOK API-key workflows first; detect `0` proxied calls in `aguard doctor`; support CSV/JSON receipt import in `aguard audit`; keep TLS MITM deferred until validated demand warrants opt-in complexity. |
| **Pricing-table staleness as vendors change rates/models** | Medium | Medium | Versioned `pricing.yaml` with `>45d` warning in `aguard doctor`, `fallback` conservative estimator on day-0 models, and explicit `pricing_version` stamped on every receipt. |
| **False-positive loop detection halting legitimate long refactors** | Medium | Medium | Pair rate/hash thresholds with workspace-edit progress detection; print exact trigger reason + single flag (`--no-loop-detect` / `--max-rpm`) to continue cleanly. |
| **Cross-volume CoW fallback silently slow on large repos** | Medium | High | Explicit same-volume check before APFS/reflink clone; clear warning + `max_files` guardrail + default heavy-cache exclusions. |

### 10.4 Explicit Kill / Pivot Criteria

Aligned directly with `OPP-04` and `OPP-05` kill conditions in `reports/negative_reviews_innovation_report.md`:

1. **`OPP-04` Spend-Firewall Kill / Pivot:** If native vendor budget controls across the top 3 coding agents reach `>80%` accuracy/visibility within **6 months** **AND** team pilot monthly churn exceeds **`10%/mo`**, pivot away from individual metering into **multi-vendor AI routing/arbitrage & FinOps procurement audits** for engineering/finance teams.
2. **`OPP-05` Local `/undo` Kill / Pivot:** If first-party CLIs (Codex CLI, Claude Code) close the untracked-file rollback gap natively **AND** **`<15%`** of active OSS wrapper users invoke multi-vendor regression testing (`aguard canary`, v0.2), narrow scope into **B2B high-stakes agent guardrails** (immutable confirmation cards & action receipts for customer-facing agents, mirroring `EN-RF-063`).
3. **30-Day Early-Abort Gate:** If 30 days post-v0.1 launch yields `<200` GitHub stars **and** `<10` repeat weekly users **and** `<5` team trial requests despite direct distribution in Claude Code/Codex/Cursor communities, pause new feature work (defer v0.2) and re-interview users on whether the friction is setup (`*_BASE_URL` vs. native hooks) or insufficient urgency.
