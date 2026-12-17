# Direct Firecracker confidential Nitro Sandbox adapter

Reference for the Go module `github.com/atomicobject/rhizome/tools/cloudproto/aws/direct` implementing the direct confidential Nitro Sandbox runtime for SPEC-0149.

## Architecture and trust boundaries

The trusted workstation builds each vault or pooled Enclave Image Format (EIF) v4 image locally and computes its expected PCR0 measurement before uploading anything to S3. The EC2 parent host is untrusted for confidentiality. It boots only prebuilt EIF images through Firecracker in confidential mode (`direct_mode: false`, `debug_mode: false`) with zero block devices, zero guest network interfaces, and a single `virtio-vsock` device backed by a 16 MiB Device Memory Buffer (DMB).

- **Guest initramfs (`/init`).** `direct/guestinit/` compiles to a static Linux ARM64 binary with no shell. At boot it mounts `/proc`, `/sys`, `/dev`, and a bounded 128 MiB `tmpfs` at `/tmp`, verifies `/proc/swaps` has no swap, loads the 10 signed AL2023 `kernel6.18` modules (`rng-core`, `virtio_ring`, `virtio`, `virtio_pci_legacy_dev`, `virtio_pci_modern_dev`, `virtio_pci`, `vsock`, `vmw_vsock_virtio_transport_common`, `vmw_vsock_virtio_transport`, `nsm`), verifies `/dev/nsm` and `/recipient`, starts `/cloudguest` in legacy or pooled mode, serves health probes on vsock port `5001`, and bridges bounded data frames on vsock port `5000`.
- **Go host agent (`cmd/hostagent` and `hostagent/`).** Compiles to a static Linux ARM64 binary deployed to `/usr/local/lib/rhizome-direct/hostagent` with no Python or AWS CLI runtime dependency. It validates Nitro Sandbox prerequisites (`preflight`), fetches SHA-256-verified bootstrap and `.eif` objects from S3 with `aws-sdk-go-v2` (`fetch`), starts legacy (`start`) and vault-free pooled (`start-pooled`) Firecracker sandboxes, polls vsock port `5001` readiness, runs the legacy raw UNIX-to-vsock stream bridge (`bridge`), checks sandbox liveness (`health`), and tears down sandbox processes (`stop`).
- **Go host bootstrap (`host_userdata_go.sh`).** Fetches `/usr/local/lib/rhizome-direct/hostagent` from S3 with IMDSv2 credentials and SigV4 via `curl` and `openssl`, verifies its pinned SHA-256 digest, delegates `relay` and Firecracker tarball downloads to `hostagent fetch`, installs `rhizome-direct-ready.service`, sets `nitro_enclaves.mempool=<MiB>M@0` through `grubby`, and performs one reboot.
- **CloudFormation stack (`stack.json`).** `Create` deploys `<run>-direct` with every resource name prefixed by `run` and tagged `RunId=<run>`. A permissions boundary restricts `<run>-direct-host-role` to `s3:GetObject` on `objects/*`, `mail/*/in/*`, and `direct/<run>/*`, `s3:PutObject` on `mail/*/out/*`, `s3:ListBucket` conditioned on `mail/*/in/*`, and SSM agent channels. The host role grants no KMS, Verified Permissions, Cognito, or S3 delete access.

## Pinned official components

| Component | Pin | Verification |
| --- | --- | --- |
| Firecracker | `v1.18.0` ARM64 (`firecracker-v1.18.0-aarch64.tgz`) | SHA-256 `2a6130ff0338901ff9d7fbd73ce046c6b1c6123889dc84a34d678aa53bd0c0c2` |
| Host AMI | SSM `/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-6.18-arm64` | ARM64 HVM, kernel `6.18.51-120.162.amzn2023` or newer |
| Guest DMB and NSM kernel | AL2023 `kernel6.18-6.18.65-133.195.amzn2023.aarch64.rpm` | SHA-256 `57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1`, PE32+ ARM64 EFI stub, `virtio_pci.ko` DMB markers, `nsm.ko` |
| EIF PCR0 formula | `aws-nitro-enclaves-image-format` v0.9.0 | SHA-384 over kernel, cmdline, ramdisk, and 2-byte big-endian matched flags (`flags & ~0x0001`), TPM-extended onto 48 zero bytes |
| Host boot mempool | `nitro_enclaves.mempool=<MiB>M@0` via `grubby` and one-shot reboot | Verified via `/proc/cmdline` and `/sys/class/misc/nitro_enclaves/mem_pool/total` |

## Go module API (`package direct`)

`New(cfg aws.Config, run, account, bucket string, network map[string]string, artifactsDir string, opts ...Option) (*Direct, error)` validates `cfg.Region`, `run` (`rzm-<12 lower hex>`), the 12-digit `account` ID, `bucket`, and `network` (`VpcId`, `HostSubnet`, `TaskSubnet`, `SecurityGroup`). Optional functional options configure `WithCPUOvercommit`, `WithGuestMemMiB`, `WithGuestVCPUCount`, `WithCandidateInstanceTypes`, `WithStateDir`, `WithCacheDir`, `WithPollInterval`, `WithTimeouts`, `WithEmit`, and offline asset or client overrides.

- `Create(ctx) error` validates local static ARM64 binaries (`relay`, `cloudguest`, `recipient`, `ca-certificates.crt`, `guestinit`, `hostagent`), the guest DMB kernel, the Firecracker tarball, and AWS prerequisites. It uploads bootstrap objects under `direct/<run>/bootstrap/` and deploys stack `<run>-direct`.
- `Prepare(ctx, vault, issuerHex) (map[string]string, error)` builds the deterministic vault-bound zero-shell initramfs and EIF v4 image, uploads it under `direct/<run>/images/`, and returns `map[string]string{"pcr0": lowercaseHex}`.
- `PreparePool(ctx, issuerHex) (map[string]string, error)` builds and uploads a deterministic vault-free pooled EIF v4 image (`pooled: true`, 64-hex issuer) and returns `map[string]string{"pcr0": lowercaseHex}`.
- `Start(ctx, vault) (string, error)` admits a legacy vault sandbox onto an existing ready host or launches a host within the two-host cap, returning an opaque handle.
- `StartPooled(ctx, hostID) (string, error)` starts a vault-free pooled sandbox on `hostID` when specified, or packs onto the fullest suitable host, returning an opaque handle.
- `Stop(ctx, handle) error` stops the sandbox on its host via SSM and drains idle hosts back to the configured floor.
- `Healthy(ctx, handle) (bool, error)` checks host state, host-side process liveness, and a live vsock port `5001` health probe.
- `Floor(ctx, n) error` sets the host floor (`0`, `1`, or `2`), launching up to `n` hosts or terminating excess idle hosts down to `n`.
- `Hosts(ctx) ([]string, error)` reconciles owned EC2 instances by `RunId` tags and persisted `ClientToken` records, returning active (`pending` or `running`) instance IDs.
- `Lose(ctx, handle) error` terminates the EC2 host running `handle` and marks its sandboxes lost.
- `Close(ctx) error` terminates owned EC2 hosts, deletes `direct/<run>/*` S3 objects without touching `objects/*` or `mail/*`, deletes stack `<run>-direct`, and returns `ErrCleanup` on any residual resource.

## Preflight stop conditions and launch cap

Preflight returns `ErrPreflight` with the exact limitation and never substitutes a conventional VM or direct-mode sandbox when a prerequisite fails. Checked prerequisites include STS account matching `account` with non-root credentials, an IPv4-only private `/28` `HostSubnet` with `2 - occupied` free IPs and an active NAT route, a security group with no public ingress, an available AL2023 kernel 6.18 ARM64 AMI, an in-AZ `m6g.large` or `c6g.large` offering with `NitroEnclavesSupport=supported`, `/dev/nitro_enclaves`, boot-time `nitro_enclaves.mempool`, and hypervisor `NE_GET_SUPPORTED_FLAGS` (`0x0240`, plus `0x0800` when CPU overcommit is enabled). A host that fails runtime preflight or times out is terminated immediately.

Host launches are capped at two instances, counting `pending`, `running`, `stopping`, `stopped`, `shutting-down`, and unresolved dispatched launches. Before calling `ec2:RunInstances`, `Direct` atomically persists `ClientToken`, Availability Zone, and launch template parameters to a `0600` ledger file so lost responses reconcile by `RunId` tags or retry with identical parameters.

An uncertain sandbox start still occupies a slot. Retry `Direct.Stop` with the same handle. An empty runtime directory alone cannot prove that a delayed start has finished. After verifying process exit for an uncertain start, the agent writes a private receipt under `/var/lib/rhizome-direct/stopped-<handle>` before removing the runtime files. Keep these receipts for the host's lifetime so retries can confirm a stop across reboots or a lost response. Ordinary stops need no receipt.

## Offline verification

Run all Go tests, static checks, and the Linux ARM64 `hostagent` build without AWS credentials or network calls:

```sh
(cd tools/cloudproto/aws/direct && go vet ./... && GOOS=linux GOARCH=arm64 go vet ./... && go test -race -count=1 ./...)
(cd tools/cloudproto/aws/direct && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o /tmp/hostagent ./cmd/hostagent && rm -f /tmp/hostagent)
(cd tools/cloudproto/aws/direct/guestinit && go vet ./... && go test -race -count=1 ./...)
bash -n tools/cloudproto/aws/direct/host_userdata_go.sh
```

Generate the measured image and PCR0 together using the Go builder. Reusing a digest from an earlier builder can cause an attestation mismatch.
