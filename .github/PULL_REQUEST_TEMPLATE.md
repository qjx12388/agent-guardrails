## Summary
<!-- Briefly describe what changed and why. -->

## Verification
- [ ] `go vet ./...` and relevant `go test -race` checks pass (if Go code changed)
- [ ] `npm run check-i18n && npm run build` pass in `apps/desktop` (if desktop UI changed)
- [ ] `npm run typecheck && npm run build && npm test` pass in `editors/vscode-aguard` (if extension changed)

## Security & Privacy Checklist
- [ ] Zero silent telemetry or unexpected outbound network calls introduced
- [ ] Loopback-only proxy binding (`127.0.0.1` / `::1`) preserved; no root CA/MITM added
- [ ] No API keys, tokens, PII, or unredacted user logs committed
