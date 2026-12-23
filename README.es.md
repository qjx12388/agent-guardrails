# `agent-guardrails` (`aguard`)

> **Languages:** [English](./README.md) · [简体中文](./README.zh-CN.md) · [日本語](./README.ja.md) · [한국어](./README.ko.md) · **Español**

Cortafuegos de **límite de gasto** y contenedor seguro **`/undo` con sistema de archivos copy-on-write (CoW)** de ejecución local para agentes de programación con IA (Claude Code, Codex CLI, Cursor BYOK y herramientas MCP/IDE).

- **Sin dependencia en la nube, sin TLS MITM en kernel y sin margen `%` sobre tokens.**
- **Proxy inverso solo en loopback (`127.0.0.1`)** mediante `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL` y `GEMINI_API_BASE`.
- **Contabilidad exacta en nanodólares `int64` (`1 USD = 1e9`)** para OpenAI, Anthropic y Gemini.
- **Instantáneas CoW independientes de Git** (`clonefile(2)` en APFS de macOS, `FICLONE` en Linux o almacenamiento CAS SHA-256).
- **Enrutamiento alternativo opcional por presupuesto** (desactivado por defecto; reduce nivel dentro del mismo proveedor al alcanzar el umbral y mantiene el corte duro HTTP `429` / código `42` al `100%`).
- **Paquetes de políticas firmados con Ed25519** y **extensión de solo lectura para VS Code / Cursor** (`editors/vscode-aguard/`).

## Propósito

Los agentes de programación con IA pueden agotar el presupuesto de API en bucles infinitos o sobrescribir y borrar archivos no rastreados antes de ejecutar `git commit`. **`agent-guardrails` (`aguard`)** se ejecuta localmente para imponer **límites estrictos de gasto**, **reversión instantánea más allá de Git**, **auditoría de facturas y canarios** y **gobernanza de equipos privada**, sin enviar prompts, código fuente ni claves API a intermediarios.

## Casos de uso

1. **Detener gasto descontrolado y bucles infinitos:** Protege Claude Code, Codex CLI o scripts con topes por prompt, sesión y día (`exit 42`) además de detección de bucles repetitivos (`exit 43`).
2. **Recuperar archivos no rastreados (`/undo`):** Toma instantáneas CoW antes de cada turno, revisa el `diff` y restaura archivos modificados, eliminados o nuevos de forma segura.
3. **Auditar exportaciones de facturación:** Compara CSV/JSON de proveedores contra tarifas directas en nanodólares (`aguard audit`).
4. **Detectar regresiones de modelos y fallos MCP:** Ejecuta pruebas `aguard canary run` y diagnostica servidores MCP (`aguard mcp probe`) ocultando secretos automáticamente.
5. **Gobernar equipos sin comisión sobre tokens:** Comparte paquetes `.aguard-bundle.yaml` firmados (los límites locales más estrictos siempre prevalecen) y sincroniza opcionalmente solo metadatos hacia el panel de tarifa plana.

## Capturas de pantalla

| Flujo CLI local: instantánea, diff, `/undo --dry-run`, estado DB y sincronización | Panel opcional de gobernanza (tarifa plana, `0%` margen, `0` prompts guardados) |
| :---: | :---: |
| ![Captura del flujo CLI de aguard](docs/screenshots/cli-workflow.png) | ![Captura del panel de gobernanza de equipos de aguard](docs/screenshots/team-dashboard.png) |

## Ejemplos

### 1. Compilar e inicializar (entorno aislado)
```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/aguard ./cmd/aguard
export PATH="$PWD/bin:$PATH"

export AGUARD_HOME=/tmp/aguard-demo
aguard init --with-ignore
aguard doctor
```

### 2. Ejecutar un agente con límites y usar `/undo`
```bash
aguard run --max-prompt-usd 1.00 --max-session-usd 5.00 --max-day-usd 25.00 -- claude

aguard history
aguard diff
aguard undo --dry-run
aguard undo --yes
```

### 3. Configuración reversible y auditorías
```bash
aguard setup claude-code --scope user --dry-run   # redacta secretos en la vista previa
aguard setup claude-code --scope user             # crea copia .aguard.bak
aguard setup codex --shell zsh                    # o bash | powershell
aguard setup cursor --port 18080 --with-task

aguard spend --today
aguard audit --input billing.csv --format markdown --subscription-usd 20
aguard mcp probe --stdio "npx -y @modelcontextprotocol/server-filesystem ." --json
aguard canary run -f examples/aguard-canary.yaml --format table
```

### 4. Políticas, base de datos y sincronización opcional
```bash
aguard policy export -o .aguard-bundle.yaml --include-routing
aguard policy verify -f .aguard-bundle.yaml --sig-file .aguard-bundle.yaml.sig --pubkey <key_id:b64>
aguard policy apply -f .aguard-bundle.yaml --scope repo --verify-sig
aguard db status --json && aguard db verify --json && aguard db backup

# Revisa el JSON exacto (solo metadatos) antes de enviarlo
aguard sync --dry-run --org acme --member dev-alice

go build -o bin/aguard-team-server ./services/team-dashboard/cmd/aguard-team-server
AGUARD_TEAM_TOKEN="demo-token" ./bin/aguard-team-server --addr 127.0.0.1:18400 --org acme
AGUARD_TEAM_TOKEN="demo-token" aguard sync --endpoint http://127.0.0.1:18400/v1/sync --org acme --member dev-alice --token-env AGUARD_TEAM_TOKEN --json
```

### 5. Proxy local independiente y actualización firmada de precios
```bash
aguard proxy start --port 18080
aguard proxy status --json
aguard proxy stop

aguard pricing update --file ./pricing.yaml --verify-sig --sig-file ./pricing.yaml.sig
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

`0` éxito · `1` error de ejecución/firma/aserción · `2` argumento o configuración insegura · `42` límite de gasto alcanzado · `43` bucle detectado

## Limitación conocida

Los clientes cerrados con suscripción integrada que ignoran `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL` y `GEMINI_API_BASE` no pueden medirse de forma transparente sin TLS MITM en kernel (fuera de alcance intencionalmente). Aun así puedes usar `aguard snapshot`/`undo` y `aguard audit`.
