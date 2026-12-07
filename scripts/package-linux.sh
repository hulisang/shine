#!/usr/bin/env bash
set -euo pipefail

# Build Linux tar.gz (for viva/update) and .deb packages via viva package.
# Set FORMAT="tar.gz,deb,rpm" to also build an RPM package when rpmbuild is installed.

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

ARCH="${ARCH:-$(uname -m)}"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported Linux arch: $ARCH" >&2; exit 2 ;;
esac

FORMAT="${FORMAT:-tar.gz,deb}"
OUT="${OUT:-build}"
EXTRA_ARGS=("$@")

mkdir -p "$OUT"
exec go tool viva package \
  --target linux \
  --arch "$ARCH" \
  --format "$FORMAT" \
  --out "$OUT" \
  "${EXTRA_ARGS[@]}"
