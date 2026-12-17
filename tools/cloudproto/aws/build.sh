#!/usr/bin/env bash
# Build reader-only Linux binaries separately from the native publisher.
set -euo pipefail
umask 077
if [[ $# -ne 1 ]]; then
    echo "usage: $0 NEW_DIRECTORY" >&2
    exit 2
fi
mkdir -m 700 "$1"
out="$(cd "$1" && pwd)"
cd "$(dirname "$0")/../../.."
for name in recipient relay; do
    (cd "tools/cloudproto/aws/$name" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -ldflags='-s -w' -o "$out/$name" .)
done
(cd tools/cloudproto/aws/guard_assets && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -tags lambda.norpc -ldflags='-s -w' -o "$out/cleanup-lambda" ./cmd/cleanup-lambda)
(cd tools/cloudproto/aws/direct && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -ldflags='-s -w' -o "$out/hostagent" ./cmd/hostagent)
(cd tools/cloudproto/aws/direct/guestinit && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -ldflags='-s -w' -o "$out/guestinit" .)
CGO_ENABLED=1 go build -mod=vendor -tags fts5 -o "$out/cloudpublish" ./tools/cloudproto/cmd/cloudpublish
CGO_ENABLED=1 go build -mod=vendor -tags fts5 -o "$out/rzm-cli" .
cp "${SSL_CERT_FILE:-/etc/ssl/cert.pem}" "$out/ca-certificates.crt"
tools/cloudproto/cmd/cloudguest/build.sh "$out/cloudguest"
