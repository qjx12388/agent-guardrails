# AgentGuardrails Desktop — Design System (`Precision Telemetry Atelier`)

## Aesthetic Direction
Aerospace instrument console for local-first AI coding-agent safety. Calm, razor-sharp, high-trust telemetry designed for engineers who inspect live spend caps, proxy routes, redacted config diffs, and instant Copy-on-Write `/undo` checkpoints.

## Strict Anti-Slop Bans
- NEVER use Inter, Roboto, or Arial as the primary display/UI font.
- NEVER use pure black `#000000` or pure white glow halos.
- NEVER use purple, violet, indigo, or neon cyberpunk gradients.
- NEVER use emojis as UI icons; use crisp 1.5px stroke monochrome SVG icons only.
- NEVER build generic 3-equal-card hero rows; favor asymmetric telemetry grids and structured data tables.
- Keep ONE primary accent color (`Signal Emerald`) across the entire interface.

## Color Tokens

### Dark Mode (Default)
- Canvas Background: `#0E1116` (deep slate graphite)
- Panel Surface: `#151A22` (instrument panel)
- Elevated Surface / Drawer: `#1C232E` (popovers, modals, diff drawer)
- Subtle Row Hover: `#212936`
- Hairline Border: `#263041`
- Strong Border / Focus Divider: `#344259`
- Text Primary: `#F1F5F9`
- Text Secondary: `#CBD5E1`
- Text Muted: `#94A3B8`
- Primary Accent (Signal Emerald): `#10B981` (hover `#34D399`, soft tint `rgba(16, 185, 129, 0.14)`)
- Semantic Warning (Cap Alert Amber): `#D97706` (soft tint `rgba(217, 119, 6, 0.14)`)
- Semantic Danger (Blocked / HTTP 429 Crimson): `#DC2626` (soft tint `rgba(220, 38, 38, 0.14)`)

### Light Mode
- Canvas Background: `#F7F8FA`
- Panel Surface: `#FFFFFF`
- Elevated Surface / Drawer: `#EEF1F6`
- Subtle Row Hover: `#F1F4F9`
- Hairline Border: `#D8E0EA`
- Strong Border: `#BAC6D6`
- Text Primary: `#0F172A`
- Text Secondary: `#334155`
- Text Muted: `#475569`
- Primary Accent (Signal Emerald): `#059669` (hover `#047857`, soft tint `rgba(5, 150, 105, 0.10)`)
- Semantic Warning (Amber): `#B45309`
- Semantic Danger (Crimson): `#B91C1C`

## Typography
- Primary UI Font: `Plus Jakarta Sans`, sans-serif (bundled local variable `.woff2`, zero CDN requests)
- Monospace Data Font: `JetBrains Mono`, ui-monospace, monospace (bundled local variable `.woff2`, `font-variant-numeric: tabular-nums`)
- Scale:
  - Page Title: `22px` / `650` / `-0.02em`
  - Section Heading: `14px` / `600` / `-0.01em`
  - KPI Hero Number: `28px` / `650` / `tabular-nums` (monospace)
  - Body Copy: `13px` / `450` / `1.45`
  - Meta / Label / Path: `11.5px` / `500` / uppercase section eyebrow `0.06em`
  - Unified Diff Code: `12px` / `400` / `1.55` monospace

## Geometry, Spacing & Elevation
- Base Unit: `4px` (`8px` tight, `12px` control gap, `16px` card padding, `20px` grid gutter, `24px` page inset)
- Sidebar Width: `224px` fixed left navigation rail
- Top Status Bar Height: `56px`
- Radii:
  - Cards & Panels: `10px`
  - Buttons & Inputs: `8px`
  - Badges & Status Chips: `6px`
  - Pill Toggle Track: `999px`
- Elevation: Flat `1px` crisp hairline borders; only slide-over diff drawers and modal overlays use a soft ambient shadow (`0 18px 40px rgba(8, 11, 16, 0.45)`).

## Core Components
- **Navigation Rail**: Active route marked with a crisp `2px` Signal Emerald left indicator and subtle tinted background.
- **Harness Detection Card**: Displays harness name, category eyebrow, installed/configured status chip, monospace binary & config path, integration mode tag, `Preview Diff` secondary button, and `Configure` / `Revert` action.
- **Redacted Diff Preview Drawer**: Right-side 520px slide-over showing a security banner (`Secrets Redacted · .aguard.bak Backup`), color-coded `+` emerald / `-` crimson unified diff lines, and primary `Apply Changes` button.
- **Spend Gauges**: Flat horizontal progress tracks (`6px` height) with tabular USD values (`$1.42 / $10.00`), shifting emerald -> amber (`>= 80%`) -> crimson (`>= 100%`).
- **Accessibility**: Minimum `4.5:1` contrast on text, visible `2px` Signal Emerald focus ring (`outline-offset: 2px`), full keyboard navigation, `prefers-reduced-motion` support.

## Multi-Theme Modes (5 Modes)
1. **Follow System (`system`)**: Automatically tracks OS `prefers-color-scheme` (`dark` / `light`) via live `matchMedia` listener.
2. **Telemetry Dark (`dark`, default)**: Canvas `#0E1116` · Panel `#151A22` · Elevated `#1C232E` · Accent `#10B981` (Signal Emerald).
3. **Studio Light (`light`)**: Canvas `#F7F8FA` · Panel `#FFFFFF` · Elevated `#EEF1F6` · Accent `#059669`.
4. **Amber Console (`amber-console`)**: Aerospace phosphor console — Canvas `#13110E` · Panel `#1B1814` · Elevated `#24201A` · Border `#3A3327` · Text `#F5EFE4` · Accent `#F59E0B` · Warn `#FB923C` · Danger `#F87171`.
5. **High Contrast (`high-contrast`)**: WCAG AAA low-vision telemetry — Canvas `#080B10` · Panel `#10151F` · Elevated `#182030` · Border `#475569` / `#94A3B8` · Text `#FFFFFF` · Accent `#34D399` · Warn `#FBBF24` · Danger `#FCA5A5`.
