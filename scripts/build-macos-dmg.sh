#!/usr/bin/env bash
set -euo pipefail

# Builds a compressed UDZO macOS .dmg bundling AgentGuardrails.app + static
# `aguard` CLI binary, and enforces the <= 20 MiB size budget.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
MAX_DMG_BYTES=$((20 * 1024 * 1024))

VERSION="1.1.0"
TARGET=""
GOARCH=""
SKIP_BUILD=0
OUTPUT_DMG=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version)
      VERSION="$2"
      shift 2
      ;;
    --target)
      TARGET="$2"
      shift 2
      ;;
    --goarch)
      GOARCH="$2"
      shift 2
      ;;
    --skip-build)
      SKIP_BUILD=1
      shift
      ;;
    --output)
      OUTPUT_DMG="$2"
      shift 2
      ;;
    -h|--help)
      echo "Usage: $0 [--version 1.1.0] [--target rust-triple] [--goarch arm64|amd64] [--skip-build] [--output path.dmg]"
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 2
      ;;
  esac
done

ARCH="$(uname -m)"
if [[ -z "$GOARCH" ]]; then
  case "$ARCH" in
    arm64|aarch64) GOARCH="arm64" ;;
    x86_64|amd64) GOARCH="amd64" ;;
    *) GOARCH="$ARCH" ;;
  esac
fi
if [[ -z "$OUTPUT_DMG" ]]; then
  OUTPUT_DMG="$REPO_ROOT/AgentGuardrails-${VERSION}-${ARCH}.dmg"
fi

if [[ "$SKIP_BUILD" -eq 0 ]]; then
  mkdir -p "$REPO_ROOT/bin"
  (cd "$REPO_ROOT" && CGO_ENABLED=0 GOOS=darwin GOARCH="$GOARCH" go build -ldflags="-s -w -X main.version=${VERSION}" -o bin/aguard ./cmd/aguard)
  (cd "$REPO_ROOT/apps/desktop" && npm run check-i18n && npm run build)
  if [[ -n "$TARGET" ]]; then
    cargo build --release --manifest-path "$REPO_ROOT/apps/desktop/src-tauri/Cargo.toml" --target "$TARGET"
  else
    cargo build --release --manifest-path "$REPO_ROOT/apps/desktop/src-tauri/Cargo.toml"
  fi
fi

AGUARD_BIN="$REPO_ROOT/bin/aguard"
if [[ -n "$TARGET" ]]; then
  TAURI_BIN="$REPO_ROOT/apps/desktop/src-tauri/target/$TARGET/release/agent-guardrails-desktop"
else
  TAURI_BIN="$REPO_ROOT/apps/desktop/src-tauri/target/release/agent-guardrails-desktop"
fi
for bin in "$AGUARD_BIN" "$TAURI_BIN"; do
  if [[ ! -f "$bin" ]]; then
    echo "ERROR: Missing compiled binary: $bin" >&2
    exit 1
  fi
done
if strings "$TAURI_BIN" | grep -q "http://localhost:1430"; then
  echo "ERROR: $TAURI_BIN was built in dev mode (missing tauri/custom-protocol)!" >&2
  exit 1
fi

STAGE_DIR="$(mktemp -d "${TMPDIR:-/tmp}/aguard-dmg-stage.XXXXXX")"
trap 'rm -rf "$STAGE_DIR"' EXIT

APP_DIR="$STAGE_DIR/AgentGuardrails.app"
mkdir -p "$APP_DIR/Contents/MacOS" "$APP_DIR/Contents/Resources"

cp "$TAURI_BIN" "$APP_DIR/Contents/MacOS/AgentGuardrails"
cp "$AGUARD_BIN" "$APP_DIR/Contents/MacOS/aguard"
chmod +x "$APP_DIR/Contents/MacOS/AgentGuardrails" "$APP_DIR/Contents/MacOS/aguard"

if [[ -f "$REPO_ROOT/apps/desktop/src-tauri/icons/icon.icns" ]]; then
  cp "$REPO_ROOT/apps/desktop/src-tauri/icons/icon.icns" "$APP_DIR/Contents/Resources/icon.icns"
fi

cat > "$APP_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>AgentGuardrails</string>
  <key>CFBundleDisplayName</key>
  <string>AgentGuardrails</string>
  <key>CFBundleIdentifier</key>
  <string>dev.agentguardrails.app</string>
  <key>CFBundleVersion</key>
  <string>${VERSION}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VERSION}</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleExecutable</key>
  <string>AgentGuardrails</string>
  <key>CFBundleIconFile</key>
  <string>icon.icns</string>
  <key>LSMinimumSystemVersion</key>
  <string>13.0</string>
  <key>LSUIElement</key>
  <false/>
</dict>
</plist>
EOF

SIGN_ID="${APPLE_DEVELOPER_ID:--}"
codesign --force --options runtime --sign "$SIGN_ID" "$APP_DIR/Contents/MacOS/aguard"
codesign --force --options runtime --sign "$SIGN_ID" "$APP_DIR/Contents/MacOS/AgentGuardrails"
codesign --force --options runtime --sign "$SIGN_ID" "$APP_DIR"

ln -s /Applications "$STAGE_DIR/Applications"

rm -f "$OUTPUT_DMG"
mkdir -p "$(dirname "$OUTPUT_DMG")"
hdiutil create \
  -volname "AgentGuardrails" \
  -srcfolder "$STAGE_DIR" \
  -ov \
  -format UDZO \
  -imagekey zlib-level=9 \
  "$OUTPUT_DMG" >/dev/null

DMG_BYTES=$(stat -f%z "$OUTPUT_DMG")
DMG_MIB=$(awk "BEGIN { printf \"%.2f\", $DMG_BYTES / 1048576 }")
echo "Built $OUTPUT_DMG: ${DMG_BYTES} bytes (${DMG_MIB} MiB)"

if [[ "$DMG_BYTES" -gt "$MAX_DMG_BYTES" ]]; then
  echo "ERROR: DMG exceeds 20 MiB budget (${DMG_BYTES} > ${MAX_DMG_BYTES})!" >&2
  exit 1
fi
echo "OK: DMG is within <= 20 MiB budget."
