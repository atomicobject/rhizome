#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
container="$(docker run --pull=never --detach --rm -p 127.0.0.1::8000 amazon/dynamodb-local:3.1.0 -jar DynamoDBLocal.jar -inMemory -sharedDb)"
trap 'docker stop "$container" >/dev/null' EXIT
export MODELBROKER_DYNAMODB_ENDPOINT="http://$(docker port "$container" 8000/tcp)"
for _ in {1..60}; do
  if curl --noproxy "*" -s --max-time 2 -o /dev/null "$MODELBROKER_DYNAMODB_ENDPOINT"; then break; fi
  sleep 0.5
done
GOPROXY=off go test -count=1 -race ./...
