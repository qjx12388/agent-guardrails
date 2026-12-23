# `agent-guardrails` (`aguard`)

> **Languages:** [English](./README.md) · [简体中文](./README.zh-CN.md) · [日本語](./README.ja.md) · **한국어** · [Español](./README.es.md)

AI 코딩 에이전트(Claude Code, Codex CLI, Cursor BYOK, MCP/IDE 도구)를 위한 로컬 우선 **비용 방화벽** 및 **CoW 섀도 파일시스템 `/undo` 안전 래퍼**입니다.

- **클라우드 의존성 제로, 커널 TLS MITM 제로, `%` 토큰 마크업 제로.**
- **루프백 전용(`127.0.0.1`)** 리버스 프록시(표준 `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE` 사용).
- OpenAI, Anthropic, Gemini 호출을 **정밀 `int64` 나노달러(`1 USD = 1e9`)** 단위로 계량.
- **Git 비의존 고속 CoW 스냅샷**(macOS APFS `clonefile(2)`, Linux `FICLONE`, 또는 SHA-256 CAS).
- **선택형 예산 연동 모델 폴백 라우팅**(기본 꺼짐; 임계치 도달 시 동일 제공업체 하위 모델로 전환, `100%` 도달 시 HTTP `429` / 종료 코드 `42` 강제 차단).
- **Ed25519 서명 정책 번들** 및 **읽기 전용 VS Code / Cursor 확장**(`editors/vscode-aguard/`).

## 목적

AI 코딩 에이전트는 무한 루프로 API 비용을 폭주시킬 수 있으며, `git commit` 전에 미추적 파일을 덮어쓰거나 삭제할 수도 있습니다. **`agent-guardrails`(`aguard`)** 는 프롬프트·소스 코드·API 키를 외부로 전송하지 않고 로컬에서 **강제 예산 차단**, **초고속 `/undo` 롤백**, **청구서/카나리 감사**, **팀 거버넌스**를 제공합니다.

## 사용 사례

1. **폭주하는 API 비용 및 무한 루프 차단:** Claude Code, Codex CLI, 스크립트에 프롬프트/세션/일일 상한(`exit 42`)과 반복 루프 감지(`exit 43`)를 강제 적용.
2. **미추적·미커밋 파일 복구(`/undo`):** 매 실행 전 CoW 스냅샷을 찍고 변경·삭제·생성된 파일을 안전하게 비교(`diff`) 및 복구.
3. **청구서 마크업 감사:** `aguard audit`로 CSV/JSON 청구 내역을 직접 API 나노달러 기준 단가와 대조.
4. **모델 품질 저하 및 MCP 장애 진단:** `aguard canary run`으로 회귀 테스트를 실행하고 `aguard mcp probe`로 비밀 정보를 마스킹한 채 MCP 서버를 점검.
5. **토큰 수수료 없는 팀 거버넌스:** Ed25519 서명 `.aguard-bundle.yaml` 정책을 배포하고(개인별 더 엄격한 상한이 항상 우선), 선택 시 메타데이터 전용 통계를 정액제 대시보드에 동기화.

## 스크린샷

| 로컬 CLI 워크플로(스냅샷, diff, dry-run `/undo`, DB 상태, 메타데이터 전용 동기화) | 선택형 팀 거버넌스 대시보드(정액제, `0%` 마크업, 프롬프트 저장 없음) |
| :---: | :---: |
| ![aguard CLI 워크플로 스크린샷](docs/screenshots/cli-workflow.png) | ![aguard 팀 거버넌스 대시보드 스크린샷](docs/screenshots/team-dashboard.png) |

## 예제

### 1. 빌드 및 초기화(격리 경로)
```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
export PATH="$PWD/bin:$PATH"

export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
```

### 2. 에이전트 실행 보호 및 `/undo`
```bash
aguard run --max-prompt-usd 1.00 --max-session-usd 5.00 --max-day-usd 25.00 -- claude

aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes
```

### 3. 원클릭 설정 및 감사
```bash
aguard setup claude-code --scope user --dry-run   # 미리보기에서 비밀값 자동 마스킹
aguard setup claude-code --scope user             # .aguard.bak 백업 생성
aguard setup codex --shell zsh                    # bash | powershell 지원
aguard setup cursor --port 18080 --with-task

aguard spend --today
aguard audit --input billing.csv --format markdown --subscription-usd 20
aguard mcp probe --stdio "npx -y @modelcontextprotocol/server-filesystem ." --json
aguard canary run -f examples/aguard-canary.yaml --format table
```

### 4. 정책 번들, DB 점검 및 선택형 팀 동기화
```bash
aguard policy export -o .aguard-bundle.yaml --include-routing
aguard policy verify -f .aguard-bundle.yaml --sig-file .aguard-bundle.yaml.sig --pubkey <key_id:b64>
aguard policy apply -f .aguard-bundle.yaml --scope repo --verify-sig
aguard db status --json && aguard db verify --json && aguard db backup

# 전송 전 메타데이터 전용 JSON 페이로드 확인
aguard sync --dry-run --org acme --member dev-alice

go build -o bin/aguard-team-server ./services/team-dashboard/cmd/aguard-team-server
AGUARD_TEAM_TOKEN="demo-token" ./bin/aguard-team-server --addr 127.0.0.1:18400 --org acme
AGUARD_TEAM_TOKEN="demo-token" aguard sync --endpoint http://127.0.0.1:18400/v1/sync --org acme --member dev-alice --token-env AGUARD_TEAM_TOKEN --json
```

### 5. 단독 루프백 프록시 및 서명 가격표 업데이트
```bash
aguard proxy start --port 18080
aguard proxy status --json
aguard proxy stop

aguard pricing update --file ./pricing.yaml --verify-sig --sig-file ./pricing.yaml.sig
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

`0` 성공 · `1` 런타임/서명/검증 실패 · `2` 잘못된 인자 또는 비루프백 설정 오류 · `42` 예산 상한 차단 · `43` 루프 감지 차단

## 알려진 제한 사항

`OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `GEMINI_API_BASE`를 무시하는 폐쇄형 구독 클라이언트는 커널 TLS MITM 없이 투명하게 계량할 수 없습니다(의도적으로 범위 제외). 이러한 도구에서도 `aguard snapshot`/`undo`와 `aguard audit`는 정상 사용할 수 있습니다.
