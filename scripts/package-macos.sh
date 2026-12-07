#!/usr/bin/env bash
set -euo pipefail

# Build macOS .app, .zip (for viva/update), and .dmg packages via viva package.
# Signing and notarization are picked up automatically from Viva's standard env vars:
#   APPLE_SIGNING_IDENTITY / APPLE_CERTIFICATE + APPLE_CERTIFICATE_PASSWORD
#   APPLE_NOTARY_PROFILE / APPLE_API_KEY + APPLE_API_KEY_ID + APPLE_API_ISSUER
# Pass --no-sign for unsigned local smoke builds.

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

ARCH="${ARCH:-$(uname -m)}"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported macOS arch: $ARCH" >&2; exit 2 ;;
esac

FORMAT="${FORMAT:-app,zip,dmg}"
OUT="${OUT:-build}"
APP_OUT="$OUT"
case "$APP_OUT" in
  *.app) mkdir -p "$(dirname -- "$APP_OUT")" ;;
  *) mkdir -p "$APP_OUT"; APP_OUT="${APP_OUT%/}/Shine.app" ;;
esac
EXTRA_ARGS=("$@")

exec go tool viva package \
  --target darwin \
  --arch "$ARCH" \
  --format "$FORMAT" \
  --out "$APP_OUT" \
  ${EXTRA_ARGS[@]+"${EXTRA_ARGS[@]}"}
