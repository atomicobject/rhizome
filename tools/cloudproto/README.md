# Rhizome Cloud local prototype

For the separate [AO hosted reader and opt-in chat](aws/cloudserver/README.md), use its own build and security guide.

Run this experiment on macOS or Linux with Docker, Bash, Go matching the repository, and a C compiler. It uses synthetic Markdown only. Keep the Docker daemon and host trusted. The harness has no production mode.

From the repository root, run one of these commands.

```sh
tools/cloudproto/run.sh smoke
tools/cloudproto/run.sh bench
```

The first run needs network access for build dependencies and container images. The smoke test builds a CLI from this checkout, indexes two generated vaults with colliding paths, publishes encrypted revisions to AWS Emulator and retrieves the original note through a loopback search and read. It also exercises a hostile authorizer, a revision change and revocation. A successful run exits zero. The benchmark runs the smoke test first. Discard all output from a failed run.

## What the measurements mean

- **Cold** starts with a running emulator and prebuilt images. The timer starts before launching the reader process and ends when the runner receives confirmation of the expected hit. The reader starts a dedicated authorization container. The fetch includes the SDK helper, emulator and transfer through a private pipe. Reader RSS excludes the publisher, Docker and the emulator. The OS page cache stays intact. Each reader issues its own opaque IDs. The runner verifies the first hit against the fixture bytes before accepting a trial. An ID from an evicted reader returns HTTP 409, even for the same revision. Search again to get a new ID.
- **Warm** compares direct storage calls against requests over loopback HTTP. HTTP includes serialization, queueing and one helper decision per request. The two paths use the same query and note mix. Each series discards eight warmup operations, then measures 100. The order alternates across five fresh processes at concurrency one and four. Per-run and pooled percentiles use nearest ranks. All timed calls must return the expected note identity or exact bytes.
- The data sets contain 16 and 4,000 notes. Every fourth search uses a multi-hit term and verifies the ordered IDs. The other searches use unique lexical terms. With four clients, serial authorization can pace concurrent database calls differently than the direct path. Compare end-to-end latency and the measured queue and pipe times separately. A difference between percentiles cannot isolate helper cost. They do not model semantic search, production traffic, network storage or AWS authorization latency. The 1 s cold median and 150 ms warm search p95 are local investigation thresholds.

## Trust and lifecycle

The runner alone selects an object and passes its key to the fresh reader over a pipe. The S3 adapter only sees ciphertext and opaque object names. The reader rechecks the caller's grant after the helper replies, before serving even a resident hit. The isolated helper receives opaque identifiers and the requested operation. An allow cannot grant additional permissions. An authorized read may finish during revocation. Subsequent requests see the revoked grant.

Each run has a private catalog. Stopping the experiment loses that catalog and its keys. Reader scratch space can contain plaintext SQLite files. Use a machine you trust. The harness is a test of application checks, not a defense against the Docker operator or a compromised host. It does not exercise Cognito, Verified Permissions, KMS policies or hardware attestation. See [AWS Emulator security](https://docs.aws.amazon.com/emulator/latest/userguide/security.html) and the [prototype contract](../../docs/specs/technical/rhizome-cloud-local-prototype.md).


## Authorization checks

The isolated Go helper runs in a read-only, unprivileged container with no network or host mounts. One process handles a reader's requests serially. Queue delay is part of the request deadline. An in-flight protocol fault or timeout discards the helper. The next request starts a new one. A restart invalidates a benchmark run.

Run the Docker isolation, policy, canary, recovery and concurrency tests explicitly. This command fails if Docker is unavailable. The default unit suite runs without starting containers.

```sh
go test -mod=vendor -tags 'fts5 cloudproto_docker' -race -count=1 ./tools/cloudproto/...
(cd tools/cloudproto/s3helper && go vet ./... && go test -race -count=1 ./...)
```

## Storage and cleanup

The parent owns a private AWS Emulator instance, its generated CA and credentials. The S3 helper uses Go SDK v2 with path-style requests to its pinned loopback endpoint. It sends ciphertext above 8 MiB as 8 MiB multipart uploads. The verification suite covers TLS rejection, invalid endpoints and a 128 MiB round trip. Run with a local Docker daemon. No AWS account or profile is needed.

On a normal exit the runner removes its containers, temporary credential directories, reader workspaces and per-run helper images. It leaves the pinned emulator image in Docker's local cache. To reclaim that space, list the tags with `docker image ls rhizome-cloudproto-aws-emulator` and remove the specific unused tag with `docker image rm rhizome-cloudproto-aws-emulator:<tag>`. After a forced interruption, check `docker ps -a --filter label=rhizome.cloudproto.emulator=true` and `docker ps -a --filter name=rzm-cloudproto-auth-`. Only remove resources belonging to the interrupted run.
