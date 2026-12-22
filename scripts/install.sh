#!/bin/sh
set -eu

REPO="qjx12388/agent-guardrails"
INSTALL_DIR="${AGUARD_INSTALL_DIR:-$HOME/.local/bin}"
VERSION="${AGUARD_VERSION:-latest}"
BASE_URL="${AGUARD_RELEASE_BASE_URL:-}"

usage() {
  cat <<EOF
Usage: install.sh [--version <tag>] [--install-dir <dir>] [--base-url <url>]

Downloads aguard tarball + SHA256SUMS, verifies SHA-256 checksum BEFORE
installing into <dir> (default: ~/.local/bin, no sudo required), and aborts
cleanly on any checksum mismatch.
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      VERSION="$2"
      shift 2
      ;;
    --install-dir)
      INSTALL_DIR="$2"
      shift 2
      ;;
    --base-url)
      BASE_URL="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "install.sh: unknown option: $1" >&2
      exit 2
      ;;
  esac
done

detect_os() {
  case "$(uname -s)" in
    Darwin) echo "darwin" ;;
    Linux) echo "linux" ;;
    *)
      echo "install.sh: unsupported OS $(uname -s)" >&2
      exit 1
      ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    arm64|aarch64) echo "arm64" ;;
    x86_64|amd64) echo "amd64" ;;
    *)
      echo "install.sh: unsupported architecture $(uname -m)" >&2
      exit 1
      ;;
  esac
}

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    echo "install.sh: neither sha256sum nor shasum found" >&2
    exit 1
  fi
}

fetch() {
  url="$1"
  out="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL "$url" -o "$out"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$out" "$url"
  else
    echo "install.sh: neither curl nor wget found" >&2
    exit 1
  fi
}

OS="$(detect_os)"
ARCH="$(detect_arch)"

if [ -z "$BASE_URL" ]; then
  if [ "$VERSION" = "latest" ]; then
    BASE_URL="https://github.com/${REPO}/releases/latest/download"
    ARCHIVE_VER=""
  else
    VER_NO_V="${VERSION#v}"
    BASE_URL="https://github.com/${REPO}/releases/download/v${VER_NO_V}"
    ARCHIVE_VER="$VER_NO_V"
  fi
else
  BASE_URL="${BASE_URL%/}"
  ARCHIVE_VER="${VERSION#v}"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT INT TERM

SUMS_FILE="${TMP_DIR}/SHA256SUMS"
fetch "${BASE_URL}/SHA256SUMS" "$SUMS_FILE"

if [ -n "$ARCHIVE_VER" ] && [ "$VERSION" != "latest" ]; then
  ARCHIVE_NAME="aguard_${ARCHIVE_VER}_${OS}_${ARCH}.tar.gz"
else
  ARCHIVE_NAME="$(awk -v pat="_${OS}_${ARCH}\\.tar\\.gz$" '$2 ~ pat {print $2; exit}' "$SUMS_FILE")"
fi

if [ -z "$ARCHIVE_NAME" ]; then
  echo "install.sh: could not locate ${OS}/${ARCH} archive in SHA256SUMS" >&2
  exit 1
fi

EXPECTED_SHA="$(awk -v name="$ARCHIVE_NAME" '$2 == name || $2 == ("*" name) {print $1; exit}' "$SUMS_FILE")"
if [ -z "$EXPECTED_SHA" ]; then
  echo "install.sh: checksum entry missing for ${ARCHIVE_NAME} in SHA256SUMS" >&2
  exit 1
fi

ARCHIVE_PATH="${TMP_DIR}/${ARCHIVE_NAME}"
fetch "${BASE_URL}/${ARCHIVE_NAME}" "$ARCHIVE_PATH"

ACTUAL_SHA="$(sha256_file "$ARCHIVE_PATH")"
if [ "$ACTUAL_SHA" != "$EXPECTED_SHA" ]; then
  echo "install.sh: SHA-256 mismatch for ${ARCHIVE_NAME}" >&2
  echo "  expected: ${EXPECTED_SHA}" >&2
  echo "  actual  : ${ACTUAL_SHA}" >&2
  exit 1
fi

mkdir -p "$INSTALL_DIR"
tar -xzf "$ARCHIVE_PATH" -C "$TMP_DIR"
if [ ! -f "${TMP_DIR}/aguard" ]; then
  echo "install.sh: aguard binary not found inside ${ARCHIVE_NAME}" >&2
  exit 1
fi

cp "${TMP_DIR}/aguard" "${INSTALL_DIR}/aguard"
chmod 0755 "${INSTALL_DIR}/aguard"

echo "Installed aguard to ${INSTALL_DIR}/aguard (SHA-256 verified: ${ACTUAL_SHA})"
case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *) echo "Note: add ${INSTALL_DIR} to your PATH if not already present." ;;
esac
