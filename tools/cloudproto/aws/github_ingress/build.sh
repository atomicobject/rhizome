#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "usage: $0 <output-zip> [arm64|x86_64]" >&2
  exit 2
fi

out_zip="$1"
arch="${2:-arm64}"

case "$arch" in
  arm64)
    goarch="arm64"
    ;;
  x86_64|amd64)
    arch="x86_64"
    goarch="amd64"
    ;;
  *)
    echo "unsupported Lambda architecture: $arch" >&2
    exit 2
    ;;
esac

if [[ "$out_zip" != /* ]]; then
  out_zip="$(pwd)/$out_zip"
fi

script_dir="$(cd "$(dirname "$0")" && pwd)"
tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

(
  cd "$script_dir"
  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
    go build -mod=readonly -trimpath -tags lambda.norpc -ldflags="-s -w" \
    -o "$tmp_dir/bootstrap" .
  chmod 0755 "$tmp_dir/bootstrap"
  go run -mod=readonly ./cmd/zipbootstrap "$tmp_dir/bootstrap" "$out_zip"
)

if command -v shasum >/dev/null 2>&1; then
  digest="$(shasum -a 256 "$out_zip" | awk '{print $1}')"
elif command -v sha256sum >/dev/null 2>&1; then
  digest="$(sha256sum "$out_zip" | awk '{print $1}')"
else
  digest="unavailable"
fi

printf 'built=%s arch=%s sha256=%s\n' "$out_zip" "$arch" "$digest"
