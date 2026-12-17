#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 ]]; then
  echo "usage: $0 <normal-image-tag> <always-allow-image-tag>" >&2
  exit 2
fi

normal_tag="$1"
always_allow_tag="$2"

validate_tag() {
  local tag="$1"
  if [[ -z "$tag" || "$tag" == -* || "$tag" =~ [[:space:]] ]]; then
    echo "invalid Docker image tag: $tag" >&2
    exit 2
  fi
}

validate_tag "$normal_tag"
validate_tag "$always_allow_tag"

if [[ "$normal_tag" == "$always_allow_tag" ]]; then
  echo "normal and always-allow image tags must be distinct" >&2
  exit 2
fi

if [[ ! -f "go.mod" || ! -d "tools/cloudproto/cmd/authorizer" ]]; then
  echo "must run from repository root containing go.mod and tools/cloudproto/cmd/authorizer" >&2
  exit 2
fi

docker_arch="$(docker info --format '{{.Architecture}}')"
case "$docker_arch" in
  aarch64|arm64)
    goarch="arm64"
    ;;
  x86_64|amd64)
    goarch="amd64"
    ;;
  *)
    echo "unsupported Docker daemon architecture: $docker_arch" >&2
    exit 1
    ;;
esac

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

build_image() {
  local name="$1"
  local tag="$2"
  local build_tags="$3"
  local ctx_dir="$tmp_dir/$name"
  mkdir -p "$ctx_dir"

  local go_args=(-mod=vendor -trimpath -ldflags="-s -w")
  if [[ -n "$build_tags" ]]; then
    go_args+=(-tags "$build_tags")
  fi

  CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" \
    go build "${go_args[@]}" -o "$ctx_dir/authorizer" ./tools/cloudproto/cmd/authorizer
  chmod 0555 "$ctx_dir/authorizer"

  cat > "$ctx_dir/Dockerfile" <<'EOF'
FROM scratch
COPY --chown=0:0 --chmod=0555 authorizer /authorizer
ENV PATH=""
USER 65532:65532
WORKDIR /empty
ENTRYPOINT ["/authorizer"]
EOF

  docker build --platform "linux/$goarch" --pull=false -q -t "$tag" "$ctx_dir" >/dev/null
}

build_image "normal" "$normal_tag" ""
build_image "always-allow" "$always_allow_tag" "cloudproto_always_allow"

printf 'built normal=%s always-allow=%s platform=linux/%s\n' "$normal_tag" "$always_allow_tag" "$goarch"
