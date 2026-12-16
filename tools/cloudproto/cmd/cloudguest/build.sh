#!/usr/bin/env bash
set -euo pipefail

BUILDER_IMAGE="rhizome-cloudproto-guest-builder:go1.27.5-alpine"
BASE_IMAGE="golang:1.27.5-alpine"
TEST_RECIPIENT_OUT=""

usage() {
  echo "usage: $0 [--test-recipient PATH] <output-cloudguest-path>" >&2
  exit 2
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --test-recipient)
      [[ $# -ge 2 ]] || usage
      TEST_RECIPIENT_OUT="$2"
      shift 2
      ;;
    -h|--help)
      usage
      ;;
    -*)
      usage
      ;;
    *)
      break
      ;;
  esac
done

[[ $# -eq 1 ]] || usage
GUEST_OUT="$1"
[[ -n "$GUEST_OUT" ]] || usage

if [[ ! -f "go.mod" || ! -d "tools/cloudproto/cmd/cloudguest" ]]; then
  echo "must run from repository root containing go.mod and tools/cloudproto/cmd/cloudguest" >&2
  exit 2
fi

REPO_ROOT="$(pwd)"
GUEST_OUT_DIR="$(cd "$(dirname "$GUEST_OUT")" 2>/dev/null && pwd || (mkdir -p "$(dirname "$GUEST_OUT")" && cd "$(dirname "$GUEST_OUT")" && pwd))"
GUEST_OUT_NAME="$(basename "$GUEST_OUT")"

if ! docker image inspect "$BUILDER_IMAGE" >/dev/null 2>&1; then
  builder_ctx="$(mktemp -d)"
  trap 'rm -rf "$builder_ctx"' EXIT
  cat > "$builder_ctx/Dockerfile" <<EOF
FROM ${BASE_IMAGE}
RUN apk add --no-cache build-base binutils
EOF
  docker build --platform linux/arm64 -q -t "$BUILDER_IMAGE" "$builder_ctx" >/dev/null
  rm -rf "$builder_ctx"
  trap - EXIT
fi

staging_dir="$(mktemp -d)"
trap 'rm -rf "$staging_dir"' EXIT

build_cmd='
set -euo pipefail
cd /src
# Vendored sqlite-vec.c references BSD u_int*_t aliases without including <sys/types.h> on musl.
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 \
  CGO_CFLAGS="-Du_int8_t=uint8_t -Du_int16_t=uint16_t -Du_int64_t=uint64_t" \
  go build -mod=vendor -tags fts5 -trimpath \
  -ldflags="-s -w -linkmode external -extldflags -static" \
  -o /out/cloudguest ./tools/cloudproto/cmd/cloudguest
chmod 0555 /out/cloudguest
readelf -h /out/cloudguest | grep -q "AArch64"
if readelf -l /out/cloudguest | grep -q "INTERP"; then
  echo "cloudguest binary is dynamically linked" >&2
  exit 1
fi
'

if [[ -n "$TEST_RECIPIENT_OUT" ]]; then
  build_cmd+='
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  go build -mod=vendor -tags cloudproto_test_recipient -trimpath \
  -ldflags="-s -w" \
  -o /out/testrecipient ./tools/cloudproto/cmd/cloudguest/testrecipient
chmod 0555 /out/testrecipient
readelf -h /out/testrecipient | grep -q "AArch64"
if readelf -l /out/testrecipient | grep -q "INTERP"; then
  echo "testrecipient binary is dynamically linked" >&2
  exit 1
fi
'
fi

docker run --rm --platform linux/arm64 \
  -v "${REPO_ROOT}:/src:ro" \
  -v "${staging_dir}:/out" \
  -e GOCACHE=/tmp/gocache \
  -e HOME=/tmp \
  "$BUILDER_IMAGE" \
  sh -c "$build_cmd"

cp "${staging_dir}/cloudguest" "${GUEST_OUT_DIR}/${GUEST_OUT_NAME}"
chmod 0555 "${GUEST_OUT_DIR}/${GUEST_OUT_NAME}"

if [[ -n "$TEST_RECIPIENT_OUT" ]]; then
  REC_OUT_DIR="$(cd "$(dirname "$TEST_RECIPIENT_OUT")" 2>/dev/null && pwd || (mkdir -p "$(dirname "$TEST_RECIPIENT_OUT")" && cd "$(dirname "$TEST_RECIPIENT_OUT")" && pwd))"
  REC_OUT_NAME="$(basename "$TEST_RECIPIENT_OUT")"
  cp "${staging_dir}/testrecipient" "${REC_OUT_DIR}/${REC_OUT_NAME}"
  chmod 0555 "${REC_OUT_DIR}/${REC_OUT_NAME}"
fi
