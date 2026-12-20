#!/usr/bin/env bash
# Run the gateway race tests that reach DynamoDB Local, with synthetic
# credentials. make team-api-check runs vet and every other test.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"
CONTAINER=""
cleanup() {
 if [ -n "$CONTAINER" ]; then docker stop "$CONTAINER" >/dev/null; fi
}
trap cleanup EXIT
if [ -z "${TEAMAPI_DYNAMODB_ENDPOINT:-}" ]; then
 CONTAINER="$(docker run --detach --rm -p 127.0.0.1::8000 amazon/dynamodb-local:3.1.0 -jar DynamoDBLocal.jar -inMemory -sharedDb)"
 TEAMAPI_DYNAMODB_ENDPOINT="http://$(docker port "$CONTAINER" 8000/tcp)"
 export TEAMAPI_DYNAMODB_ENDPOINT
fi
if [[ ! "$TEAMAPI_DYNAMODB_ENDPOINT" =~ ^http://(127\.0\.0\.1|localhost|\[::1\])(:[0-9]+)?/?$ ]]; then
 printf '%s\n' 'TEAMAPI_DYNAMODB_ENDPOINT must be a loopback HTTP DynamoDB Local endpoint' >&2
 exit 2
fi
# Local can take a moment to bind. The Go helper rejects non-loopback URLs
# before creating a table and constructs its own synthetic credential provider.
for _ in {1..60}; do
 if curl --silent --connect-timeout 1 --max-time 2 --output /dev/null "$TEAMAPI_DYNAMODB_ENDPOINT"; then break; fi
 sleep 0.5
done
curl --silent --connect-timeout 1 --max-time 2 --output /dev/null "$TEAMAPI_DYNAMODB_ENDPOINT"
# Every package whose Go files name the Local helper or its endpoint; without
# the endpoint those tests skip, so team-api-check has not run them.
cd services/team-api
packages="$(grep -rlE --include='*.go' 'dynamotest|TEAMAPI_DYNAMODB_ENDPOINT' cmd internal |
  grep -v '^internal/dynamotest/' | xargs -n1 dirname | sort -u | sed 's|^|./|')"
[ -n "$packages" ]
# shellcheck disable=SC2086 # one package per word
GOFLAGS=-mod=mod GOTOOLCHAIN=local go test -race -count=1 -v $packages
