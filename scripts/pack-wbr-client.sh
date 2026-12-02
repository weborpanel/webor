#!/usr/bin/env bash
# Cross-build the laptop weborc client for macOS, Windows, and Linux.
# Writes archives into dist/upload/downloads/${WEBOR_CHANNEL} when that
# directory exists, otherwise into dist/wbr-client.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VER="${WEBOR_VERSION:-dev}"
VER="${VER#v}"
LDFLAGS="-s -w -X github.com/weborpanel/webor/internal/version.Version=${VER}"

if [[ -n "${WEBOR_CHANNEL:-}" && -d "dist/upload/downloads/${WEBOR_CHANNEL}" ]]; then
  OUT="dist/upload/downloads/${WEBOR_CHANNEL}"
else
  OUT="dist/wbr-client"
  mkdir -p "$OUT"
fi

build_one() {
  local goos="$1" goarch="$2" name="weborc"
  local ext=""
  if [[ "$goos" == "windows" ]]; then
    ext=".exe"
  fi
  local stage
  stage="$(mktemp -d)"
  GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 \
    go build -trimpath -ldflags="$LDFLAGS" -o "${stage}/${name}${ext}" ./cmd/weborc
  local archive="weborc-${goos}-${goarch}"
  if [[ "$goos" == "windows" ]]; then
    (cd "$stage" && zip -q "${ROOT}/${OUT}/${archive}.zip" "${name}${ext}")
  else
    tar -C "$stage" -czf "${ROOT}/${OUT}/${archive}.tar.gz" "${name}${ext}"
  fi
  rm -rf "$stage"
  echo "packed ${archive}"
}

build_one linux amd64
build_one linux arm64
build_one darwin amd64
build_one darwin arm64
build_one windows amd64

(
  cd "$OUT"
  if [[ -f SHA256SUMS ]]; then
    grep -v 'weborc-' SHA256SUMS > SHA256SUMS.tmp || true
    mv SHA256SUMS.tmp SHA256SUMS
  fi
  sha256sum weborc-* | tee -a SHA256SUMS
)
