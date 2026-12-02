#!/usr/bin/env bash
# Install the laptop wbr client. The panel URL is not read from a repository.
# Usage:
#   curl -fsSL https://webor.dev/install-wbr | bash
#   curl -fsSL https://webor.dev/install-wbr | bash -s -- --channel beta
set -euo pipefail

CHANNEL="${WEBOR_CHANNEL:-stable}"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --channel) CHANNEL="$2"; shift 2 ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
done

os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "unsupported architecture: $arch" >&2; exit 2 ;;
esac
case "$os" in
  linux|darwin) ;;
  *) echo "unsupported OS: $os (Windows: download wbr-windows-amd64.zip from the release)" >&2; exit 2 ;;
esac

base="https://github.com/weborpanel/webor/releases/download/${CHANNEL}"
archive="wbr-${os}-${arch}.tar.gz"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
curl -fsSL "${base}/${archive}" -o "${tmp}/${archive}"
tar -C "$tmp" -xzf "${tmp}/${archive}"

dest="${HOME}/.local/bin"
mkdir -p "$dest"
install -m 0755 "${tmp}/wbr" "${dest}/wbr"
echo "installed ${dest}/wbr"
echo "log in with: wbr login https://panel.example.com"
