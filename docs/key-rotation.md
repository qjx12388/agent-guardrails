# Ed25519 Signing Key Rotation & Recovery Policy

Applies to both domain-separated signing contexts implemented in `internal/signing/`:
- **Pricing feeds:** `"aguard-pricing-v1\n"` (`aguard pricing update --verify-sig`)
- **Policy bundles:** `"aguard-policy-v1\n"` (`aguard policy verify|apply --verify-sig`, `aguard sync --pull-bundle`)

Cross-domain replay is rejected cryptographically because the domain prefix is prepended before Ed25519 signing and verification.

---

## 1. Storage & Hygiene Rules

- Private Ed25519 signing keys are **never** committed to this repository, CI logs, container images, or developer workstations.
- Production signing keys are held offline by release operators; signatures are produced out-of-repo (e.g., via `scripts/sign-pricing.go`).
- Every key carries a unique versioned `key_id` (e.g., `aguard-pricing-2026-01`, `aguard-pricing-2026-02`).

---

## 2. Planned Rotation (`>= 90 Day` Dual-Key Overlap)

1. **Generate & Stage Next Key (`T = 0`):**
   - Generate a fresh Ed25519 keypair offline.
   - Add `<new_key_id>: <base64-pubkey>` to `DefaultPublicKeysBase64` in `internal/pricing/pubkeys.go` **alongside** the current active key.
   - Ship a minor/patch release containing **both** keys.
2. **Dual-Key Overlap Window (`T = 0` to `T >= +90 days`):**
   - Continue serving feeds verifiable by the previous release for at least **90 days** after announcing the rotation.
   - Switch signing of new pricing feeds / policy bundles to `<new_key_id>` once the overlap release is broadly available.
   - Publish release notes and changelog entry listing both active `key_id`s, their SHA-256 fingerprints, and the scheduled retirement date.
3. **Retire Old Key (`T >= +90 days`):**
   - Remove `<old_key_id>` from `DefaultPublicKeysBase64` in a subsequent release.
   - Any client pinned on an older release still has an offline fallback (§4).

---

## 3. Emergency Key Revocation

If a signing key is suspected compromised:
1. Immediately generate a replacement keypair offline and rotate signing operations to `<emergency_key_id>`.
2. Release an expedited patch (`<= 72h` Critical SLA per `SECURITY.md`) removing the compromised `key_id` and adding `<emergency_key_id>`.
3. Publish a security advisory on GitHub Security Advisories detailing the revoked `key_id`, effective timestamp, replacement fingerprint, and any re-signed artifact checksums (`SHA256SUMS`).
4. Note: `aguard` verifies **signatures on updates only**; a compromised feed key can never widen a user's local cap ceilings, disable `loop_detect`, or enable `record_prompts` / `sync.enabled` (non-widening invariants remain enforced client-side).

---

## 4. Air-Gapped & Offline `--file` Fallback

When a machine has no HTTPS access or operates against an internal enterprise signing key:

```bash
# Pricing feed update offline with explicit public key override:
aguard pricing update \
  --file ./pricing.yaml \
  --verify-sig \
  --sig-file ./pricing.yaml.sig \
  --pubkey "org-pricing-2026-01:<base64-ed25519-pubkey>"

# Policy bundle verification & non-widening apply offline:
aguard policy verify \
  -f ./.aguard-bundle.yaml \
  --sig-file ./.aguard-bundle.yaml.sig \
  --pubkey "org-policy-2026-01:<base64-ed25519-pubkey>"

aguard policy apply \
  -f ./.aguard-bundle.yaml \
  --scope repo \
  --verify-sig \
  --sig-file ./.aguard-bundle.yaml.sig \
  --pubkey "org-policy-2026-01:<base64-ed25519-pubkey>"
```

All `aguard` core runtime features (`run`, `snapshot`, `diff`, `undo`, `spend`, `audit`, `db`, `doctor`) remain 100% functional offline even without fetching any signed feed.
