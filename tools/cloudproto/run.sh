#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
mode=${1:-smoke}
case "$mode" in
  smoke|bench) ;;
  *) echo "usage: tools/cloudproto/run.sh [smoke|bench]" >&2; exit 2 ;;
esac
umask 077
work=$(mktemp -d "${TMPDIR:-/tmp}/cloudproto.XXXXXXXX")
tag="rhizome-cloudproto-$(basename "$work" | tr '[:upper:]' '[:lower:]')"
cleanup() {
  docker image rm "$tag:auth" "$tag:allow" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
go version
docker version --format 'docker={{.Server.Version}}'
CGO_ENABLED=1 go build -mod=vendor -tags fts5 -o "$work/rzm" .
CGO_ENABLED=1 go build -mod=vendor -tags fts5 -o "$work/runner" ./tools/cloudproto
(cd tools/cloudproto/s3helper && go build -mod=readonly -o "$work/s3" .)
bash tools/cloudproto/build-auth.sh "$tag:auth" "$tag:allow"
uptime
"$work/runner" "$mode" "$work/rzm" "$work/s3" "$tag:auth" "$tag:allow"
