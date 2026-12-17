#!/usr/bin/env bash
# Check actual non-test dependency graphs. Both directions matter here.
set -euo pipefail
cd "$(dirname "$0")/../../.."
graph() { go list -mod=vendor -tags fts5 -deps -f '{{.ImportPath}}' "$@"; }
reject() {
  local name="$1" pattern="$2" target="$3" packages
  if ! packages="$(graph "$target")"; then
    echo "failed to inspect dependencies for $name ($target)" >&2
    exit 1
  fi
  if [[ -z "${packages//[[:space:]]/}" ]]; then
    echo "empty dependency graph for $name ($target)" >&2
    exit 1
  fi
  local status=0
  grep -E "$pattern" <<<"$packages" >&2 || status=$?
  if [ "$status" -eq 0 ]; then
    echo "unexpected dependency in $name" >&2
    exit 1
  elif [ "$status" -ne 1 ]; then
    echo "dependency pattern check failed for $name (grep exit $status)" >&2
    exit 1
  fi
}
reject desktop '/tools/cloudproto(/|$)' .
for cmd in cloudguest cloudseal cloudpublish; do
  reject "$cmd" '^(net/http|crypto/tls)$|tree-sitter|/go-git/|/aws-sdk-go|/fsnotify/|/rhizome/pkg/(app|anchors|embeddings|store|team[^/]*|vault)(/|$)' "./tools/cloudproto/cmd/$cmd"
done
reject projectionwatch '/pkg/app/(bootstrap$|agentchat|answer|mcp|actions|taskdef|viewscript|views|harness)|esbuild|mcp-go' ./tools/cloudproto/cmd/projectionwatch
for pkg in hosted mailbox readerclient readerwire publisher ingress hostweb ghsource warmpool; do
  reject "$pkg" '/rhizome/pkg/|sqlite|/aws-sdk-go|tree-sitter' "./tools/cloudproto/internal/$pkg"
done
reject cloudtrial '/rhizome/pkg/|/aws-sdk-go|tree-sitter|/go-git/' ./tools/cloudproto/cmd/cloudtrial
reject controller '/rhizome/pkg/|/aws-sdk-go|tree-sitter|/go-git/' ./tools/cloudproto/internal/controller
reject cloudapp '/aws-sdk-go|tree-sitter|/go-git/|/rhizome/pkg/(app|embeddings|team[^/]*|store|vault)(/|$)' ./tools/cloudproto/internal/cloudapp
echo 'Desktop, controller, webhook and guest dependency checks passed.'
