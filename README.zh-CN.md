# `agent-guardrails` (`aguard`) (v1.1.1)

> **语言：** [English](./README.md) · **简体中文** · [日本語](./README.ja.md) · [한국어](./README.ko.md) · [Español](./README.es.md)

面向 AI 编程智能体的本地优先 **桌面应用（`AgentGuardrails`）**、**费用防火墙 CLI（`aguard`）** 与 **写时复制（CoW）影子文件系统 `/undo` 安全包装器**。

- **桌面端 + 完整 CLI（`v1.1.1`）：** 基于 Tauri v2 + Preact/Vite 的桌面控制台（macOS DMG `<= 20 MiB`），与 `aguard` 命令行共享同一本地引擎，可在设置中一键安装 `aguard` 到 `PATH`。
- **5 种界面语言与 5 种主题模式：** `English`、`简体中文`、`日本語`、`한국어`、`Español` · `跟随系统`、`遥测深色`、`清朗浅色`、`琥珀终端`、`高对比度`。
- **自动检测 11 个 Harness：** 写入前原子校验全部 ID、展示脱敏差异预览、自动备份 `.aguard.bak`（`0600`），并支持 `--uninstall` 安全还原。
- **零云端依赖、零内核级 TLS MITM、零 `%` Token 加价。**
- **仅监听本地回环（`127.0.0.1`）** 的反向代理，直接使用标准的 `OPENAI_BASE_URL`、`ANTHROPIC_BASE_URL`、`GEMINI_API_BASE`（`GOOGLE_GEMINI_BASE_URL`）。
- **精确 `int64` 纳美元（`1 USD = 1e9`）** 计量，覆盖 OpenAI（Chat + Responses）、Anthropic Messages 以及 Gemini。
- **不依赖 Git 的高速 CoW 快照**（macOS APFS `clonefile(2)`、Linux `FICLONE` reflink 或 SHA-256 内容寻址存储 `cas`）。
- **可选的预算感知同厂商模型降级路由**（默认 `routing.enabled: false`，到达阈值如 `80%` 时切换同厂商低成本模型，到达 `100%` 仍严格触发 HTTP `429` / 退出码 `42`）。
- **可分享的非敏感策略包**（`aguard policy`，严格字段白名单与域分离 Ed25519 签名，仓库级策略只收紧不放宽）。
- **只读 VS Code / Cursor 状态栏扩展**（`editors/vscode-aguard/`，纯 WASM `sql.js`，零网络、零写入，执行 `/undo --yes` 前强制 `--dry-run` 预览）。

## 项目目的

AI 编程智能体可能在死循环中瞬间耗尽 API 预算，或者在你还没有 `git commit` 时覆盖、删除未跟踪文件。**`agent-guardrails`（`aguard`）** 部署在本地智能体与 API/文件系统之间，提供 **硬性纳美元预算熔断**、**超越 Git 的快速 CoW 回滚**、**账单与金丝雀回归审计** 以及 **隐私友好的团队治理能力**，全程不向任何中间商上传提示词、源代码或 API 密钥。

## 使用场景

1. **一键自动检测并保护本地编码工具：** 扫描 11 个常见 CLI/IDE Harness，先预览脱敏变更再写入配置，并保留 `.aguard.bak` 备份随时还原。
2. **阻止失控费用与死循环：** 为 Claude Code、Codex CLI、Antigravity CLI（`agy`）或自定义 API 脚本设置单次提示词、单次会话和每日硬上限（`exit 42`），并拦截高频重复循环请求（`exit 43`）。
3. **恢复未跟踪与未提交文件（`/undo`）：** 每轮执行前通过 APFS `clonefile(2)` / Linux `FICLONE` / CAS 生成快照，精确比对差异并安全回滚被修改、删除或新建的未跟踪文件。
4. **审计第三方账单导出：** 使用 `aguard audit` 将供应商 CSV/JSON 账单与直连 API 纳美元基准比对，发现异常加价或高消耗会话。
5. **检测模型退化与 MCP 故障：** 通过 `aguard canary run` 运行确定性回归套件，通过 `aguard mcp probe` 诊断 stdio/HTTP MCP 服务并严格脱敏密钥。
6. **零加价团队治理：** 分发经 Ed25519 签名的 `.aguard-bundle.yaml` 非敏感策略包（成员本地更严格的上限始终优先），并可选通过 `aguard sync` 将仅含元数据的消耗与金丝雀结果同步至固定席位费看板。

## 受支持的 11 个 Harness

| 工具 | ID | 集成模式 | 说明 |
| :--- | :--- | :--- | :--- |
| **Claude Code** | `claude-code` | `hooks_and_proxy` | `~/.claude/settings.json` hooks 与代理环境变量 |
| **Codex CLI** | `codex` | `shell_wrapper` | 可逆 `codex-safe` Shell 包装器 |
| **Cursor** | `cursor` | `mcp_and_proxy` | 本地回环代理与 MCP/任务配置 |
| **OpenCode** | `opencode` | `shell_wrapper` | 可逆 Shell 包装器 |
| **Kimi Code** | `kimi-code` | `shell_wrapper` | 可逆 Shell 包装器 |
| **Gemini CLI** | `gemini-cli` | `shell_wrapper` | `GEMINI_API_BASE` 包装器 |
| **Antigravity CLI** | `antigravity-cli` | `shell_wrapper` | 自动检测 `agy`，生成可逆 `agy-safe` 包装器 |
| **Windsurf** | `windsurf` | `proxy_env` | 代理环境变量片段与配置指引 |
| **Aider** | `aider` | `shell_wrapper` | 可逆 Shell 包装器 |
| **Cline / Continue** | `cline` | `proxy_env` | 代理环境变量片段与配置指引 |
| **Goose** | `goose` | `shell_wrapper` | 可逆 Shell 包装器 |

## 截图

| 桌面应用（`AgentGuardrails` v1.1.1）：总览、限额、5 语言与 5 主题 | 桌面应用：11 个自动检测 Harness 与脱敏 `agy-safe` 变更预览 |
| :---: | :---: |
| ![AgentGuardrails 桌面总览截图](docs/screenshots/desktop-overview.png) | ![AgentGuardrails Harness 与 Antigravity CLI 脱敏差异预览截图](docs/screenshots/desktop-harnesses.png) |

| 本地 CLI 工作流：快照、差异、`/undo --dry-run`、DB 状态与仅元数据同步 | 可选团队治理看板（固定席位费、`0%` Token 加价、`0` 提示词存储） |
| :---: | :---: |
| ![aguard CLI 工作流截图](docs/screenshots/cli-workflow.png) | ![aguard 团队治理看板截图](docs/screenshots/team-dashboard.png) |

## `v1.1.0` / `v1.1.1` 更新摘要

- **桌面应用（Tauri v2 + Preact/Vite）：** 支持实时预算监控、Harness 检测与脱敏差异抽屉、CoW 快照与安全演练 `/undo`、回环代理启停与 MCP 诊断、`aguard` PATH 软链安装以及 `doctor` 健康检查，内置 **5 种语言** 和 **5 种主题**。
- **新增 Antigravity CLI（`agy`）支持：** 成为第 11 个自动检测 Harness，生成可逆 `agy-safe` Shell 包装器。
- **`v1.1.1` 修复：** 支持 `configure`/`diff`/`undo` 后置参数重排、拒绝针对 `/` 的 `/undo`、原子校验 Harness ID、扩展 `doctor --json` 探测列表、Tauri 异步非阻塞 IPC、对齐桌面端 JSON 结构，并修复 macOS WKWebView 过渡冻结、`停止代理` 按钮样式与长行裁剪问题。

## 使用示例

### 1. 自动检测与配置 Harness（`aguard harness`）
```bash
aguard harness detect
aguard harness configure antigravity-cli --dry-run
aguard harness configure --all-detected --dry-run
aguard harness configure --all-detected
aguard harness configure antigravity-cli --uninstall
```

### 2. 构建与初始化（隔离目录）
```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
export PATH="$PWD/bin:$PATH"

export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
```

### 3. 包装智能体并安全回滚未跟踪文件
```bash
aguard run --max-prompt-usd 1.00 --max-session-usd 5.00 --max-day-usd 25.00 -- claude

# 查看差异并回滚（执行前自动创建 pre-undo 安全快照）
aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes
```

### 4. 一键可逆集成与日常审计
```bash
aguard setup claude-code --scope user --dry-run   # 预览时自动脱敏密钥
aguard setup claude-code --scope user             # 自动生成 .aguard.bak 备份
aguard setup codex --shell zsh                    # 或 bash | powershell
aguard setup cursor --port 18080 --with-task

aguard spend --today
aguard audit --input billing.csv --format markdown --subscription-usd 20
aguard mcp probe --stdio "npx -y @modelcontextprotocol/server-filesystem ." --json
aguard canary run -f examples/aguard-canary.yaml --format table
```

### 5. 策略包、数据库校验与可选团队同步
```bash
aguard policy export -o .aguard-bundle.yaml --include-routing
aguard policy verify -f .aguard-bundle.yaml --sig-file .aguard-bundle.yaml.sig --pubkey <key_id:b64>
aguard policy apply -f .aguard-bundle.yaml --scope repo --verify-sig
aguard policy show --json

aguard db status --json
aguard db verify --json
aguard db backup
aguard gc --apply

# 发送前先查看确切的仅元数据 JSON 载荷
aguard sync --dry-run --org acme --member dev-alice

# 启动可选本地团队看板（零外部 CDN、零提示词存储）
go build -o bin/aguard-team-server ./services/team-dashboard/cmd/aguard-team-server
AGUARD_TEAM_TOKEN="demo-token" ./bin/aguard-team-server --addr 127.0.0.1:18400 --org acme
AGUARD_TEAM_TOKEN="demo-token" aguard sync --endpoint http://127.0.0.1:18400/v1/sync --org acme --member dev-alice --token-env AGUARD_TEAM_TOKEN --json
```

### 6. 独立回环代理与签名价格表更新
```bash
aguard proxy start --port 18080
aguard proxy status --json
aguard proxy stop

aguard pricing update --file ./pricing.yaml --verify-sig --sig-file ./pricing.yaml.sig
```

## 预编译下载与本地构建

前往 [GitHub Releases](https://github.com/qjx12388/agent-guardrails/releases) 下载 **`v1.1.1`** 跨平台安装包与 `SHA256SUMS.txt`：

- **桌面端：** `AgentGuardrails-1.1.1-arm64.dmg`、`AgentGuardrails-1.1.1-x86_64.dmg`、`AgentGuardrails-1.1.1-windows-x64.zip`、`AgentGuardrails-1.1.1-linux-x86_64.tar.gz`
- **命令行（5 平台）：** `aguard_1.1.1_{darwin,linux}_{arm64,amd64}.tar.gz`、`aguard_1.1.1_windows_amd64.zip`
- **校验脚本：** `sh scripts/install.sh --version v1.1.1 --install-dir ~/.local/bin`

本地构建桌面端与 macOS DMG：
```bash
cd apps/desktop && npm ci && npm run check-i18n && npm run typecheck && npm run build
cd ../.. && ./scripts/build-macos-dmg.sh --version 1.1.1
```

## 验证与相关文档

```bash
go vet ./...
go test -race -count=1 ./...
go test -count=1 -v ./internal/proxy ./internal/snapshot -run 'TestProxySSEAddedLatencyNFR01|TestSnapshotAPFS10kNFR02'
```

- 冻结契约与 Schema：[`docs/CONTRACT.md`](docs/CONTRACT.md) · [`schemas/`](schemas/)
- 安全与生命周期：[`docs/security-audit-v1.0.md`](docs/security-audit-v1.0.md) · [`SECURITY.md`](SECURITY.md) · [`SUPPORT.md`](SUPPORT.md) · [`docs/key-rotation.md`](docs/key-rotation.md) · [`CHANGELOG.md`](CHANGELOG.md)
- 平台与验证记录：[`docs/rfc-windows-ntfs.md`](docs/rfc-windows-ntfs.md) · [`docs/adr-001-v0.5-validation-gate.md`](docs/adr-001-v0.5-validation-gate.md)

## 退出码

`0` 成功 · `1` 运行时/签名/断言失败 · `2` 参数或安全配置错误（如非回环绑定、针对 `/` 执行 `undo`） · `42` 预算熔断 · `43` 死循环熔断

## 已知限制

忽略 `OPENAI_BASE_URL`、`ANTHROPIC_BASE_URL` 和 `GEMINI_API_BASE` 的封闭订阅客户端无法在不安装内核 TLS MITM 的前提下透明计量（设计上刻意排除）。此类工具仍可使用 `aguard snapshot`/`undo` 保护文件，并用 `aguard audit` 核对账单。
