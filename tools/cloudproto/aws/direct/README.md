# Direct Firecracker confidential Nitro Sandbox adapter

Reference for `tools/cloudproto/aws/direct.py` and the files under `tools/cloudproto/aws/direct/` implementing the direct confidential Nitro Sandbox runtime for SPEC-0149.

## Architecture and trust boundaries

The trusted workstation builds each vault's prebuilt Enclave Image Format (EIF) v4 image locally and computes its expected PCR0 measurement before uploading anything to S3. The EC2 parent host is untrusted for confidentiality. It boots only prebuilt EIF images through Firecracker in confidential mode (`direct_mode: false`, `debug_mode: false`) with zero block devices, zero guest network interfaces, and a single `virtio-vsock` device backed by a 16 MiB Device Memory Buffer (DMB).

- **Guest initramfs (`/init`).** `direct/guestinit/` compiles to a static Linux ARM64 binary with no shell. At boot it mounts `/proc`, `/sys`, `/dev`, and a bounded 128 MiB `tmpfs` at `/tmp`, verifies `/proc/swaps` has no swap, loads the 10 signed AL2023 `kernel6.18` modules (`rng-core`, `virtio_ring`, `virtio`, `virtio_pci_legacy_dev`, `virtio_pci_modern_dev`, `virtio_pci`, `vsock`, `vmw_vsock_virtio_transport_common`, `vmw_vsock_virtio_transport`, `nsm`), verifies `/dev/nsm` and `/recipient`, starts `/cloudguest --vault <ID> --issuer <HEX>`, serves health probes on vsock port `5001`, and bridges bounded newline JSON frames between vsock port `5000` and `/cloudguest`'s standard input and output.
- **Host bridge and relay (`direct/host_agent.py`).** On the parent host, `host_agent.py` validates Nitro Sandbox prerequisites, starts Firecracker with the verified `.eif`, waits for guest readiness on vsock port `5001`, opens a host-side UNIX stream listener at `/run/rhizome-direct/<handle>/relay.sock`, performs Firecracker's `CONNECT 5000` handshake internally, and runs `/relay --vault <ID> --issuer <HEX> --bucket <BUCKET> --region <REGION> --socket <PATH>` over the raw UNIX stream.
- **CloudFormation stack (`direct/stack.json`).** `create()` deploys `<run>-direct` with every resource name prefixed by `run` and tagged `RunId=<run>`. A permissions boundary restricts `<run>-direct-host-role` to `s3:GetObject` on `objects/*`, `mail/*/in/*`, and `direct/<run>/*`, `s3:PutObject` on `mail/*/out/*`, `s3:ListBucket` conditioned on `mail/*/in/*`, and SSM agent channels. The host role grants no KMS, Verified Permissions, Cognito, or S3 delete access.

## Pinned official components

| Component | Pin | Verification |
| --- | --- | --- |
| Firecracker | `v1.18.0` ARM64 (`firecracker-v1.18.0-aarch64.tgz`) | SHA-256 `2a6130ff0338901ff9d7fbd73ce046c6b1c6123889dc84a34d678aa53bd0c0c2` |
| Host AMI | SSM `/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-6.18-arm64` | ARM64 HVM, kernel `6.18.51-120.162.amzn2023` or newer |
| Guest DMB+NSM kernel | AL2023 `kernel6.18-6.18.65-133.195.amzn2023.aarch64.rpm` | SHA-256 `57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1`, PE32+ ARM64 EFI stub, `virtio_pci.ko` DMB markers, `nsm.ko` |
| EIF PCR0 formula | `aws-nitro-enclaves-image-format` v0.9.0 | SHA-384 over kernel, cmdline, ramdisk, and 2-byte big-endian matched flags (`flags & ~0x0001`), TPM-extended onto 48 zero bytes |
| Host boot mempool | `nitro_enclaves.mempool=<MiB>M@0` via `grubby` + one-shot reboot | Verified via `/proc/cmdline` and `/sys/class/misc/nitro_enclaves/mem_pool/total` |

## Public Python API

`Direct(session, run, bucket, network)` accepts a `boto3.Session` with an explicit region, a `run` matching `rzm-<12 lower hex>`, an S3 bucket name, and a `network` dict with keys `HostSubnet`, `TaskSubnet`, `SecurityGroup`, and `VpcId`.

- `create(artifacts: Path)` validates local static ARM64 binaries (`relay`, `cloudguest`, `recipient`, `ca-certificates.crt`), the guest DMB kernel, the Firecracker tarball, and AWS prerequisites. It then uploads bootstrap objects under `direct/<run>/bootstrap/` and deploys stack `<run>-direct`.
- `prepare(vault: str, issuer_hex: str)` builds the deterministic zero-shell initramfs and EIF v4 image locally, uploads the `.eif` to `direct/<run>/images/`, and returns `{"pcr0": lowercase_hex}`.
- `start(vault: str)` admits a sandbox onto an existing ready host by available CPU, mempool, and PCIe slots, or launches a new host within the two-host cap, returning an opaque handle.
- `stop(handle: str)` stops `/relay`, the host bridge, and Firecracker on the host, then drains excess idle hosts back to the configured floor.
- `floor(count: int)` sets the host floor (`0`, `1`, or `2`), scaling up to `count` or terminating excess idle hosts down to `count`.
- `hosts()` reconciles owned EC2 instances by `RunId` tags and persisted `ClientToken` records, returning active (`pending` or `running`) instance IDs.
- `healthy(handle: str)` verifies host running state, Firecracker, bridge, and `/relay` process liveness, and a live vsock port `5001` probe confirming `/dev/nsm` and `/cloudguest`.
- `lose(handle: str)` terminates the EC2 host running `handle` and marks its sandboxes lost.
- `close()` terminates all owned EC2 hosts, deletes `direct/<run>/*` objects from S3 without touching `objects/*` or `mail/*`, deletes stack `<run>-direct`, and raises `DirectCleanupError` on any residual resource.

## Preflight stop conditions and launch cap

Preflight raises `DirectPreflightError` with the exact limitation and never substitutes a conventional VM or direct-mode sandbox when any prerequisite fails. Checked prerequisites include an IPv4-only private `/28` `HostSubnet` with two free IPs and an active NAT route, a security group with no public ingress, an available AL2023 kernel 6.18 ARM64 AMI, an in-AZ `m6g.large` or `c6g.large` offering with `NitroEnclavesSupport=supported`, `/dev/nitro_enclaves`, boot-time `nitro_enclaves.mempool`, and hypervisor `NE_GET_SUPPORTED_FLAGS` (`0x0240`, plus `0x0800` when `cpu_overcommit=True`). A host that fails runtime preflight is terminated immediately.

Host launches are capped at two instances, counting `pending`, `running`, `stopping`, `stopped`, `shutting-down`, and unresolved dispatched launches. Before calling `ec2:RunInstances`, `Direct` atomically persists `ClientToken`, Availability Zone, and launch template parameters to disk so lost responses reconcile by `RunId` tags or retry with identical parameters.

## Offline verification

Run all offline tests without AWS credentials or network calls:

```sh
uv run --python 3.12 --with boto3 --with pytest pytest -v tools/cloudproto/aws/test_direct.py
(cd tools/cloudproto/aws/direct/guestinit && go vet ./... && go test -race -count=1 ./...)
bash -n tools/cloudproto/aws/direct/host_userdata.sh
```

Offline tests verify protocol framing, EIF/PCR0 math, CloudFormation policies, preflight failure paths, launch-cap enforcement, and local UNIX socket bridging. Live AWS Nitro Sandbox hardware attestation and latency measurements require an authenticated live trial and are recorded separately.
