# `agent-guardrails` (`aguard`)

Local-first **spend firewall** and **copy-on-write shadow-filesystem `/undo` safety wrapper** for AI coding agents (Claude Code, Codex CLI, Cursor BYOK, and MCP/IDE toolchains).

- **Zero cloud dependency, zero kernel TLS MITM, zero `%` token markup.**
- **Loopback-only (`127.0.0.1`)** reverse proxy using standard `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE` (`GOOGLE_GEMINI_BASE_URL`).
- **Exact `int64` nanodollar (`1 USD = 1e9`)** metering across OpenAI (Chat + Responses), Anthropic Messages, and Gemini GenerateContent/StreamGenerateContent.
- **Fast Git-independent CoW snapshots** (macOS APFS `clonefile(2)` clean-subtree cloning + parallel worker pool + 5-field stat-cache with `2s` racy-git safety margin + batched SQLite inserts, Linux `FICLONE` reflink, or SHA-256 content-addressed store).
- **One-command reversible agent onboarding** (`aguard setup claude-code|codex|cursor`) with `.aguard.bak` (`0600`) backups, `--dry-run`, and `--uninstall`.
- **Live redacted MCP diagnostics** (`aguard mcp probe --stdio|--url`, opt-in `aguard doctor --check-mcp`) and **Ed25519-verified remote `pricing.yaml` updates** (`aguard pricing update --verify-sig`).

> **v0.3.0-dev** implements `D1`–`D5` from [`plans/v0.3-plan.md`](plans/v0.3-plan.md) (`stat_cache` / SQLite schema `v3`, parallel CoW snapshots, `setup`, `mcp probe`, Ed25519 pricing verification, CI/release/Homebrew/checksum installer). Live 2-week dogfooding (`D6`) runs post-push — see [`docs/dogfood-v0.3-checklist.md`](docs/dogfood-v0.3-checklist.md).

## Install

### From Source (Go `1.23+`, pure Go `CGO_ENABLED=0`)

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
ls -lh bin/aguard
```

### Homebrew (after `v0.3.0` release tag)

```bash
brew install qjx12388/tap/aguard
```

### Checksum-Verified Shell Installer (POSIX `sh`, no `sudo`)

```bash
sh scripts/install.sh --version v0.3.0 --install-dir ~/.local/bin
```

`scripts/install.sh` verifies the tarball digest against `SHA256SUMS` before installing and aborts on mismatch.

## Test & Benchmark

```bash
go vet ./...
go test -race -count=1 ./...
go test -count=1 -v ./internal/proxy ./internal/snapshot -run 'TestProxySSEAddedLatencyNFR01|TestSnapshotAPFS10kNFR02'
```

## Quickstart & CLI Reference

```bash
# 1. Initialize local state in isolated AGUARD_HOME (or default ~/.agent-guardrails/)
export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
aguard version

# 2. One-command idempotent & reversible agent onboarding
aguard setup claude-code --scope user --dry-run
aguard setup claude-code --scope user        # writes ~/.claude/settings.json (.aguard.bak backup)
aguard setup codex --shell zsh               # fenced `# >>> aguard codex >>>` block
aguard setup cursor --port 18080 --with-task # prints BYOK URLs + optional .vscode/tasks.json task
# Remove only aguard-owned entries anytime:
aguard setup claude-code --uninstall

# 3. Wrap a command with a pre-run CoW snapshot + hard spend caps + loop detection
mkdir -p /tmp/aguard-repo && cd /tmp/aguard-repo
echo "scratch" > untracked.txt
echo "v1" > tracked.txt
aguard run --max-session-usd 5.00 --max-day-usd 25.00 -- \
  sh -c 'rm untracked.txt && echo bad > tracked.txt && echo extra > new.txt'

# 4. Snapshot tuning, diff, preview undo, and rollback (always re-verifies SHA-256!)
aguard snapshot --label pre-turn --workers 4
aguard snapshot --label full-rehash --no-stat-cache
aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes

# 5. Standalone loopback proxy for Cursor BYOK / VS Code / persistent IDE sessions
aguard proxy start --port 18080
aguard proxy status
aguard proxy stop

# 6. Live MCP stdio/HTTP diagnostic probe (strictly redacted, 10s hard timeout, 64 KB cap)
aguard mcp probe --stdio "npx -y @modelcontextprotocol/server-filesystem ." --json
aguard mcp probe --url https://mcp.example.com/rpc --header "Authorization: Bearer $TOKEN" --probe-oauth
aguard doctor --check-mcp   # opt-in only; probes `mcp_servers` from config.yaml / .aguard.yaml

# 7. Spend ledger, vendor markup audit, redacted diagnostics, GC
aguard spend --today
aguard audit --input billing.csv --format markdown --subscription-usd 20
aguard logs --errors-only
aguard gc --apply

# 8. Regression canaries (FR-08)
aguard canary run -f examples/aguard-canary.yaml --format table
aguard canary run -f examples/aguard-canary.yaml --format junit > canary-results.xml
aguard canary list
aguard canary diff <run1-id> <run2-id> --format md

# 9. Ed25519-verified pricing table updates (offline-first, domain-separated aguard-pricing-v1)
aguard pricing show --json
aguard pricing update --file ./pricing.yaml --verify-sig --sig-file ./pricing.yaml.sig
aguard pricing update --url https://github.com/qjx12388/agent-guardrails/releases/latest/download/pricing.yaml --verify-sig
# Custom air-gapped mirror key: --pubkey <key_id>:<base64-ed25519-pubkey>
# Release helper (never commit real private keys):
#   go run scripts/sign-pricing.go -keygen -key-id aguard-pricing-2026-01 -out-priv /secure/priv.key
#   go run scripts/sign-pricing.go -key /secure/priv.key -key-id aguard-pricing-2026-01 -in pricing.yaml -out pricing.yaml.sig

# 10. Read-only hook snippets (still available alongside `aguard setup`)
aguard hooks print --tool all
```

### Exit Codes
- `0` — success
- `1` — runtime / I/O / signature / probe / canary assertion or regression failure
- `2` — invalid arguments or insecure configuration (e.g. non-loopback host, non-HTTPS pricing URL)
- `42` — spend circuit breaker tripped
- `43` — runaway loop detector tripped

### Key Security & Safety Invariants

| Invariant | Behavior |
| :--- | :--- |
| Loopback-only proxy | Refuses `0.0.0.0` / non-loopback hosts with exit code `2`. |
| Non-widening `.aguard.yaml` | Repo config may lower caps or add excludes, never raise caps above global `config.yaml` or weaken redaction/loop detection. |
| Atomic spend reservations | SQLite `WAL` + `BEGIN IMMEDIATE` `in_flight` rows prevent concurrent burst overspend. |
| Safe stat-cache & `/undo` | Stat-cache requires exact 5-field `(dev, ino, size, mtime_ns, mode)` match + `2s` racy-git safety margin; `VerifyIntegrity` always re-hashes restored files before `undo` mutates the repo; mandatory `pre-undo` safety snapshot. |
| Signed pricing updates | Domain-separated Ed25519 (`crypto/ed25519`) verification + HTTPS-only + redirect refusal; aborts before modifying `$AGUARD_HOME/pricing.yaml`. |
| Redacted MCP probes | Hard `10s` timeout, process-group kill (`-pgid`), `64 KB` cap, all headers/URLs/stderr/errors passed through `internal/redact`. |
| Privacy default | Zero prompt recording unless `--record-prompts` is explicitly set; zero silent telemetry. |
| File permissions | `$AGUARD_HOME` directories `0700`; `config.yaml`, `pricing.yaml`, `state.db`, `.aguard.bak`, and JSONL logs `0600`. |

## Known Limitation

Clients using proprietary bundled subscription endpoints that ignore `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, and `GEMINI_API_BASE` cannot be metered transparently without kernel TLS MITM (intentionally out of scope). Run `aguard doctor` for detection notes and use `aguard audit --input <export.csv>` for receipt reconciliation.
