#!/usr/bin/env bash
# Check actual non-test dependency graphs. Both directions matter here.
set -euo pipefail
cd "$(dirname "$0")/../../.."
graph() { go list -mod=vendor -tags fts5 -deps -f '{{.ImportPath}}' "$@"; }
reject() {
  local name="$1" pattern="$2" packages="$3"
  if grep -E "$pattern" <<<"$packages" >&2; then
    echo "unexpected dependency in $name" >&2
    exit 1
  fi
}
reject desktop '/tools/cloudproto(/|$)' "$(graph .)"
for cmd in cloudguest cloudseal cloudpublish; do
  reject "$cmd" '^(net/http|crypto/tls)$|tree-sitter|/go-git/|/aws-sdk-go|/fsnotify/|/rhizome/pkg/(app|anchors|embeddings|store|team[^/]*|vault)(/|$)' "$(graph "./tools/cloudproto/cmd/$cmd")"
done
reject projectionwatch '/pkg/app/(bootstrap$|agentchat|answer|mcp|actions|taskdef|viewscript|views|harness)|esbuild|mcp-go' "$(graph ./tools/cloudproto/cmd/projectionwatch)"
for pkg in hosted mailbox readerclient readerwire publisher ingress hostweb ghsource warmpool; do
  reject "$pkg" '/rhizome/pkg/|sqlite|/aws-sdk-go|tree-sitter' "$(graph "./tools/cloudproto/internal/$pkg")"
done
reject cloudtrial '/rhizome/pkg/|/aws-sdk-go|tree-sitter|/go-git/' "$(graph ./tools/cloudproto/cmd/cloudtrial)"
reject controller '/rhizome/pkg/|/aws-sdk-go|tree-sitter|/go-git/' "$(graph ./tools/cloudproto/internal/controller)"
echo 'Desktop, controller, webhook and guest dependency checks passed.'
