# S3 mailbox transport for SPEC-0149

This document specifies the S3 mailbox transport used by the SPEC-0149 AWS feasibility harness. It covers the wire protocol, the Python 3.12 `Mailbox` client in `tools/cloudproto/aws/mailbox_transport.py`, the static Linux arm64 Go `relay` binary in `tools/cloudproto/aws/relay/`, the IAM role boundaries, and the 1 GiB memory assessment at a 55 MiB snapshot.

## Wire protocol and anti-replay handshake

The workstation driver and the in-region Go relay exchange bounded JSON frames through a private S3 bucket. Neither side calls `ListBucket` or `DeleteObject`.

### Key layout

All S3 object keys are scoped to one opaque `vault` identifier (`^[A-Za-z0-9._-]{1,64}$`, excluding `.` and `..`) and lowercase 64-character hexadecimal nonces or SHA-256 digests.

| Key pattern | Writer | Reader | Purpose | Size limit |
| --- | --- | --- | --- | --- |
| `objects/{vault}/{sha256}` | Driver (`Mailbox.publish`) | Relay (`OpenObject`) | Immutable sealed snapshot ciphertext | 128 MiB |
| `mail/{vault}/in/boot` | Driver (`Mailbox.reset`) | Relay (boot poll) | Current launch challenge `C` | 4 KiB |
| `mail/{vault}/out/{C}/hello` | Relay (bind announce) | Driver (first `exchange`) | Relay's fresh 256-bit `relay_nonce` `R` | 4 KiB |
| `mail/{vault}/in/{C}/{R}/{seq}` | Driver (`Mailbox.exchange`) | Relay (frame poll) | Inbound request frame and optional `refs` | 8 MiB |
| `mail/{vault}/out/{C}/{R}/{seq}` | Relay (after reply) | Driver (`Mailbox.exchange`) | Guest reply frame and relay metrics | 8 MiB |

### Launch binding and replay prevention

The ECS admission policy pins the static command line `/relay --vault ID --issuer HEX --bucket NAME --region REGION`, so the relay receives no launch-specific flag. Anti-replay across restarts works as follows.

1. `Mailbox.reset()` generates a fresh 256-bit random `challenge` (`C`) and writes `{"v":1,"vault":ID,"challenge":C}` to `mail/{vault}/in/boot`.
2. When `/relay` starts, it reads `mail/{vault}/in/boot`, generates its own fresh 256-bit random `relay_nonce` (`R`), writes `{"v":1,"vault":ID,"challenge":C,"relay_nonce":R}` to `mail/{vault}/out/{C}/hello`, and polls `mail/{vault}/in/{C}/{R}/1`.
3. If `/relay` starts before `Mailbox.reset()` overwrites a stale `boot` challenge `C1`, `/relay` polls `mail/{vault}/in/{C1}/{R2}/1` under its new random `R2`. Launch 1's stale frames live under `R1`, so Launch 2 never reads or replays them. While waiting for sequence 1, `/relay` re-checks `mail/{vault}/in/boot` and rebinds immediately when `boot` changes to `C2`.
4. After `/relay` receives sequence 1 on `(C, R)`, it locks permanently to `(C, R)` and processes strictly increasing sequence numbers `1, 2, 3, ...`.

### Constrained object references

When `Mailbox.exchange(frame)` encounters a JSON string whose canonical standard base64 matches a snapshot previously uploaded via `Mailbox.publish(ciphertext)`, it replaces that string with `null` in a copy of `frame` and appends a reference entry to the inbound envelope's `refs` list.

```json
{
	"v": 1,
	"vault": "vault-alpha",
	"challenge": "<64-hex>",
	"relay_nonce": "<64-hex>",
	"seq": 1,
	"frame": {"op": "open", "snapshot": null},
	"refs": [
		{
			"path": ["snapshot"],
			"sha256": "<64-lowercase-hex>",
			"size": 57671680
		}
	]
}
```

The envelope never carries an S3 key, bucket, vault, or URL. The relay validates that `sha256` is 64 lowercase hexadecimal characters, `size` is between 1 and 128 MiB, `len(refs) <= 4`, and every `path` points to a JSON `null` slot inside `frame`. The relay always constructs the S3 key itself as `objects/{pinned-vault}/{sha256}`.

Before sending a newline to the guest, `/relay` streams the S3 object through a 64 KiB buffer, computes SHA-256, encodes standard base64 directly onto the guest stream, and verifies exact byte length and SHA-256. Any mismatch or stream error aborts before writing the closing quote and newline, terminates the child process or closes the Unix socket, writes no outbound reply, and exits with a non-zero code.

## IAM role boundary

The relay IAM role permits only these S3 actions.

- `s3:GetObject` on `arn:aws:s3:::{bucket}/objects/{vault}/*` and `arn:aws:s3:::{bucket}/mail/{vault}/in/*`
- `s3:PutObject` on `arn:aws:s3:::{bucket}/mail/{vault}/out/*`

The role grants no `s3:ListBucket` and no `s3:DeleteObject`. Because S3 returns HTTP 403 `AccessDenied` for missing keys when `s3:ListBucket` is absent, `/relay` treats `AccessDenied`, `NoSuchKey`, and `NotFound` as absent only while polling `mail/{vault}/in/*` (bounded by timeouts and request limits). Credential errors (`InvalidAccessKeyId`, `SignatureDoesNotMatch`, `ExpiredToken`) and `AccessDenied` on `objects/{vault}/*` or `mail/{vault}/out/*` fail closed immediately.

The relay also enforces this key and method policy inside its own HTTP `RoundTripper` before sending any request, disables HTTP redirects and ambient proxies, requires HTTPS in AWS mode, and caps total S3 calls with `--max-requests`.

## Python API reference

Module path: `tools/cloudproto/aws/mailbox_transport.py` (Python 3.12, requires `boto3`).

### `Mailbox(session, bucket: str, vault: str, *, ...)`

Creates a serial S3 mailbox client bound to `bucket` and `vault` using `session.client("s3", ...)`. Construction makes no S3 calls.

Optional keyword arguments and defaults:

- `endpoint_url: str | None = None` sets a local path-style S3 endpoint for testing.
- `timeout_s: float = 60.0` sets the per-exchange reply timeout.
- `bind_timeout_s: float = 120.0` sets the initial `hello` bind timeout.
- `poll_interval_s: float = 0.025` sets the starting poll interval.
- `max_poll_interval_s: float = 0.25` sets the capped poll backoff interval.
- `max_requests: int = 20000` caps total S3 PUT and GET calls for the instance.
- `max_polls_per_exchange: int = 1000` caps polls during one bind or reply wait.
- `max_mail_bytes: int = 8388608` caps serialized mailbox envelopes.
- `max_object_bytes: int = 134217728` caps published snapshot bytes.
- `min_ref_bytes: int = 1` sets the minimum published object size eligible for reference substitution.

### Methods and properties

- `publish(ciphertext: bytes) -> str` validates `1 <= len(ciphertext) <= max_object_bytes`, computes SHA-256, uploads once to `objects/{vault}/{sha256}`, records the digest and base64 hash without retaining the raw bytes, and returns the S3 key. Repeated calls with identical bytes skip S3 and increment `metrics.publish_dedup_hits`.
- `reset() -> str` generates a fresh 256-bit hex challenge, writes `mail/{vault}/in/boot`, clears any bound `relay_nonce`, resets sequence numbering to `0`, clears any fail-closed poisoned state, and returns the challenge string.
- `exchange(frame: dict[str, Any]) -> dict[str, Any]` runs serially under a lock. It substitutes published snapshot base64 strings on a copy of `frame` (leaving the caller's dict unchanged), auto-calls `reset()` if none has been called yet, binds `relay_nonce` from `mail/{vault}/out/{C}/hello` on the first exchange after reset, writes `mail/{vault}/in/{C}/{R}/{seq}`, polls and validates `mail/{vault}/out/{C}/{R}/{seq}`, records metrics, and returns the exact guest reply dict. Any transport, timeout, budget, or protocol error poisons the instance so subsequent `exchange()` calls raise `MailboxStateError` until `reset()` is called. Validation errors before sending do not poison the instance.
- `metrics -> MailboxMetrics` returns a frozen dataclass of cumulative S3 PUT and GET counts, publish bytes and dedup hits, bind/in/out timings, substituted reference totals, and relay-reported `relay_object_fetch_ms`, `relay_object_bytes`, `relay_guest_ms`, and `relay_total_ms`.
- `last_exchange_metrics -> ExchangeMetrics | None` returns the frozen metrics snapshot for the latest completed exchange, including nested `RelayExchangeMetrics`.

### Exceptions

All errors derive from `MailboxError`.

- `MailboxValidationError` (`ValueError`) for invalid constructor arguments, non-bytes ciphertext, non-dict or non-JSON frames, or oversized frames before send.
- `MailboxStateError` when `exchange()` is called on a poisoned instance before `reset()`.
- `MailboxTimeoutError` (`TimeoutError`) when `hello` or reply polling exceeds its deadline.
- `MailboxBudgetError` when `max_requests` or `max_polls_per_exchange` is exhausted.
- `MailboxProtocolError` when a `hello` or outbound envelope fails strict schema, vault, challenge, relay nonce, sequence, or size validation.
- `MailboxTransportError` when S3 returns a non-retryable error code or transport failure. Error messages never include frame contents, snapshot bytes, or credentials.

## Go relay CLI reference

Module path: `tools/cloudproto/aws/relay` (`module github.com/atomicobject/rhizome/tools/cloudproto/aws/relay`).

### Build command

Build a static Linux arm64 binary suitable for an ECS `FROM scratch` image (include `/etc/ssl/certs/ca-certificates.crt` or `SSL_CERT_FILE` in the image for AWS TLS root verification).

```sh
cd tools/cloudproto/aws/relay
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o relay .
```

### Invocation modes

ECS scratch mode (default when `--socket` is omitted):

```sh
/relay --vault ID --issuer HEX --bucket NAME --region REGION
```

Starts child `/cloudguest --vault ID --issuer HEX` with working directory `--tmp-dir` (default `/tmp`), `stderr` discarded (`io.Discard`), and an isolated environment containing only `TMPDIR`, `SQLITE_TMPDIR`, and `RHIZOME_SQLITE_MMAP_SIZE`. Parent AWS and ECS credential variables never enter the child. If `/cloudguest` exits unexpectedly, `/relay` fails closed immediately.

Direct host mode (Firecracker host agent):

```sh
/relay --vault ID --issuer HEX --bucket NAME --region REGION --socket PATH
```

Connects to the raw Unix stream socket at `PATH` and exchanges newline-delimited JSON lines without starting a child process.

### Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--vault` | required | Opaque vault ID (`1-64` safe characters) |
| `--issuer` | required | Pinned 64-hex Ed25519 issuer public key |
| `--bucket` | required | Private S3 mailbox bucket name |
| `--region` | required | AWS region |
| `--socket` | empty | Raw Unix stream socket path for direct host mode |
| `--guest-bin` | `/cloudguest` | Child executable path in ECS mode |
| `--tmp-dir` | `/tmp` | Isolated scratch directory for `TMPDIR` and `SQLITE_TMPDIR` |
| `--mmap-cap` | `0` | Bytes for `RHIZOME_SQLITE_MMAP_SIZE` (`0` to `67108864`) |
| `--s3-endpoint` | empty | Loopback S3 URL (`127.0.0.1` or `::1`) for local tests only |
| `--bind-timeout` | `2m` | Max wait for initial `boot` and sequence 1 |
| `--idle-timeout` | `5m` | Clean shutdown timeout between frames |
| `--exchange-timeout` | `2m` | Max duration for one object fetch, guest call, and reply PUT |
| `--max-lifetime` | `2h` | Hard process lifetime cap |
| `--s3-call-timeout` | `30s` | Per-call S3 header and mailbox timeout |
| `--max-requests` | `50000` | Hard S3 request count cap for the process |
| `--max-frames` | `10000` | Hard frame count cap for the process |
| `--poll-initial` | `25ms` | Initial mailbox poll interval |
| `--poll-max` | `250ms` | Maximum bound mailbox poll interval |
| `--socket-dial-timeout` | `30s` | Max startup connect wait for `--socket` |

### Credential resolution

The relay never reads `~/.aws/credentials` or `~/.aws/config`. It resolves credentials in this order and caches expiring tokens via `aws.NewCredentialsCache`.

1. Static `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` (with optional `AWS_SESSION_TOKEN`) for local mock tests. Partial static env fails closed.
2. ECS task credentials via `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI` or validated `AWS_CONTAINER_CREDENTIALS_FULL_URI` with optional `AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE` or `AWS_CONTAINER_AUTHORIZATION_TOKEN`.
3. EC2 IMDSv2 (`PUT /latest/api/token`, `GET /latest/meta-data/iam/security-credentials/`) with no IMDSv1 fallback.

### Logging

`/relay` writes only coarse lifecycle and failure diagnostics to `stderr` (vault ID, mode, request and frame counts, failure category). It never logs frame bodies, snapshot contents, object bytes, queries, tokens, credentials, or child `stderr`.

## Memory assessment for 1 GiB at a 55 MiB snapshot

In ECS confidential task mode, `/relay`, `/cloudguest`, and the bounded 128 MiB tmpfs scratch mount share a single 1,024 MiB container memory cgroup. A 55 MiB (`57,671,680`-byte) sealed snapshot expands to 73.33 MiB (`76,895,576` bytes) in standard base64.

### Measured relay footprint

Running `go test -count=1 -v -run TestStreamingMemoryBoundedForLargeSnapshot ./...` in `tools/cloudproto/aws/relay` measured streaming a 55 MiB object through SHA-256 verification and base64 encoding.

- Measured total allocation delta across the full 55 MiB stream: `72,280` bytes (70.6 KiB).
- Measured `HeapInuse` after streaming: `1,163,264` bytes (1.11 MiB).
- Measured static Linux arm64 binary size: `8.3 MiB`.

Including the Go runtime, TLS session buffers, 64 KiB `bufio.Writer`, 64 KiB `bufio.Reader`, and an outbound reply buffer (typically a few KiB, bounded at 8 MiB), `/relay` steady-state RSS is estimated at 12 to 25 MiB (up to 40 MiB on a maximum 8 MiB reply). A non-streaming relay would buffer raw ciphertext (55 MiB), base64 string (73.3 MiB), and marshaled JSON (73.3 to 146 MiB), adding 250 to 400 MiB during the exact peak of guest open and risking cgroup OOM kills.

### Combined ECS 1 GiB budget during cold open

All non-relay numbers below are analytical estimates derived from `tools/cloudproto/internal/snapshot/reader.go` and `pkg/sqliteutil/db.go`, not live ECS measurements.

| Component | Estimated peak in 1,024 MiB cgroup | Notes |
| --- | --- | --- |
| `/relay` process (streaming) | 12 to 25 MiB | Measured 70.6 KiB stream alloc for 55 MiB object |
| Tmpfs (`index.sqlite`) | 35 to 45 MiB (128 MiB cap) | Counted against container memory cgroup |
| `/cloudguest` live data during `open` | 170 to 310 MiB | Depends on whether JSON line (74 MiB), base64 string (73 MiB), ciphertext (55 MiB), and plaintext (55 MiB) overlap |
| `/cloudguest` Go GC headroom (`GOGC=100`) | +170 to +310 MiB without `GOMEMLIMIT` | Drops sharply if `GOMEMLIMIT` is configured |
| SQLite page cache and CGO allocations | 20 to 60 MiB | `_cache_size=10000` (up to 40 MiB per active conn), `RHIZOME_SQLITE_MMAP_SIZE=0` disables mmap |
| **Estimated combined peak** | **450 to 550 MiB (tuned) / 700 to 850+ MiB (untuned)** | **Fits in 1 GiB when tuned; tight without GC and buffer discipline** |

### Verdict and recommendations

1. **1 GiB is feasible at a 55 MiB snapshot, with caveats.** Because `/relay` streams the 55 MiB snapshot with 70.6 KiB of allocations (measured) and sets `RHIZOME_SQLITE_MMAP_SIZE=0` on `/cloudguest`, the transport layer adds minimal memory pressure.
2. **Guest allocation overlap is the remaining OOM risk (inferred).** If `/cloudguest` retains the 74 MiB stdin JSON line, a 73 MiB base64 string, 55 MiB ciphertext, and 55 MiB plaintext simultaneously under default `GOGC=100`, peak memory can approach or exceed 1 GiB. `/cloudguest` should decode the base64 field directly into `[]byte`, release the raw line buffer before calling `snapshot.Open`, and run with a soft Go memory limit such as `GOMEMLIMIT=700MiB` in a 1 GiB task.
3. **Direct Firecracker mode has extra headroom.** In `--socket` mode, `/relay` runs on the EC2 host rather than inside the 1 GiB guest microVM, leaving the full guest RAM for `/cloudguest` and tmpfs.
4. **Verify live cgroup peaks in batch 3 and batch 5 trials.** If observed ECS container `memory.peak` exceeds 800 MiB at 55 MiB under concurrency 4, raise the ECS task memory tier to 2 GiB rather than relaxing bounds.

## Local verification commands

Run all tests offline against local mocks (no AWS account or credentials required).

```sh
cd tools/cloudproto/aws/relay
GOPROXY=off go vet ./...
GOPROXY=off go test -race -count=1 -v ./...
```

```sh
uv run --offline --python 3.12 --with boto3 python -W error -m unittest discover -s tools/cloudproto/aws -p 'test_mailbox_transport.py' -v
```
