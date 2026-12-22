# `agent-guardrails` (`aguard`) — v0.3 Dogfooding Checklist

> **Status:** Ready for post-push live dogfooding. Live 2-week dogfooding across 10–25 engineers has **not yet started** and runs after `v0.3.0` release artifacts and Homebrew tap are published.

## Scope & Privacy Posture
- `aguard` collects **zero silent CLI telemetry**. All dogfood feedback below is voluntarily submitted by participating engineers (e.g., via GitHub issue template or shared notes).
- Never paste raw API keys, OAuth bearer tokens, or private repository source into feedback reports. Confirm diagnostic snippets show `[REDACTED]`.

## Target Cohort (Weeks 3–4 Post-Push)
- [ ] **10–25 engineers** running real day-to-day sessions across:
  - [ ] Claude Code (`aguard setup claude-code` + `aguard run -- claude`)
  - [ ] Codex CLI (`aguard setup codex` + `codex-safe`)
  - [ ] Cursor BYOK API-key mode (`aguard setup cursor --with-task` + `aguard proxy start`)
- [ ] Mix of macOS APFS (`arm64`/`amd64`) and Linux (`ext4`/`btrfs`/`xfs`) hosts.
- [ ] Confirm bundled subscription users (non-BYOK) receive the clear `proxy_calls=0` reminder and can reconcile CSV exports via `aguard audit`.

## Per-Participant Voluntary Check-In
- OS / Arch / Filesystem / `aguard version`:
- Install method (`brew` / `scripts/install.sh` / source build):
- Tool(s) tested (Claude Code / Codex CLI / Cursor BYOK):
- Time-to-first-`/undo` (target `< 2 min`):
- Median real-repo snapshot latency reported by `aguard snapshot` (target `< 300 ms` on APFS):
- Did `aguard setup` preserve existing `~/.claude/settings.json` / shell rc / `.vscode/tasks.json` cleanly? (`yes`/`no`, note `.aguard.bak` rollback check):
- Any false-positive runaway loop trips during normal refactors? (count / total sessions; target `< 10%`):
- Any unknown model fallback warnings needing `pricing.yaml` updates?
- Any `aguard mcp probe` findings (exit `133`/`SIGTRAP`, `Unrecognized client_id`, `WWW-Authenticate`) and confirmation of `0` leaked secrets:
- Any data-loss or failed `/undo` incidents? (**must be `0`**):

## v0.3 Exit Gate (Transfers to v0.5 Entry State)
- [ ] `v0.3.0` tag published via GoReleaser (`darwin`/`linux`, `arm64`/`amd64`, all `< 25 MB`, `SHA256SUMS`, SBOM, provenance attestation) and Homebrew tap formula updated.
- [ ] `TestSnapshotAPFS10kNFR02` warm p95 `< 300 ms` on APFS and `TestProxySSEAddedLatencyNFR01` p99 `< 5 ms` (`HeapAlloc < 40 MB`).
- [ ] SQLite `v2 -> v3` migration verified and full `go test -race -count=1 ./...` green.
- [ ] 2-week live dogfooding complete: `>= 10` engineers, `0` data-loss incidents, median real-repo snapshot `< 300 ms`, `0` leaked secrets in reported logs.
- [ ] Replace/archive this checklist with `docs/dogfood-v0.3-report.md` summarizing real measured cohort data before tagging `v0.3.0` GA.
