# `agent-guardrails` (`aguard`) (v1.1.1)

> **Languages:** [English](./README.md) · [简体中文](./README.zh-CN.md) · [日本語](./README.ja.md) · **한국어** · [Español](./README.es.md)

AI 코딩 에이전트를 위한 로컬 우선 **데스크톱 앱(`AgentGuardrails`)**, **비용 방화벽 CLI(`aguard`)**, **CoW 섀도 파일시스템 `/undo` 안전 래퍼**입니다.

- **데스크톱 앱 + 전체 CLI(`v1.1.1`):** Tauri v2 + Preact/Vite 데스크톱 콘솔(macOS DMG `<= 20 MiB`)이 `aguard` 엔진을 그대로 공유하며 설정 화면에서 원클릭으로 `aguard`를 `PATH`에 연결할 수 있습니다.
- **5개 언어 및 5개 테마:** `English`, `简体中文`, `日本語`, `한국어`, `Español` · `시스템 설정 따름`, `텔레메트리 다크`, `스튜디오 라이트`, `앰버 콘솔`, `고대비`.
- **11개 Harness 자동 감지:** 파일 수정 전 원자적 ID 검증, 마스킹된 변경 미리보기, `.aguard.bak`(`0600`) 백업, `--uninstall` 복원 지원.
- **클라우드 의존성 제로, 커널 TLS MITM 제로, `%` 토큰 마크업 제로.**
- **루프백 전용(`127.0.0.1`)** 리버스 프록시(표준 `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE` 사용).
- OpenAI, Anthropic, Gemini 호출을 **정밀 `int64` 나노달러(`1 USD = 1e9`)** 단위로 계량.
- **Git 비의존 고속 CoW 스냅샷**(macOS APFS `clonefile(2)`, Linux `FICLONE`, 또는 SHA-256 CAS).
- **선택형 예산 연동 모델 폴백 라우팅**(기본 꺼짐; `100%` 도달 시 HTTP `429` / 종료 코드 `42` 강제 차단).
- **Ed25519 서명 정책 번들** 및 **읽기 전용 VS Code / Cursor 확장**(`editors/vscode-aguard/`).

## 목적

AI 코딩 에이전트는 무한 루프로 API 비용을 폭주시킬 수 있으며, `git commit` 전에 미추적 파일을 덮어쓰거나 삭제할 수도 있습니다. **`agent-guardrails`(`aguard`)** 는 프롬프트·소스 코드·API 키를 외부로 전송하지 않고 로컬에서 **강제 예산 차단**, **초고속 `/undo` 롤백**, **청구서/카나리 감사**, **팀 거버넌스**를 제공합니다.

## 사용 사례

1. **원클릭 로컬 에이전트 자동 감지·보호:** 11개 CLI/IDE Harness를 스캔하고 마스킹된 차이를 검토한 뒤 안전하게 적용·되돌리기.
2. **폭주하는 API 비용 및 무한 루프 차단:** Claude Code, Codex CLI, Antigravity CLI(`agy`), 스크립트에 프롬프트/세션/일일 상한(`exit 42`)과 반복 루프 감지(`exit 43`)를 강제 적용.
3. **미추적·미커밋 파일 복구(`/undo`):** 매 실행 전 CoW 스냅샷을 찍고 변경·삭제·생성된 파일을 안전하게 비교(`diff`) 및 복구.
4. **청구서 마크업 감사:** `aguard audit`로 CSV/JSON 청구 내역을 직접 API 나노달러 기준 단가와 대조.
5. **모델 품질 저하 및 MCP 장애 진단:** `aguard canary run`으로 회귀 테스트를 실행하고 `aguard mcp probe`로 비밀 정보를 마스킹한 채 MCP 서버를 점검.
6. **토큰 수수료 없는 팀 거버넌스:** Ed25519 서명 `.aguard-bundle.yaml` 정책을 배포하고(개인별 더 엄격한 상한이 항상 우선), 선택 시 메타데이터 전용 통계를 정액제 대시보드에 동기화.

## 지원 Harness(11개 자동 감지)

| Harness | ID | 통합 모드 | 비고 |
| :--- | :--- | :--- | :--- |
| **Claude Code** | `claude-code` | `hooks_and_proxy` | `~/.claude/settings.json` hooks & proxy |
| **Codex CLI** | `codex` | `shell_wrapper` | 가역 `codex-safe` 래퍼 |
| **Cursor** | `cursor` | `mcp_and_proxy` | 로컬 프록시 및 MCP 설정 |
| **OpenCode** | `opencode` | `shell_wrapper` | 가역 셸 래퍼 |
| **Kimi Code** | `kimi-code` | `shell_wrapper` | 가역 셸 래퍼 |
| **Gemini CLI** | `gemini-cli` | `shell_wrapper` | `GEMINI_API_BASE` 래퍼 |
| **Antigravity CLI** | `antigravity-cli` | `shell_wrapper` | `agy` 감지 및 가역 `agy-safe` 래퍼 생성 |
| **Windsurf** | `windsurf` | `proxy_env` | 환경 변수 스니펫 |
| **Aider** | `aider` | `shell_wrapper` | 가역 셸 래퍼 |
| **Cline / Continue** | `cline` | `proxy_env` | 환경 변수 스니펫 |
| **Goose** | `goose` | `shell_wrapper` | 가역 셸 래퍼 |

## 스크린샷

| 데스크톱 앱(`AgentGuardrails` v1.1.1): 개요, 한도, 5개 언어 및 5개 테마 | 데스크톱 앱: 11개 자동 감지 및 마스킹된 `agy-safe` 미리보기 |
| :---: | :---: |
| ![AgentGuardrails 데스크톱 개요 스크린샷](docs/screenshots/desktop-overview.png) | ![AgentGuardrails Harness 및 Antigravity CLI 차이 미리보기](docs/screenshots/desktop-harnesses.png) |

| 로컬 CLI 워크플로(스냅샷, diff, dry-run `/undo`, DB 상태, 메타데이터 전용 동기화) | 선택형 팀 거버넌스 대시보드(정액제, `0%` 마크업, 프롬프트 저장 없음) |
| :---: | :---: |
| ![aguard CLI 워크플로 스크린샷](docs/screenshots/cli-workflow.png) | ![aguard 팀 거버넌스 대시보드 스크린샷](docs/screenshots/team-dashboard.png) |

## `v1.1.0` / `v1.1.1` 주요 변경

- **데스크톱 앱(Tauri v2 + Preact/Vite):** 예산 모니터링, Harness 감지 및 미리보기 드로어, CoW 스냅샷·dry-run `/undo`, 프록시 제어·MCP 진단, `aguard` PATH 링크, `doctor` 진단을 통합하고 **5개 언어·5개 테마**를 지원합니다.
- **Antigravity CLI(`agy`) 지원:** 11번째 자동 감지 Harness와 가역 `agy-safe` 래퍼 추가.
- **`v1.1.1` 수정:** 후행 플래그 파싱, `/` 대상 `undo` 거부, 원자적 Harness ID 검증, `doctor --json` 프로브 확장, 비동기 IPC, 스키마 정렬 및 macOS WKWebView 전환 멈춤·`Stop Proxy` 버튼 스타일·줄 바꿈 수정.

## 예제

### 1. Harness 자동 감지 및 구성(`aguard harness`)
```bash
aguard harness detect
aguard harness configure antigravity-cli --dry-run
aguard harness configure --all-detected --dry-run
aguard harness configure --all-detected
aguard harness configure antigravity-cli --uninstall
```

### 2. 빌드 및 초기화(격리 경로)
```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
export PATH="$PWD/bin:$PATH"

export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
```

### 3. 에이전트 실행 보호 및 `/undo`
```bash
aguard run --max-prompt-usd 1.00 --max-session-usd 5.00 --max-day-usd 25.00 -- claude

aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes
```

### 4. 원클릭 설정, 감사 및 프록시
```bash
aguard setup claude-code --scope user --dry-run   # 미리보기에서 비밀값 자동 마스킹
aguard setup claude-code --scope user             # .aguard.bak 백업 생성
aguard setup codex --shell zsh                    # bash | powershell 지원
aguard setup cursor --port 18080 --with-task

aguard spend --today
aguard audit --input billing.csv --format markdown --subscription-usd 20
aguard mcp probe --stdio "npx -y @modelcontextprotocol/server-filesystem ." --json
aguard canary run -f examples/aguard-canary.yaml --format table

aguard policy export -o .aguard-bundle.yaml --include-routing
aguard db status --json && aguard db verify --json && aguard db backup
aguard sync --dry-run --org acme --member dev-alice
aguard proxy start --port 18080 && aguard proxy status --json && aguard proxy stop
```

## 다운로드 및 로컬 빌드

[GitHub Releases](https://github.com/qjx12388/agent-guardrails/releases)에서 **`v1.1.1`** 설치 파일(`AgentGuardrails-1.1.1-arm64.dmg`, `x86_64.dmg`, `windows-x64.zip`, `linux-x86_64.tar.gz`, 5종 CLI 아카이브, `SHA256SUMS.txt`)을 받을 수 있습니다.

```bash
sh scripts/install.sh --version v1.1.1 --install-dir ~/.local/bin

# 데스크톱 앱 & macOS DMG 빌드
cd apps/desktop && npm ci && npm run check-i18n && npm run typecheck && npm run build
cd ../.. && ./scripts/build-macos-dmg.sh --version 1.1.1
```

## 검증 및 문서

```bash
go vet ./...
go test -race -count=1 ./...
go test -count=1 -v ./internal/proxy ./internal/snapshot -run 'TestProxySSEAddedLatencyNFR01|TestSnapshotAPFS10kNFR02'
```

- 계약/스키마: [`docs/CONTRACT.md`](docs/CONTRACT.md) · [`schemas/`](schemas/)
- 보안/지원: [`docs/security-audit-v1.0.md`](docs/security-audit-v1.0.md) · [`SECURITY.md`](SECURITY.md) · [`SUPPORT.md`](SUPPORT.md) · [`docs/key-rotation.md`](docs/key-rotation.md) · [`CHANGELOG.md`](CHANGELOG.md)
- 플랫폼/검증: [`docs/rfc-windows-ntfs.md`](docs/rfc-windows-ntfs.md) · [`docs/adr-001-v0.5-validation-gate.md`](docs/adr-001-v0.5-validation-gate.md)

## 종료 코드

`0` 성공 · `1` 런타임/서명/검증 실패 · `2` 잘못된 인자 또는 보안 위반(`/` 대상 `undo`, 비루프백 설정 등) · `42` 예산 상한 차단 · `43` 루프 감지 차단

## 알려진 제한 사항

`OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE`를 무시하는 폐쇄형 구독 클라이언트는 커널 TLS MITM 없이 투명하게 계량할 수 없습니다(의도적으로 범위 제외). 이러한 도구에서도 `aguard snapshot`/`undo`와 `aguard audit`는 정상 사용할 수 있습니다.
