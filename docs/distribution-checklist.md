# Distribution & Store Publishing Checklist (`agent-guardrails`)

## 1. Homebrew Tap (`qjx12388/homebrew-tap`)

Canonical formulas and casks live in [`https://github.com/qjx12388/homebrew-tap`](https://github.com/qjx12388/homebrew-tap):

- **CLI (macOS & Linux):** `brew install qjx12388/tap/aguard` (`Formula/aguard.rb`)
- **Desktop App + CLI (macOS):** `brew install --cask qjx12388/tap/agent-guardrails` (`Casks/agent-guardrails.rb`)

On each new release `vX.Y.Z`:
1. Download `SHA256SUMS.txt` from the GitHub Release.
2. Update `version` and `sha256` digests in `packaging/homebrew/aguard.rb` and in `qjx12388/homebrew-tap` (`Formula/aguard.rb`, `Casks/agent-guardrails.rb`).
3. Verify locally:
   ```bash
   ruby -c Formula/aguard.rb Casks/agent-guardrails.rb
   brew update && brew info qjx12388/tap/aguard && brew fetch --force qjx12388/tap/aguard
   ```

## 2. VS Code Marketplace & Open VSX (`editors/vscode-aguard`)

Prerequisites: `@vscode/vsce` (Marketplace PAT) and/or `ovsx` (Open VSX token).

```bash
cd editors/vscode-aguard
npm ci && npm run typecheck && npm run build && npm test
npx @vscode/vsce package   # produces vscode-aguard-<version>.vsix
# Publish (requires publisher PAT):
# npx @vscode/vsce publish -p "$VSCE_PAT"
# npx ovsx publish vscode-aguard-<version>.vsix -p "$OVSX_PAT"
```

Verify before publishing:
- `publisher` matches your verified Marketplace / Open VSX publisher ID.
- `version` matches the repo release tag (`package.json` is currently `1.0.0`; bump before publishing updates).
- `LICENSE` and icon assets are included in the `.vsix`.

## 3. Apple Developer ID Signing & Notarization (macOS `.dmg`)

GitHub Actions (`.github/workflows/release.yml`) supports optional signing and notarization when these repository secrets are configured:

| Secret | Purpose |
| :--- | :--- |
| `APPLE_DEVELOPER_ID` | Developer ID Application identity string |
| `APPLE_ID` | Apple Account email for `notarytool` |
| `APPLE_TEAM_ID` | 10-character Apple Developer Team ID |
| `APPLE_APP_PASSWORD` | App-specific password for `notarytool` |

Without these secrets, macOS DMGs are ad-hoc signed and users may need right-click → Open or `xattr -cr /Applications/AgentGuardrails.app`.

## 4. Release Verification Gate

1. Confirm all Release workflow jobs passed (`gh run list -R qjx12388/agent-guardrails --workflow release.yml`).
2. Verify `SHA256SUMS.txt` matches every downloaded archive (`shasum -a 256 -c SHA256SUMS.txt`).
3. Confirm `aguard version` prints the release version and `AgentGuardrails.app` contains embedded `/assets/index-` assets.
4. Keep [`site/index.html`](../site/index.html) and `CHANGELOG.md` versions in sync.
