# Support & Release Lifecycle Policy (`agent-guardrails` / `aguard`)

## 1. Semantic Versioning & Contract Stability

Starting with **`v1.0.0`**, `aguard` follows strict **Semantic Versioning 2.0.0**:
- **Patch (`1.0.x`):** Bug fixes, security patches, pricing table refreshes, and performance improvements. Zero contract changes.
- **Minor (`1.x.0`):** Strictly additive features, new optional flags, new JSON fields, and forward-compatible SQLite schema migrations (`vN -> vN+1` with automatic `0600` pre-migration backup).
- **Major (`2.0.0`):** Reserved for breaking CLI, exit-code, JSON schema, or HTTP error-envelope changes.

The frozen contract is specified normatively in [`docs/CONTRACT.md`](docs/CONTRACT.md) and verified in CI by `cmd/aguard/contract_test.go` against Draft 2020-12 schemas in [`schemas/`](schemas/).

## 2. LTS & Security Patch Window

- The current `v1.x` minor line receives **12 months** of security backports and critical bug fixes.
- Minor releases ship on an as-needed / quarterly cadence (e.g., new provider routes or pricing schemas).
- Deprecated CLI flags or JSON fields emit a `stderr` warning for a minimum of **2 minor releases / 6 months** before removal.

## 3. Platform & Runtime Support Matrix

| Platform / Arch | Tier | Snapshot Backend | Support Status |
| :--- | :---: | :--- | :--- |
| `darwin/arm64` | **Tier 1 (GA)** | APFS `clonefile(2)` / `cas` | 12-month security LTS |
| `darwin/amd64` | **Tier 1 (GA)** | APFS `clonefile(2)` / `cas` | 12-month security LTS |
| `linux/arm64` | **Tier 1 (GA)** | `FICLONE` reflink / `cas` | 12-month security LTS (`CGO_ENABLED=0`) |
| `linux/amd64` | **Tier 1 (GA)** | `FICLONE` reflink / `cas` | 12-month security LTS (`CGO_ENABLED=0`) |
| `windows/amd64` | **Tier 2 (Experimental / Alpha)** | `cas` (default) / experimental `refs_clone` | Best-effort; see [`docs/rfc-windows-ntfs.md`](docs/rfc-windows-ntfs.md) |

- **Go toolchain matrix:** Current Go minor release (`N`) and previous minor release (`N-1`).

## 4. Pricing Feed & Key Continuity

- Signed `pricing.yaml` updates are published statically over HTTPS with detached Ed25519 signatures (`aguard-pricing-v1\n`).
- Older `aguard v1.x` binaries can always update offline using `aguard pricing update --file <path> [--verify-sig --pubkey <key_id:base64>]`.
- Ed25519 key rotation uses a minimum **90-day dual-key overlap window** (see [`docs/key-rotation.md`](docs/key-rotation.md)).

## 5. Permanent Offline Guarantee & Hosted Service Sunset

- The OSS `aguard` local CLI requires **zero login**, **zero telemetry**, and **zero cloud connectivity** permanently.
- If any optional hosted Track A service is ever sunset, users receive **>= 90 days** notice and full exportable JSON/CSV metadata dumps, with zero impact on the standalone `aguard v1.x` CLI, local `state.db`, snapshots, `/undo`, spend caps, or receipt audits.
