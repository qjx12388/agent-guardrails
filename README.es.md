# `agent-guardrails` (`aguard`) (v1.1.1)

> **Languages:** [English](./README.md) · [简体中文](./README.zh-CN.md) · [日本語](./README.ja.md) · [한국어](./README.ko.md) · **Español**

**Aplicación de escritorio (`AgentGuardrails`)**, **cortafuegos CLI de gasto (`aguard`)** y contenedor seguro **`/undo` con sistema de archivos copy-on-write (CoW)** de ejecución local para agentes de programación con IA.

- **App de escritorio + CLI completo (`v1.1.1`):** Consola Tauri v2 + Preact/Vite (DMG macOS `<= 20 MiB`) que comparte el mismo motor `aguard`, con enlace rápido **`aguard` en `PATH`** desde Ajustes.
- **5 idiomas y 5 temas visuales:** `English`, `简体中文`, `日本語`, `한국어`, `Español` · `Seguir sistema`, `Oscuro telemetría`, `Claro estudio`, `Consola ámbar`, `Alto contraste`.
- **11 harnesses detectados automáticamente:** Validación atómica de IDs, vista previa de diffs censurada, copias `.aguard.bak` (`0600`) y reversión mediante `--uninstall`.
- **Sin dependencia en la nube, sin TLS MITM en kernel y sin margen `%` sobre tokens.**
- **Proxy inverso solo en loopback (`127.0.0.1`)** mediante `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL` y `GEMINI_API_BASE`.
- **Contabilidad exacta en nanodólares `int64` (`1 USD = 1e9`)** para OpenAI, Anthropic y Gemini.
- **Instantáneas CoW independientes de Git** (`clonefile(2)` en APFS de macOS, `FICLONE` en Linux o almacenamiento CAS SHA-256).
- **Enrutamiento alternativo opcional por presupuesto** (desactivado por defecto; mantiene el corte duro HTTP `429` / código `42` al `100%`).
- **Paquetes de políticas firmados con Ed25519** y **extensión de solo lectura para VS Code / Cursor** (`editors/vscode-aguard/`).

## Propósito

Los agentes de programación con IA pueden agotar el presupuesto de API en bucles infinitos o sobrescribir y borrar archivos no rastreados antes de ejecutar `git commit`. **`agent-guardrails` (`aguard`)** se ejecuta localmente para imponer **límites estrictos de gasto**, **reversión instantánea más allá de Git**, **auditoría de facturas y canarios** y **gobernanza de equipos privada**, sin enviar prompts, código fuente ni claves API a intermediarios.

## Casos de uso

1. **Autodetectar y proteger agentes locales en un clic:** Escanea 11 harnesses CLI/IDE, revisa el diff censurado antes de escribir y revierte con `.aguard.bak` en cualquier momento.
2. **Detener gasto descontrolado y bucles infinitos:** Protege Claude Code, Codex CLI, Antigravity CLI (`agy`) o scripts con topes por prompt, sesión y día (`exit 42`) además de detección de bucles repetitivos (`exit 43`).
3. **Recuperar archivos no rastreados (`/undo`):** Toma instantáneas CoW antes de cada turno, revisa el `diff` y restaura archivos modificados, eliminados o nuevos de forma segura.
4. **Auditar exportaciones de facturación:** Compara CSV/JSON de proveedores contra tarifas directas en nanodólares (`aguard audit`).
5. **Detectar regresiones de modelos y fallos MCP:** Ejecuta pruebas `aguard canary run` y diagnostica servidores MCP (`aguard mcp probe`) ocultando secretos automáticamente.
6. **Gobernar equipos sin comisión sobre tokens:** Comparte paquetes `.aguard-bundle.yaml` firmados (los límites locales más estrictos siempre prevalecen) y sincroniza opcionalmente solo metadatos hacia el panel de tarifa plana.

## Harnesses compatibles (11 detectados automáticamente)

| Harness | ID | Modo de integración | Notas |
| :--- | :--- | :--- | :--- |
| **Claude Code** | `claude-code` | `hooks_and_proxy` | Hooks y proxy en `~/.claude/settings.json` |
| **Codex CLI** | `codex` | `shell_wrapper` | Contenedor reversible `codex-safe` |
| **Cursor** | `cursor` | `mcp_and_proxy` | Proxy local y configuración MCP |
| **OpenCode** | `opencode` | `shell_wrapper` | Contenedor shell reversible |
| **Kimi Code** | `kimi-code` | `shell_wrapper` | Contenedor shell reversible |
| **Gemini CLI** | `gemini-cli` | `shell_wrapper` | Contenedor `GEMINI_API_BASE` |
| **Antigravity CLI** | `antigravity-cli` | `shell_wrapper` | Detecta `agy`; contenedor reversible `agy-safe` |
| **Windsurf** | `windsurf` | `proxy_env` | Variables de entorno de proxy |
| **Aider** | `aider` | `shell_wrapper` | Contenedor shell reversible |
| **Cline / Continue** | `cline` | `proxy_env` | Variables de entorno de proxy |
| **Goose** | `goose` | `shell_wrapper` | Contenedor shell reversible |

## Capturas de pantalla

| App de escritorio (`AgentGuardrails` v1.1.1): resumen, límites, 5 idiomas y 5 temas | App de escritorio: 11 harnesses y diff censurado de `agy-safe` |
| :---: | :---: |
| ![Resumen de escritorio AgentGuardrails](docs/screenshots/desktop-overview.png) | ![Vista de harnesses y vista previa diff de Antigravity CLI](docs/screenshots/desktop-harnesses.png) |

| Flujo CLI local: instantánea, diff, `/undo --dry-run`, estado DB y sincronización | Panel opcional de gobernanza (tarifa plana, `0%` margen, `0` prompts guardados) |
| :---: | :---: |
| ![Captura del flujo CLI de aguard](docs/screenshots/cli-workflow.png) | ![Captura del panel de gobernanza de equipos de aguard](docs/screenshots/team-dashboard.png) |

## Novedades en `v1.1.0` y `v1.1.1`

- **App de escritorio (Tauri v2 + Preact/Vite):** Monitor de presupuesto, detección de harnesses con panel diff, instantáneas CoW con `/undo --dry-run`, control de proxy y MCP, enlace `aguard` en `PATH` y `doctor`, con **5 idiomas** y **5 temas**.
- **Soporte Antigravity CLI (`agy`):** 11.º harness detectado automáticamente con contenedor reversible `agy-safe`.
- **Correcciones `v1.1.1`:** Flags al final del comando, bloqueo de `undo` sobre `/`, validación atómica de IDs, sondas ampliadas en `doctor --json`, IPC asíncrono, alineación de esquemas y correcciones visuales WKWebView (transiciones, botón `Stop Proxy` y ajuste de líneas largas).

## Ejemplos

### 1. Detectar y configurar harnesses (`aguard harness`)
```bash
aguard harness detect
aguard harness configure antigravity-cli --dry-run
aguard harness configure --all-detected --dry-run
aguard harness configure --all-detected
aguard harness configure antigravity-cli --uninstall
```

### 2. Compilar e inicializar (entorno aislado)
```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
export PATH="$PWD/bin:$PATH"

export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
```

### 3. Ejecutar un agente con límites y usar `/undo`
```bash
aguard run --max-prompt-usd 1.00 --max-session-usd 5.00 --max-day-usd 25.00 -- claude

aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes
```

### 4. Configuración reversible, auditorías y proxy
```bash
aguard setup claude-code --scope user --dry-run   # redacta secretos en la vista previa
aguard setup claude-code --scope user             # crea copia .aguard.bak
aguard setup codex --shell zsh                    # o bash | powershell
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

## Descargas y compilación local

Descarga **`v1.1.1`** desde [GitHub Releases](https://github.com/qjx12388/agent-guardrails/releases) (`AgentGuardrails-1.1.1-arm64.dmg`, `x86_64.dmg`, `windows-x64.zip`, `linux-x86_64.tar.gz`, 5 binarios CLI y `SHA256SUMS.txt`).

```bash
sh scripts/install.sh --version v1.1.1 --install-dir ~/.local/bin

# App de escritorio y DMG macOS
cd apps/desktop && npm ci && npm run check-i18n && npm run typecheck && npm run build
cd ../.. && ./scripts/build-macos-dmg.sh --version 1.1.1
```

## Pruebas y documentación

```bash
go vet ./...
go test -race -count=1 ./...
go test -count=1 -v ./internal/proxy ./internal/snapshot -run 'TestProxySSEAddedLatencyNFR01|TestSnapshotAPFS10kNFR02'
```

- Contrato y esquemas: [`docs/CONTRACT.md`](docs/CONTRACT.md) · [`schemas/`](schemas/)
- Seguridad y soporte: [`docs/security-audit-v1.0.md`](docs/security-audit-v1.0.md) · [`SECURITY.md`](SECURITY.md) · [`SUPPORT.md`](SUPPORT.md) · [`docs/key-rotation.md`](docs/key-rotation.md) · [`CHANGELOG.md`](CHANGELOG.md)
- Plataformas y validación: [`docs/rfc-windows-ntfs.md`](docs/rfc-windows-ntfs.md) · [`docs/adr-001-v0.5-validation-gate.md`](docs/adr-001-v0.5-validation-gate.md)

## Códigos de salida

`0` éxito · `1` error de ejecución/firma/aserción · `2` argumento o configuración insegura (no loopback, `undo` en `/`, etc.) · `42` límite de gasto alcanzado · `43` bucle detectado

## Limitación conocida

Los clientes cerrados con suscripción integrada que ignoran `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL` y `GEMINI_API_BASE` no pueden medirse de forma transparente sin TLS MITM en kernel (fuera de alcance intencionalmente). Aun así puedes usar `aguard snapshot`/`undo` y `aguard audit`.
