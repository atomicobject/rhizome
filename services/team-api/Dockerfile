# syntax=docker/dockerfile:1
# Build from the repository root. CGO keeps SQLite available for local runs;
# musl's static libc lets the deployed image contain only the binary and CAs.
FROM golang:1.27.5-alpine AS build
RUN apk add --no-cache build-base ca-certificates
WORKDIR /src
COPY go.mod go.sum ./
COPY pkg/diagnostics ./pkg/diagnostics
COPY pkg/fileio ./pkg/fileio
COPY pkg/typesafe ./pkg/typesafe
COPY pkg/teamapi/wire ./pkg/teamapi/wire
COPY services/team-api/go.mod services/team-api/go.sum ./services/team-api/
WORKDIR /src/services/team-api
RUN go mod download
# Installed before the source copy so source edits keep this layer cached.
RUN GOBIN=/scan go install golang.org/x/vuln/cmd/govulncheck@v1.9.0
COPY services/team-api ./
ARG VERSION=dev
RUN --mount=type=cache,target=/root/.cache/go-build \
 CGO_ENABLED=1 go build -trimpath -ldflags="-s -w -linkmode external -extldflags '-static' -X main.version=${VERSION}" -o /out/team-api ./cmd/team-api \
 && mkdir -p /out/data /out/tmp
# ECR cannot scan this scratch image. Check the actual binary before packaging.
ARG SCAN_CACHE_BUST=0
RUN /scan/govulncheck -mode binary /out/team-api
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=build /out/team-api /team-api
COPY --from=build --chown=65532:65532 /out/data /data
COPY --from=build --chown=65532:65532 /out/tmp /tmp
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/team-api"]
CMD ["serve"]
