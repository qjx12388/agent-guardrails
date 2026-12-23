# Contributing to `agent-guardrails`

Thank you for helping improve `agent-guardrails` (`aguard`). Contributions are licensed under the [MIT License](LICENSE).

## Local Development & Verification

Prerequisites: Go (version from `go.mod`), Node.js 22 (for `apps/desktop` and `editors/vscode-aguard`), and Rust stable (for `apps/desktop/src-tauri`).

```bash
# Go CLI & proxy checks
go vet ./...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
go test -race -count=1 ./...

# Desktop UI (5-language parity + build)
cd apps/desktop && npm ci && npm run check-i18n && npm run build

# VS Code extension
cd editors/vscode-aguard && npm ci && npm run typecheck && npm run build && npm test
```

## Pull Request Guidelines

- Keep changes focused and backward-compatible with [`docs/CONTRACT.md`](docs/CONTRACT.md) and `schemas/`.
- Run the relevant checks above and include test output in your PR description.
- Preserve offline/local-first invariants: **zero silent telemetry**, **loopback-only binding (`127.0.0.1` / `::1`)**, and **no root CA / TLS MITM**.
- Never commit API keys, tokens, personal paths, or unredacted prompt/log payloads. Run `aguard logs --export` or redact output before sharing diagnostics.
- For security vulnerabilities, follow [`SECURITY.md`](SECURITY.md) rather than opening a public issue.
