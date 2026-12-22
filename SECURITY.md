# Security Policy

## 1. Reporting a Vulnerability

Please report suspected security vulnerabilities privately via GitHub Security Advisories on [`qjx12388/agent-guardrails`](https://github.com/qjx12388/agent-guardrails/security/advisories/new) instead of opening a public issue.

Include:
- Affected `aguard` version, OS/arch, and Go version (if built from source).
- Minimal reproduction steps or proof-of-concept (do **not** include live API keys or proprietary source code).
- Impact assessment (e.g., secret redaction bypass, proxy DNS rebinding/SSRF, symlink escape, non-widening cap bypass, sync leak).

## 2. Response SLA

| Severity | Initial Acknowledgement | Remediation / Patched Release Target |
| :--- | :---: | :---: |
| **Critical** | `<= 24 hours` | `<= 72 hours` |
| **High** | `<= 48 hours` | `<= 7 days` |
| **Medium** | `<= 5 business days` | Next minor / scheduled patch release |
| **Low** | `<= 10 business days` | Best-effort next release |

## 3. Supported Versions

| Version | Security Fixes |
| :--- | :---: |
| `1.x` (current minor) | Yes (12-month LTS window) |
| `0.5.x` | Upgrade to `1.0.x` recommended |
| `< 0.5.0` | Unsupported |

## 4. Security Architecture & Guarantees

- **Loopback-only proxy:** Binds exclusively to `127.0.0.1`, `::1`, or `localhost` (exit `2` otherwise); validates incoming HTTP `Host` headers against loopback (`403 aguard_dns_rebinding_blocked`).
- **Bounded decompression & bodies:** Caps incoming request bodies and gzip response decompression at `32 MB`.
- **Zero default egress:** No prompt recording, no source-code upload, no silent CLI or extension telemetry; `aguard sync` is disabled by default and uses a strict client-side allowlist + `internal/redact` defense-in-depth gate.
- **Secret redaction:** Redacts auth headers, Bearer tokens, query secrets, JWTs, `sk-ant-*`, `sk-proj-*`, `sk-svcacct-*`, `sk-*`, `xai-*`, `AIza*`, `ghp_*`, `github_pat_*`, percent-encoded key prefixes, multiline JSON/YAML secret values, and secrets straddling the `64 KB` stderr ring-buffer wrap-around boundary.
- **Cryptographic separation:** Ed25519 signatures are strictly domain-separated between pricing feeds (`aguard-pricing-v1\n`) and policy bundles (`aguard-policy-v1\n`).
- **File permissions:** `$AGUARD_HOME` created `0700`; `config.yaml`, `pricing.yaml`, `state.db`, pre-migration backups, and session logs created `0600` (owner-only NTFS DACL on Windows).
- **Safe rollback:** Pre-flight SHA-256 verification, mandatory `pre-undo` safety snapshot, and symlink containment inside repo root.

## 5. Audit Status

See [`docs/security-audit-v1.0.md`](docs/security-audit-v1.0.md) for internal hardening, fuzzing results, and external third-party audit status. Independent third-party penetration testing sign-off is currently **pending external engagement**.
