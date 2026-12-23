# `agent-guardrails` (`aguard`) (v1.1.1)

> **Languages:** [English](./README.md) · [简体中文](./README.zh-CN.md) · **日本語** · [한국어](./README.ko.md) · [Español](./README.es.md)

AI コーディングエージェント向けのローカルファーストな **デスクトップアプリ（`AgentGuardrails`）**・**コスト上限ファイアウォール CLI（`aguard`）**・**CoW シャドウファイルシステム `/undo` 安全ラッパー**。

- **デスクトップアプリ + フル CLI（`v1.1.1`）：** Tauri v2 + Preact/Vite 製コンソール（macOS DMG `<= 20 MiB`）が `aguard` と同一エンジンを共有。設定画面から `aguard` を `PATH` へワンクリックでリンク可能。
- **5 言語・5 テーマ対応：** `English` / `简体中文` / `日本語` / `한국어` / `Español` · `システム連動` / `テレメトリダーク` / `スタジオライト` / `アンバーコンソール` / `ハイコントラスト`。
- **11 種の Harness を自動検出：** 全 ID の事前アトミック検証、秘密情報を伏字化した差分プレビュー、`.aguard.bak`（`0600`）バックアップ、`--uninstall` による安全な復元に対応。
- **クラウド依存なし・カーネル TLS MITM なし・`%` トークン上乗せなし。**
- **ループバック専用（`127.0.0.1`）** リバースプロキシ（標準の `OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL` / `GEMINI_API_BASE` を利用）。
- **厳密な `int64` ナノドル（`1 USD = 1e9`）** 計測（OpenAI / Anthropic / Gemini）。
- **Git 非依存の高速 CoW スナップショット**（macOS APFS `clonefile(2)`、Linux `FICLONE`、または SHA-256 CAS）。
- **オプトイン型の予算連動フォールバックルーティング**（デフォルト無効。100% 到達時は HTTP `429` / 終了コード `42` で停止）。
- **Ed25519 署名付きポリシーバンドル** と **読み取り専用 VS Code / Cursor 拡張**（`editors/vscode-aguard/`）。

## 目的

AI コーディングエージェントは、無限ループによる API 課金の暴走や、`git commit` 前の未追跡ファイルの上書き・削除を引き起こすことがあります。**`agent-guardrails`（`aguard`）** はプロンプト・ソースコード・API キーを外部へ送信することなく、ローカル環境で **厳格な予算停止**・**高速ロールバック**・**請求書 / カナリア監査**・**チームガバナンス** を実現します。

## ユースケース

1. **ローカルエージェントをワンクリックで自動検出・保護：** 11 種の CLI/IDE Harness をスキャンし、マスク済み差分を確認してから安全に設定・復元。
2. **API 課金の暴走と無限ループの遮断：** Claude Code、Codex CLI、Antigravity CLI（`agy`）、各種スクリプトに対し、プロンプト・セッション・日次の絶対上限（`exit 42`）と反復ループ検出（`exit 43`）を適用。
3. **未追跡ファイルの復元（`/undo`）：** 各実行前に CoW スナップショットを作成し、変更・削除・新規作成された未追跡ファイルを安全に差分確認して復元。
4. **請求書 CSV のマークアップ監査：** `aguard audit` でベンダーの請求エクスポートと直販 API 基準額を比較し、異常な上乗せや外れ値セッションを検出。
5. **モデル品質劣化と MCP 障害の診断：** `aguard canary run` で回帰テストを実行し、`aguard mcp probe` で秘密情報を伏字化しながら MCP サーバーを診断。
6. **トークン上乗せゼロのチーム統制：** Ed25519 署名済み `.aguard-bundle.yaml` を共有し（個人のより厳しい上限が常に優先）、必要時のみメタデータ限定の消費統計を固定席料ダッシュボードへ同期。

## 対応 Harness（11 種自動検出）

| Harness | ID | 統合モード | 備考 |
| :--- | :--- | :--- | :--- |
| **Claude Code** | `claude-code` | `hooks_and_proxy` | `~/.claude/settings.json` hooks & proxy |
| **Codex CLI** | `codex` | `shell_wrapper` | 可逆 `codex-safe` ラッパー |
| **Cursor** | `cursor` | `mcp_and_proxy` | ローカルプロキシ & MCP 設定 |
| **OpenCode** | `opencode` | `shell_wrapper` | 可逆シェルラッパー |
| **Kimi Code** | `kimi-code` | `shell_wrapper` | 可逆シェルラッパー |
| **Gemini CLI** | `gemini-cli` | `shell_wrapper` | `GEMINI_API_BASE` ラッパー |
| **Antigravity CLI** | `antigravity-cli` | `shell_wrapper` | `agy` を検出し可逆 `agy-safe` ラッパーを生成 |
| **Windsurf** | `windsurf` | `proxy_env` | 環境変数スニペット |
| **Aider** | `aider` | `shell_wrapper` | 可逆シェルラッパー |
| **Cline / Continue** | `cline` | `proxy_env` | 環境変数スニペット |
| **Goose** | `goose` | `shell_wrapper` | 可逆シェルラッパー |

## スクリーンショット

| デスクトップアプリ（`AgentGuardrails` v1.1.1）：概要・上限・5 言語・5 テーマ | デスクトップアプリ：11 種検出とマスク済み `agy-safe` 差分プレビュー |
| :---: | :---: |
| ![AgentGuardrails デスクトップ概要](docs/screenshots/desktop-overview.png) | ![AgentGuardrails Harness と Antigravity CLI 差分プレビュー](docs/screenshots/desktop-harnesses.png) |

| ローカル CLI ワークフロー（スナップショット・差分・dry-run `/undo`・DB・同期） | オプトイン型チームガバナンスダッシュボード（固定料金・`0%` 上乗せ・プロンプト保存ゼロ） |
| :---: | :---: |
| ![aguard CLI ワークフローのスクリーンショット](docs/screenshots/cli-workflow.png) | ![aguard チームガバナンスダッシュボードのスクリーンショット](docs/screenshots/team-dashboard.png) |

## `v1.1.0` / `v1.1.1` の主な更新

- **デスクトップアプリ（Tauri v2 + Preact/Vite）：** 支出上限、Harness 検出と差分ドロワー、CoW スナップショット & dry-run `/undo`、プロキシ切替と MCP 診断、`aguard` PATH リンク、`doctor` 診断を統合。**5 言語・5 テーマ** 対応。
- **Antigravity CLI（`agy`）対応：** 11 種目の自動検出 Harness として `agy-safe` ラッパーを追加。
- **`v1.1.1` 修正：** 後置フラグ解析、`undo` のルートディレクトリ拒否、Harness ID アトミック検証、`doctor --json` 対象拡張、非同期 IPC、スキーマ整合、WKWebView の描画凍結・`Stop Proxy` ボタン色・折り返し修正。

## 使用例

### 1. Harness の自動検出と設定（`aguard harness`）
```bash
aguard harness detect
aguard harness configure antigravity-cli --dry-run
aguard harness configure --all-detected --dry-run
aguard harness configure --all-detected
aguard harness configure antigravity-cli --uninstall
```

### 2. ビルドと初期化（隔離ディレクトリ）
```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
export PATH="$PWD/bin:$PATH"

export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
```

### 3. エージェント実行の保護と `/undo`
```bash
aguard run --max-prompt-usd 1.00 --max-session-usd 5.00 --max-day-usd 25.00 -- claude

aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes
```

### 4. セットアップ・監査・診断
```bash
aguard setup claude-code --scope user --dry-run   # 秘密情報をマスクしてプレビュー
aguard setup claude-code --scope user             # .aguard.bak を自動保存
aguard setup codex --shell zsh                    # bash | powershell も対応
aguard setup cursor --port 18080 --with-task

aguard spend --today
aguard audit --input billing.csv --format markdown --subscription-usd 20
aguard mcp probe --stdio "npx -y @modelcontextprotocol/server-filesystem ." --json
aguard canary run -f examples/aguard-canary.yaml --format table
```

### 5. ポリシー・DB 検証・オプトイン同期・プロキシ
```bash
aguard policy export -o .aguard-bundle.yaml --include-routing
aguard policy verify -f .aguard-bundle.yaml --sig-file .aguard-bundle.yaml.sig --pubkey <key_id:b64>
aguard policy apply -f .aguard-bundle.yaml --scope repo --verify-sig
aguard db status --json && aguard db verify --json && aguard db backup

aguard sync --dry-run --org acme --member dev-alice
aguard proxy start --port 18080 && aguard proxy status --json && aguard proxy stop
aguard pricing update --file ./pricing.yaml --verify-sig --sig-file ./pricing.yaml.sig
```

## ダウンロードとローカルビルド

[GitHub Releases](https://github.com/qjx12388/agent-guardrails/releases) から **`v1.1.1`** バイナリ（`AgentGuardrails-1.1.1-arm64.dmg` / `x86_64.dmg` / `windows-x64.zip` / `linux-x86_64.tar.gz`、5 ターゲット CLI アーカイブ、`SHA256SUMS.txt`）を取得できます。

```bash
sh scripts/install.sh --version v1.1.1 --install-dir ~/.local/bin

# デスクトップアプリ & macOS DMG ビルド
cd apps/desktop && npm ci && npm run check-i18n && npm run typecheck && npm run build
cd ../.. && ./scripts/build-macos-dmg.sh --version 1.1.1
```

## テストとドキュメント

```bash
go vet ./...
go test -race -count=1 ./...
go test -count=1 -v ./internal/proxy ./internal/snapshot -run 'TestProxySSEAddedLatencyNFR01|TestSnapshotAPFS10kNFR02'
```

- 契約・スキーマ：[`docs/CONTRACT.md`](docs/CONTRACT.md) · [`schemas/`](schemas/)
- セキュリティ・運用：[`docs/security-audit-v1.0.md`](docs/security-audit-v1.0.md) · [`SECURITY.md`](SECURITY.md) · [`SUPPORT.md`](SUPPORT.md) · [`docs/key-rotation.md`](docs/key-rotation.md) · [`CHANGELOG.md`](CHANGELOG.md)
- プラットフォーム検証：[`docs/rfc-windows-ntfs.md`](docs/rfc-windows-ntfs.md) · [`docs/adr-001-v0.5-validation-gate.md`](docs/adr-001-v0.5-validation-gate.md)

## 終了コード

`0` 成功 · `1` 実行時/署名/アサーションエラー · `2` 引数または安全でない設定（非ループバック、`/` への `undo` 等） · `42` 予算超過遮断 · `43` ループ検出遮断

## 既知の制限

`OPENAI_BASE_URL`・`ANTHROPIC_BASE_URL`・`GEMINI_API_BASE` を無視するクローズドなサブスクリプション型クライアントは、カーネル TLS MITM を導入しない限り透過的に計測できません（設計上の対象外）。その場合でも `aguard snapshot`/`undo` によるファイル保護と `aguard audit` による請求照合は利用できます。
