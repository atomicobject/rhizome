#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../../.."
case "${1:-test}" in
  test|bench) ;;
  *) echo 'usage: run-local.sh [test|bench]' >&2; exit 2 ;;
esac
work="$(mktemp -d "${TMPDIR:-/tmp}/rhizome-local.XXXXXXXX")"
tag="rzm-guest-test:$(basename "$work" | tr '[:upper:]' '[:lower:]')"
cleanup() {
  if docker image inspect "$tag" >/dev/null 2>&1; then
    docker image rm "$tag" >/dev/null
  fi
  rm -rf "$work"
}
trap cleanup EXIT
export AWS_EC2_METADATA_DISABLED=true CGO_ENABLED=1
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_PROFILE AWS_SESSION_TOKEN
export AWS_CONFIG_FILE=/dev/null AWS_SHARED_CREDENTIALS_FILE=/dev/null
go build -mod=vendor -tags fts5 -o "$work/rzm-cli" .
for cmd in cloudseal cloudpublish projectionwatch; do
  go build -mod=vendor -tags fts5 -o "$work/$cmd" "./tools/cloudproto/cmd/$cmd"
done
(cd tools/cloudproto/aws/relay && go build -mod=readonly -o "$work/relay" .)
mkdir "$work/image"
tools/cloudproto/cmd/cloudguest/build.sh --test-recipient "$work/image/recipient" "$work/image/cloudguest"
cat >"$work/image/Dockerfile" <<'EOF'
FROM scratch
COPY --chmod=0555 cloudguest recipient /
USER 65532:65532
ENTRYPOINT ["/cloudguest"]
EOF
docker build --platform linux/arm64 --pull=false -q -t "$tag" "$work/image" >&2
cd tools/cloudproto/aws
uv run --no-project --python 3.12 --with-requirements requirements.txt python -B local_trial.py "${1:-test}" "$work" "$tag"
