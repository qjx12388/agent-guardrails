# `agent-guardrails` (`aguard`)

> **Languages:** **English** · [简体中文](./README.zh-CN.md) · [日本語](./README.ja.md) · [한국어](./README.ko.md) · [Español](./README.es.md)

Local-first **spend firewall** and **copy-on-write shadow-filesystem `/undo` safety wrapper** for AI coding agents (Claude Code, Codex CLI, Cursor BYOK, and MCP/IDE toolchains).

- **Zero cloud dependency, zero kernel TLS MITM, zero `%` token markup.**
- **Loopback-only (`127.0.0.1`)** reverse proxy using standard `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE` (`GOOGLE_GEMINI_BASE_URL`).
- **Exact `int64` nanodollar (`1 USD = 1e9`)** metering across OpenAI (Chat + Responses), Anthropic Messages, and Gemini GenerateContent/StreamGenerateContent.
- **Fast Git-independent CoW snapshots** (macOS APFS `clonefile(2)` clean-subtree cloning + parallel worker pool + 5-field stat-cache with `2s` racy-git safety margin + batched SQLite inserts, Linux `FICLONE` reflink, or SHA-256 content-addressed store).
- **Opt-in budget-aware model fallback routing** (`routing.enabled: false` default; same-provider tier downgrade at e.g. `80%` cap with `X-Aguard-Routed-*` headers while keeping `100%` HTTP `429` / exit `42` hard stop intact).
- **Shareable non-secret org/repo policy bundles** (`aguard policy export|verify|apply|show`, strict `KnownFields(true)` allowlist, domain-separated Ed25519 `"aguard-policy-v1\n"` signatures, non-widening cap clamping).
- **Read-only VS Code / Cursor status-bar extension** (`editors/vscode-aguard/`: pure-WASM `sql.js` + CLI fallback, zero writes, zero network calls, safety-first `--dry-run` before `--yes` `/undo`).
- **Windows `windows/amd64` Alpha** (CAS default + experimental `--cow-backend=refs_clone`, Windows Job Object kill, owner-only NTFS DACLs, PowerShell `codex-safe` setup — see [`docs/rfc-windows-ntfs.md`](docs/rfc-windows-ntfs.md)).

> **v1.0.0** implements the frozen v1.x contract ([`docs/CONTRACT.md`](docs/CONTRACT.md), Draft 2020-12 [`schemas/`](schemas/)), forward-compatible checksummed SQLite migrations `v1..v5` (`aguard db status|verify|backup`), loopback DNS-rebinding & split-boundary secret-redaction hardening ([`docs/security-audit-v1.0.md`](docs/security-audit-v1.0.md) — external pen-test pending engagement), lifecycle/security policies ([`SUPPORT.md`](SUPPORT.md), [`SECURITY.md`](SECURITY.md), [`CHANGELOG.md`](CHANGELOG.md), [`docs/key-rotation.md`](docs/key-rotation.md)), and opt-in Track A Team Governance (`aguard sync` + flat-fee zero-markup `services/team-dashboard/`). See [`docs/adr-001-v0.5-validation-gate.md`](docs/adr-001-v0.5-validation-gate.md) for authorization and pending Day-30 public launch telemetry status.

## Purpose

AI coding agents can burn through API budgets in runaway loops or overwrite and delete untracked files before you ever run `git commit`. **`agent-guardrails` (`aguard`)** sits locally between your agent and the filesystem/API to enforce **hard nanodollar spend caps**, **instant CoW rollback beyond Git**, **receipt/canary auditing**, and **privacy-preserving team governance**—without uploading prompts, source code, or API keys to any intermediary.

## Use Cases

1. **Stop runaway API spend & infinite loops:** Wrap Claude Code, Codex CLI, or OpenAI/Anthropic/Gemini scripts with hard per-prompt, per-session, and daily caps (`exit 42`) plus repeat-call/RPM runaway loop protection (`exit 43`).
2. **Recover untracked & uncommitted files (`/undo`):** Snapshot your workspace via APFS `clonefile(2)` / Linux `FICLONE` / CAS before every agent turn, diff exact changes, and roll back modified, deleted, or newly created untracked files safely.
3. **Audit opaque billing exports:** Reconcile vendor CSV/JSON receipts against direct-API nanodollar baselines (`aguard audit`) to spot unexpected markups or outlier sessions.
4. **Catch silent model drift & broken MCP servers:** Run deterministic regression suites (`aguard canary run`) across pinned models and diagnose failing stdio/HTTP MCP servers (`aguard mcp probe`) with strict secret redaction.
5. **Govern engineering teams without `%` token markup:** Distribute Ed25519-signed non-secret `.aguard-bundle.yaml` policies (personal tighter caps always win) and optionally sync metadata-only spend & canary alerts (`aguard sync`) to a flat-fee Team Governance Dashboard.

## Screenshots

| Local CLI workflow: snapshot, diff, dry-run `/undo`, DB status & metadata-only sync | Opt-in Team Governance Dashboard (flat fee, `0%` token markup, `0` prompt storage) |
| :---: | :---: |
| ![aguard CLI workflow showing snapshot, diff, dry-run undo, db status, and metadata-only sync](docs/screenshots/cli-workflow.png) | ![aguard Team Governance Dashboard showing spend summary, per-member breakdown, and canary regression alerts](docs/screenshots/team-dashboard.png) |

## Examples

### 1. Build & Initialize (Isolated Home)
```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
export PATH="$PWD/bin:$PATH"

export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
```

### 2. Wrap an Agent with Spend Caps & Recover Untracked Files
```bash
aguard run --max-prompt-usd 1.00 --max-session-usd 5.00 --max-day-usd 25.00 -- claude

# Inspect changes and roll back safely (creates a pre-undo safety snapshot first)
aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes
```

### 3. One-Command Reversible Setup & Audits
```bash
aguard setup claude-code --scope user --dry-run   # previews redacted config diff
aguard setup claude-code --scope user             # backs up to .aguard.bak
aguard setup codex --shell zsh                    # or bash | powershell
aguard setup cursor --port 18080 --with-task

aguard spend --today
aguard audit --input billing.csv --format markdown --subscription-usd 20
aguard mcp probe --stdio "npx -y @modelcontextprotocol/server-filesystem ." --json
aguard canary run -f examples/aguard-canary.yaml --format table
```

### 4. Policy Bundles, DB Verification & Opt-In Team Governance
```bash
aguard policy export -o .aguard-bundle.yaml --include-routing
aguard policy verify -f .aguard-bundle.yaml --sig-file .aguard-bundle.yaml.sig --pubkey <key_id:b64>
aguard policy apply -f .aguard-bundle.yaml --scope repo --verify-sig
aguard policy show --json

aguard db status --json
aguard db verify --json
aguard db backup
aguard gc --apply

# Inspect exact metadata-only JSON before sending anything
aguard sync --dry-run --org acme --member dev-alice

# Optional local Team Governance Dashboard (zero external CDNs, zero prompt storage)
go build -o bin/aguard-team-server ./services/team-dashboard/cmd/aguard-team-server
AGUARD_TEAM_TOKEN="demo-token" ./bin/aguard-team-server --addr 127.0.0.1:18400 --org acme
AGUARD_TEAM_TOKEN="demo-token" aguard sync --endpoint http://127.0.0.1:18400/v1/sync --org acme --member dev-alice --token-env AGUARD_TEAM_TOKEN --json
```

### 5. Standalone Loopback Proxy & Pricing Updates
```bash
aguard proxy start --port 18080
aguard proxy status --json
aguard proxy stop

aguard pricing update --file ./pricing.yaml --verify-sig --sig-file ./pricing.yaml.sig
```

## Platform Support Matrix

| Target | Status | Snapshot Backend | Notes |
| :--- | :---: | :--- | :--- |
| `darwin/arm64`, `darwin/amd64` | **GA** | APFS `clonefile(2)` (default) / `cas` | `< 300 ms` warm p95 on 10k files |
| `linux/arm64`, `linux/amd64` | **GA** | `FICLONE` reflink (btrfs/XFS) / `cas` | Pure-Go static `CGO_ENABLED=0` |
| `windows/amd64` | **Alpha** | `cas` (default) / experimental `refs_clone` | Owner-only NTFS DACLs + Job Object kill; NTFS cold/warm benchmarks pending `windows-latest` CI ([RFC](docs/rfc-windows-ntfs.md)) |

## Install

### From Source (Go `1.23+`, pure Go `CGO_ENABLED=0`)

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
ls -lh bin/aguard
```

### Homebrew (`v0.3.0+`)

```bash
brew install qjx12388/tap/aguard
```

### Checksum-Verified Shell Installer (POSIX `sh`, no `sudo`)

```bash
sh scripts/install.sh --version v0.3.0 --install-dir ~/.local/bin
```

### VS Code / Cursor Status-Bar Extension (`editors/vscode-aguard/`)

```bash
cd editors/vscode-aguard
npm install && npm run typecheck && npm run build && npm test
```

## Test & Benchmark

```bash
go vet ./...
go test -race -count=1 ./...
go test -count=1 -v ./internal/proxy ./internal/snapshot -run 'TestProxySSEAddedLatencyNFR01|TestSnapshotAPFS10kNFR02'
```

## Exit Codes

- `0` — success
- `1` — runtime / I/O / signature / probe / canary assertion or regression failure
- `2` — invalid arguments or insecure configuration (e.g. non-loopback host, cross-provider routing, bundle secret/schema violation, non-HTTPS pricing URL)
- `42` — spend circuit breaker tripped
- `43` — runaway loop detector tripped

## Key Security & Safety Invariants

| Invariant | Behavior |
| :--- | :--- |
| Loopback-only proxy | Refuses `0.0.0.0` / non-loopback hosts with exit code `2` and blocks DNS-rebinding `Host` headers (`403`). |
| Same-provider routing only | Rejects cross-provider fallback rules (`exit 2`); preserves hard HTTP `429` / exit `42` stop at `100%` cap. |
| Strict policy bundles | `KnownFields(true)` rejects unknown fields, `sk-*` secrets, `record_prompts: true`, `loop_detect: false`, `redact_args: false`, and host overrides; clamps caps non-widening on `--scope repo`. |
| Zero-network IDE extension | Pure-WASM `sql.js` read-only buffer + CLI WAL fallback (`0` writes to `state.db`, `0` outbound network calls, `--dry-run` preview before `--yes`). |
| Domain-separated Ed25519 | Shared `internal/signing/` engine separates `"aguard-pricing-v1\n"` and `"aguard-policy-v1\n"` signatures. |
| Privacy default | Zero prompt recording unless `--record-prompts` is explicitly set; zero silent telemetry; secrets redacted in `setup --dry-run` previews. |
| File permissions | POSIX `0700`/`0600`; Windows protected owner-only NTFS DACL. |

## Known Limitation

Clients using proprietary bundled subscription endpoints that ignore `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, and `GEMINI_API_BASE` cannot be metered transparently without kernel TLS MITM (intentionally out of scope). Run `aguard doctor` for detection notes and use `aguard audit --input <export.csv>` for receipt reconciliation.
