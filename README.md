# `agent-guardrails` (`aguard`)

Local-first **spend firewall** and **copy-on-write shadow-filesystem `/undo` safety wrapper** for AI coding agents (Claude Code, Codex CLI, Cursor BYOK, and MCP/IDE toolchains).

- **Zero cloud dependency, zero kernel TLS MITM, zero `%` token markup.**
- **Loopback-only (`127.0.0.1`)** reverse proxy using standard `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE` (`GOOGLE_GEMINI_BASE_URL`).
- **Exact `int64` nanodollar (`1 USD = 1e9`)** metering across OpenAI (Chat + Responses), Anthropic Messages, and Gemini GenerateContent/StreamGenerateContent.
- **Git-independent CoW snapshots** (macOS APFS `clonefile(2)`, Linux `FICLONE` reflink, or SHA-256 content-addressed store) protecting untracked and uncommitted files.
- **Mandatory secret redaction** across all JSONL session diagnostics and crash/MCP OAuth classification (`exit 133` / `SIGTRAP`, `Unrecognized client_id`).

> v0.2 implements `FR-01`–`FR-08` (`init`, `proxy`, `run`, `snapshot`, `spend`, `audit`, `history`, `diff`, `undo`, `gc`, `logs`, `doctor`, `canary`, `pricing`, `hooks`).

## Build & Test

Requires Go `1.23+` (verified on Go `1.26.5` `darwin/arm64`). Pure Go (`CGO_ENABLED=0`).

```bash
cd projects/agent-guardrails
CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/aguard ./cmd/aguard
ls -lh bin/aguard
go test -race -v ./...
```

## Quickstart & Acceptance Commands

```bash
# 1. Initialize local state in isolated AGUARD_HOME (or default ~/.agent-guardrails/)
export AGUARD_HOME=/tmp/aguard-demo
./bin/aguard init --with-ignore
./bin/aguard doctor

# 2. Wrap a command with a pre-run CoW snapshot + hard spend caps + loop detection
mkdir -p /tmp/aguard-repo && cd /tmp/aguard-repo
echo "scratch" > untracked.txt
echo "v1" > tracked.txt
/path/to/bin/aguard run --max-session-usd 5.00 --max-day-usd 25.00 -- \
  sh -c 'rm untracked.txt && echo bad > tracked.txt && echo extra > new.txt'

# 3. Inspect diff, preview undo, and roll back (automatically saves a pre-undo snapshot!)
/path/to/bin/aguard history
/path/to/bin/aguard diff
/path/to/bin/aguard undo --dry-run
/path/to/bin/aguard undo --yes
cat untracked.txt tracked.txt   # restored byte-for-byte; new.txt removed

# 4. Standalone loopback proxy for Cursor BYOK / VS Code / persistent IDE sessions
/path/to/bin/aguard proxy start --port 18080
/path/to/bin/aguard proxy status
# Export the printed OPENAI_BASE_URL / ANTHROPIC_BASE_URL / GEMINI_API_BASE vars
/path/to/bin/aguard proxy stop

# 5. Spend ledger, vendor markup audit, redacted diagnostics, and GC
/path/to/bin/aguard spend --today
/path/to/bin/aguard audit --input billing.csv --format markdown --subscription-usd 20
/path/to/bin/aguard logs --errors-only
/path/to/bin/aguard gc          # dry-run
/path/to/bin/aguard gc --apply  # prune expired snapshots, orphan CAS blobs, old logs

# 6. Regression canaries (FR-08) — isolated CoW fixtures, budget cap, JUnit CI & drift diff
/path/to/bin/aguard canary run -f examples/aguard-canary.yaml --format table
/path/to/bin/aguard canary run -f examples/aguard-canary.yaml --format junit > canary-results.xml
/path/to/bin/aguard canary list
/path/to/bin/aguard canary diff <run1-id> <run2-id> --format md

# 7. Local pricing table management & agent pre-turn hook snippets (M2/M3)
/path/to/bin/aguard pricing show --json
/path/to/bin/aguard pricing update --file ./pricing.yaml          # atomic write + pricing_versions audit
/path/to/bin/aguard pricing update --url https://example.com/pricing.yaml  # strictly opt-in HTTPS-only
/path/to/bin/aguard hooks print --tool claude-code                # also: codex, cursor, all
```

### Canary Suite & GitHub Actions Templates

- [`examples/aguard-canary.yaml`](examples/aguard-canary.yaml): sample suite covering `json_schema`, regex `must_contain`/`must_not_contain`, `max_cost_usd`, `max_calls`, `trials`/`pass_rate_min`, `fixture_dir` CoW cloning, `files_touched_allowlist`, and `command_exit_zero`.
- [`examples/canary-ci.yml`](examples/canary-ci.yml): nightly GitHub Actions workflow emitting and uploading JUnit XML results.
- Canary exit codes: `0` pass, `1` assertion failure or `canary diff` regression, `42` `budget_max_usd` cap hit.

## Key Security & Safety Invariants

| Invariant | Behavior |
| :--- | :--- |
| Loopback-only proxy | Refuses `0.0.0.0` / non-loopback hosts with exit code `2`. |
| Non-widening `.aguard.yaml` | Repo config may lower caps or add excludes, never raise caps above global `config.yaml` or weaken redaction/loop detection. |
| Atomic spend reservations | SQLite `WAL` + `BEGIN IMMEDIATE` `in_flight` rows prevent concurrent goroutine/process burst overspend. |
| Trip exit codes | Budget cap hit returns HTTP `429` (`X-Aguard-Reason`) + kills child process group (exit `42`); loop hit exits `43`. Pass `--no-kill-on-trip` for `429`-only soft halt. |
| Safe `/undo` | Pre-flight SHA-256 verification aborts before mutating the repo on corruption; creates a mandatory `pre-undo` snapshot; never follows symlinks outside repo root. |
| Privacy default | Zero prompt or completion text stored unless `--record-prompts` is explicitly set; zero telemetry. |
| File permissions | `$AGUARD_HOME` directories `0700`; `config.yaml`, `pricing.yaml`, `state.db`, and JSONL logs `0600`. |

## Known Limitation

Clients using proprietary bundled subscription endpoints that ignore `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, and `GEMINI_API_BASE` cannot be metered transparently without kernel TLS MITM (intentionally out of scope in v0.1). Run `aguard doctor` for detection notes and use `aguard audit --input <export.csv>` for receipt reconciliation.
