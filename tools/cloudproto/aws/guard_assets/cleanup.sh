#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [[ $# -lt 1 ]]; then
  echo "Usage: $0 --run rzm-<12-lower-hex> --account <12-digit-account> [--inventory-only] [--keep-guard]" >&2
  exit 2
fi

export AWS_REGION="us-east-1"
export AWS_DEFAULT_REGION="us-east-1"

cd "$SCRIPT_DIR"
exec go run -mod=readonly ./cmd/guard-cleanup "$@"
