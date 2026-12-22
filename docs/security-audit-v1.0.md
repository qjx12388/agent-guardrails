# Security Audit & Hardening Report — `aguard v1.0.0`

**Date:** 2026-12-22  
**Target Version:** `v1.0.0`  
**External Third-Party Audit Status:** **PENDING EXTERNAL ENGAGEMENT**  

> **Honesty & Disclosure Notice:** This document summarizes internal security hardening, static checks, unit/integration verification, and native Go fuzzing conducted for `v1.0.0`. **Independent third-party penetration testing and external auditor sign-off have NOT yet been performed and are explicitly pending external engagement.** No external audit certification, SOC 2, or ISO 27001 claim is made.

---

## 1. Audit Scope & Hardening Summary

| Domain | Controls Implemented in `v1.0.0` | Automated Verification | External Audit Status |
| :--- | :--- | :--- | :--- |
| **Loopback Proxy (`internal/proxy`)** | Strict loopback bind (`127.0.0.1` / `::1` / `localhost`, exit `2`); loopback `Host` header validation (`403 aguard_dns_rebinding_blocked`); `32 MB` cap on request body and gzip response decompression via `io.LimitReader`; zero root CA / kernel TLS MITM | `internal/proxy/proxy_test.go`, `internal/proxy/fuzz_test.go`, `cmd/aguard/contract_test.go` | Pending external pen-test |
| **Secret Redaction & Ring Buffer (`internal/redact`, `internal/diagnostics`)** | Redacts auth headers, Bearer tokens, query secrets, JWTs, `sk-ant-*`, `sk-proj-*`, `sk-svcacct-*`, `sk-*`, `xai-*`, `AIza*`, `ghp_*`, `github_pat_*`, percent-encoded key prefixes (up to 2 decode passes), multiline JSON/YAML secret values; `64 KB` stderr ring buffer redacts combined window before head trimming and full buffer before `Tail()` slicing, plus tracks continuation tokens across chunk boundaries | `internal/redact/redact_test.go`, `internal/redact/fuzz_test.go`, `internal/diagnostics/fuzz_test.go` | Pending external pen-test |
| **Filesystem, CoW & Rollback (`internal/snapshot`, `internal/diffundo`, `internal/ignore`)** | `..` traversal rejection, symlink containment inside repo root, pre-flight SHA-256 verification, mandatory `pre-undo` safety snapshot, root/`$HOME` guard, fuzzing of glob/double-star matcher | `internal/diffundo/diffundo_test.go`, `internal/ignore/fuzz_test.go` | Pending external pen-test |
| **SQLite Migrations (`internal/store`)** | Read-only downgrade refusal (`dbVersion > maxVersion` before mutating pragmas/WAL), atomic `VACUUM INTO` `0600` pre-migration backup (retains newest 3; skips `.bak-v0` on brand-new DB), immutable SHA-256 checksums in `schema_migrations.checksum` (`v5`), `PRAGMA integrity_check` + `foreign_key_check` | `internal/store/migrate_test.go` (golden `v1..v4` fixtures + `v99` downgrade refusal) | Pending external review |
| **Policy, Signing & Supply Chain (`internal/config`, `internal/policy`, `internal/pricing`, `internal/signing`)** | Non-widening cap clamping in `.aguard.yaml` and pulled policy bundles; `KnownFields(true)` strict YAML allowlist rejecting secrets & weakening keys; domain-separated Ed25519 (`aguard-pricing-v1\n` vs `aguard-policy-v1\n`); HTTPS-only remote fetches (loopback HTTP allowed for local testing); pure-Go `CGO_ENABLED=0` static binaries | `internal/config/config_test.go`, `internal/policy/policy_test.go`, `internal/signing/signing_test.go` | Pending external review + SBOM/SLSA release sign-off |
| **Track A Metadata-Only Sync & Team Server (`internal/sync`, `services/team-dashboard`)** | Opt-in only (`sync.enabled: false` default); local `.aguard.yaml` cannot enable sync or override endpoints; strict allowlist outbound structs (`additionalProperties: false`); `internal/redact` defense-in-depth gate before wire write; server uses `DisallowUnknownFields()` (`HTTP 400`), bearer auth (`HTTP 401`), constant-time token hash compare, cross-org isolation (`HTTP 403`), admin-only audit log RBAC (`HTTP 403`), zero external CDNs, flat billing (`token_markup_pct: 0`) | `internal/sync/sync_test.go`, `services/team-dashboard/server_test.go` | Pending external pen-test |

---

## 2. Internal Fuzzing Campaign

Recorded local 3-second native Go fuzz runs (2026-12-22, `darwin/arm64`, 12 workers):

| Package | Target | Executions (`-fuzztime=3s`) | Result |
| :--- | :--- | ---: | :---: |
| `internal/redact` | `FuzzRedactText` | `78,507` | PASS |
| `internal/redact` | `FuzzRedactSplitBoundary` | `134,518` | PASS *(after fixing finding below)* |
| `internal/diagnostics` | `FuzzRingBufferSplit` | `159,983` | PASS |
| `internal/proxy` | `FuzzProxyRouteHostAndParsers` | `113,135` | PASS |
| `internal/ignore` | `FuzzIgnoreMatchAndTraversal` | `1,774,441` | PASS |

**Internal Finding Remediated:** `FuzzRedactSplitBoundary` discovered that leading `\b` word-boundary anchors on `sk-ant-*`, `sk-proj-*`, `sk-svcacct-*`, `xai-*`, `AIza*`, `ghp_*`, `github_pat_*`, and `eyJ*` allowed secrets prefixed directly by an alphanumeric byte (e.g., `0sk-ant-api03-...`) to bypass redaction. Fixed in `internal/redact/redact.go` by removing leading `\b` on distinctive vendor key prefixes (while preserving `\b` on generic `sk-` to avoid benign false positives like `task-...`), and covered by unit test regression in `internal/redact/fuzz_test.go`.

*Note: `>= 10M` extended executions per target and `govulncheck ./...` remain required prior to external GA sign-off.*

---

## 3. Open Items Before External GA Sign-Off

1. Engage independent third-party security firm for full source + dynamic pen-test covering all 6 domains above.
2. Run extended `go test -fuzz` campaign (`>= 10M` executions per target) and `govulncheck ./...` in release CI.
3. Attach CycloneDX SBOM, SLSA L3 provenance, `SHA256SUMS`, and signed/notarized Tier 1 release binaries (macOS Gatekeeper notarization; Windows Authenticode when graduating from experimental Tier 2).
4. Remediate any Critical/High external findings and publish post-audit addendum updating the status at the top of this document.
