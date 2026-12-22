# `aguard` v1.x Frozen Contract Specification

**Contract Status:** Frozen as of `v1.0.0` (Schema Version `"1"`)  
**Compatibility Guarantee:** Additive-only evolution within `v1.x`. Breaking removals, renames, or type changes require `v2.0.0`.  
**Deprecation Policy:** Any deprecated CLI flag or JSON field remains functional with a `stderr` warning for at least **2 minor releases** and **6 months** prior to removal.

---

## 1. Non-Negotiable Core Invariants (Frozen Through `v1.x`)

1. **Zero `%` token markup** — `aguard` and optional Track A Team Governance services never resell tokens or charge a percentage of proxied API spend.
2. **Zero default prompt, source-code, or secret egress** — metadata/tokens/cost/redacted diagnostics only; `--record-prompts` is strictly opt-in; zero silent CLI or IDE-extension telemetry.
3. **Loopback-only proxy** — binds strictly to `127.0.0.1`, `::1`, or `localhost` (exit `2` on non-loopback bind; HTTP `403` on non-loopback `Host` header DNS rebinding). Zero forced kernel TLS MITM or root CA install.
4. **Non-widening cap clamping** — repo-local `.aguard.yaml` and pulled policy bundles may tighten limits, never raise global ceilings, disable `loop_detect`/`redact_args`, or enable `record_prompts`/`sync.enabled`.
5. **Exact `int64` nanodollar math** — `1 USD = 1_000_000_000` nanodollars; zero IEEE-754 float drift in cost calculations.
6. **Fail-safe `/undo`** — pre-flight SHA-256 verification, mandatory `pre-undo` safety snapshot, and symlink/traversal containment inside repo root.
7. **Permanent offline local CLI** — zero forced login, zero cloud lock-in, permanent read/restore/spend access regardless of optional hosted services.

---

## 2. Frozen Subcommands

No subcommand below may be removed or change core semantics within `v1.x`:

| Subcommand | Description | JSON Output Schema |
| :--- | :--- | :--- |
| `aguard init [--with-ignore]` | Initialize `$AGUARD_HOME` (`0700`/`0600`), default `config.yaml`, `pricing.yaml`, and `state.db` | — |
| `aguard setup <claude-code\|codex\|cursor> [flags]` | Idempotent, reversible agent onboarding with `.aguard.bak` backup | `schema_version: "1"` |
| `aguard proxy <start\|stop\|status> [flags]` | Loopback reverse metering proxy daemon | `status --json`: `schema_version: "1"` |
| `aguard run [flags] -- <cmd> [args...]` | Pre-run CoW snapshot + spend firewall + loop detector + redacted stderr diagnostics | — |
| `aguard snapshot [flags]` | Create Git-independent CoW or CAS workspace snapshot | `schema_version: "1"` |
| `aguard spend [--today \| --session <id> \| --since <dur>] [--json]` | Exact nanodollar spend summary & breaker events | [`schemas/spend.json`](../schemas/spend.json) |
| `aguard audit --input <csv\|json\|session:id\|ledger> [flags]` | Reconcile billed usage against direct-API nanodollar baseline | [`schemas/audit.json`](../schemas/audit.json) |
| `aguard history [--limit N] [--all] [--repo <path>] [--json]` | List recorded snapshots | [`schemas/history.json`](../schemas/history.json) |
| `aguard diff [snapshot-id] [--path <glob>] [--stat] [--max-lines N] [--json]` | Diff working tree vs. snapshot | [`schemas/diff.json`](../schemas/diff.json) |
| `aguard undo [snapshot-id] [--dry-run] [--path <glob>] [--yes] [--repo <path>] [--json]` | Fail-safe rollback with mandatory `pre-undo` snapshot | `schema_version: "1"` |
| `aguard gc [--apply] [--json]` | Prune expired snapshots, orphan CAS blobs, and old logs (retaining newest DB backup) | [`schemas/gc.json`](../schemas/gc.json) |
| `aguard logs [--session <id>] [--errors-only] [--component <c>] [--tail N] [--json]` | Stream redacted JSONL diagnostics | [`schemas/diagnostics_jsonl.json`](../schemas/diagnostics_jsonl.json) |
| `aguard doctor [--check-mcp] [--json]` | Verify loopback config, perms, CoW backend, SQLite WAL, pricing table, optional MCP probes | [`schemas/doctor.json`](../schemas/doctor.json) |
| `aguard canary <run\|diff\|list> [flags]` | Pinned-model instruction-following drift runner, diff, and history | `schema_version: "1"` |
| `aguard pricing <show\|update> [flags]` | Inspect pricing table or apply offline/HTTPS Ed25519-verified updates | `show --json`: `schema_version: "1"` |
| `aguard hooks print [--tool claude-code\|codex\|cursor\|all]` | Print pre-turn hook snippets | — |
| `aguard mcp probe (--stdio <cmd> \| --url <url>) [flags]` | Bounded, redacted MCP initialize probe | `schema_version: "1"` |
| `aguard policy <export\|verify\|apply\|show> [flags]` | Non-secret policy bundles with domain-separated Ed25519 (`aguard-policy-v1\n`) | `schema_version: "1"` |
| `aguard db <status\|verify\|backup> [flags]` | SQLite migration status, integrity/FK/checksum verification, and atomic `0600` backup | [`schemas/db_status.json`](../schemas/db_status.json) |
| `aguard sync [flags]` | Opt-in metadata-only sync (`--dry-run`), pull-only signed bundle, metadata-only canary webhook | [`schemas/sync_payload.json`](../schemas/sync_payload.json) |
| `aguard version` / `aguard help` | Print semantic version / CLI usage | — |

---

## 3. Frozen Exit Codes

| Code | Meaning |
| :---: | :--- |
| `0` | Success (or wrapped child exited `0` with no breaker trip) |
| `1` | Runtime error, I/O failure, DB downgrade refusal, Ed25519 signature failure, probe failure, canary assertion failure, or `canary diff` regression |
| `2` | Invalid CLI arguments, unknown subcommand, invalid/secret-bearing policy bundle, insecure config (e.g., non-loopback bind, cross-provider routing, non-HTTPS remote URL), or disabled `sync` invoked without `--dry-run` / opt-in |
| `42` | Spend circuit-breaker trip (`budget_prompt_exceeded`, `budget_session_exceeded`, `budget_day_exceeded`) |
| `43` | Runaway loop detector trip (`loop_detected`) |
| `<child>` | Exact pass-through exit code when wrapped child fails and no breaker tripped |

---

## 4. JSON Output Contract

Every structured `--json` / `--format json` response includes `"schema_version": "1"`:
- Checked-in Draft 2020-12 JSON Schemas live under [`schemas/`](../schemas/).
- Additive fields may be introduced in `v1.x` minor releases; consumers must ignore unknown fields unless consuming strict outbound sync payloads ([`schemas/sync_payload.json`](../schemas/sync_payload.json), which sets `"additionalProperties": false`).
- Note: `doctor --json` carries top-level `"schema_version": "1"` (JSON contract version), while `checks.sqlite.schema_version` carries the integer SQLite migration version (e.g. `5`).

---

## 5. Frozen Proxy HTTP Error Envelopes & Headers

### 5.1 Budget / Loop / Unknown-Model Blocking (`HTTP 429` / `400`)

**OpenAI & Anthropic envelope** (validated by [`schemas/proxy_429.json`](../schemas/proxy_429.json)):
```json
{
  "error": {
    "type": "aguard_budget_exceeded",
    "code": "budget_session_exceeded",
    "message": "..."
  }
}
```
(`error.type` is `aguard_budget_exceeded`, `aguard_loop_detected`, or `aguard_unknown_model`.)

**Gemini envelope**:
```json
{
  "error": {
    "code": 429,
    "status": "RESOURCE_EXHAUSTED",
    "message": "..."
  }
}
```
(`status` is `RESOURCE_EXHAUSTED` for HTTP `429` or `INVALID_ARGUMENT` for HTTP `400`.)

### 5.2 DNS Rebinding Guard (`HTTP 403`)

Any request whose `Host` header is non-empty and not loopback (`localhost`, `127.0.0.1`, `::1` with optional `:port`) is rejected before route dispatch:
```json
{
  "error": {
    "type": "aguard_dns_rebinding_blocked",
    "message": "forbidden Host header: loopback proxy accepts only localhost, 127.0.0.1, or ::1"
  }
}
```

### 5.3 Response Headers

| Header | Presence | Description |
| :--- | :--- | :--- |
| `Retry-After` | HTTP `429` | `"3600"` |
| `X-Aguard-Reason` | Blocked responses | e.g. `budget_prompt_exceeded`, `budget_session_exceeded`, `budget_day_exceeded`, `loop_detected`, `unknown_model` |
| `X-Aguard-Session-Id` | Blocked responses | Active `aguard` session ID |
| `X-Aguard-Routed-From` | Model-fallback routed calls | Original requested model ID |
| `X-Aguard-Routed-To` | Model-fallback routed calls | Effective same-provider downgraded model ID |
| `X-Aguard-Routed-Reason` | Model-fallback routed calls | Rule reason (e.g. `budget_ratio_80pct`) |

---

## 6. JSONL Diagnostics Schema

Each line emitted to `$AGUARD_HOME/logs/sessions/<session_id>.jsonl` and `aguard logs --json` conforms to [`schemas/diagnostics_jsonl.json`](../schemas/diagnostics_jsonl.json):
- `schema_version`: `"1"` (additive)
- `ts`: RFC3339Nano UTC timestamp
- `session_id`: string
- `event_type`: string
- `severity`: `"info"` | `"warn"` | `"error"`
- `component`: string
- `message`: redacted string
- `data`: optional object with recursively redacted values
- `redacted`: `true` (constant)
