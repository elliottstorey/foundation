#!/bin/sh
set -eu

REPO="elliottstorey/foundation"
BIN_DIR="/usr/local/bin"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
RAW_ARCH="$(uname -m)"

case "$OS" in
    linux|darwin) ;;
    *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac

case "$RAW_ARCH" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) echo "Unsupported architecture: $RAW_ARCH" >&2; exit 1 ;;
esac

ASSET="foundation-${OS}-${ARCH}"
URL="https://github.com/${REPO}/releases/latest/download/${ASSET}"

TMP_FILE="$(mktemp)"
trap 'rm -f "$TMP_FILE"' EXIT

echo "Downloading ${ASSET}..."
curl -fsSL "$URL" -o "$TMP_FILE"
chmod +x "$TMP_FILE"

if [ -w "$BIN_DIR" ]; then
    mv "$TMP_FILE" "${BIN_DIR}/foundation"
else
    sudo mv "$TMP_FILE" "${BIN_DIR}/foundation"
fi

echo "Installed foundation to ${BIN_DIR}/foundation"
echo "Run 'foundation init -s user@host' to bootstrap a VPS."
