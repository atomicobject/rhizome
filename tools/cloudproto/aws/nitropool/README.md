# Prepared Nitro reader pool

This module connects hosted controllers to one or two pre-provisioned Direct hosts. It uses the pooled v2 reader protocol on one persistent, mutually authenticated TLS connection per Sandbox. The host forwards bytes to Firecracker. The reader client authenticates the guest and encrypts requests and replies end to end. It sends sealed snapshots inline.

## Service integration

Keep the service in a nested Go module under `tools/cloudproto`. In that module, add local replacements for the repository root, `aws/direct`, `aws/attestation`, and `aws/nitropool`. Go does not inherit replacements from dependencies.

```go
runtime, err := nitropool.New(ctx, awsConfig, config)
if err != nil {
	return err
}
controllerConfig.Run = config.Run
controllerConfig.Pool = runtime.Pool
controllerConfig.Envelopes = runtime.Envelopes
```

Use one runtime and one writer per ledger. Share it across the controllers for the configured vaults. Continue controller maintenance and authorization checks. Close all controllers before calling `runtime.Pool.Close()` and report any cleanup error. Never use `Direct.Close` or `PooledVaultKey.Close` for service shutdown. They can delete provisioned resources.

## Host recovery

The pool checks the attached inventory before assigning a guest, including a ready spare. Concurrent admissions share an inventory call only if it began after each request became eligible. A queued request checks again when capacity opens. Controllers share a background inventory check every 30 seconds. The controller can use another prepared host on confirmed loss, provided a usable slot remains after reserving replacement capacity. The acquisition deadline covers both inventory and admission. The ledger retains the original host configuration so a clean restart can use the surviving host. The service never provisions a replacement EC2 instance.

A failed launch releases its reservation only when the agent explicitly confirms that Firecracker never started for that exact sandbox. A timeout, malformed response or post-launch error leaves the slot reserved in both the scheduler and the durable ledger. A missing inventory entry alone cannot release it. If EC2 still reports a host as running but its agent has stopped responding, reconcile that host and the ledger before reusing any uncertain slots. A running EC2 instance alone does not prove the guest has stopped.

## Provisioning prerequisites

Startup checks the caller account, describes owned instances, and uses SSM to start and stop guests. It targets two warm readers and reserves the final slot for replacements. It never creates hosts, uploads images, or changes KMS policies. The following work requires separate authorization and is outside startup.

1. Prepare the private network, artifact bucket, Direct stack, and hosts. Use `Direct.Create` (with `direct.WithNitrostream(binPath, port)` to install and supervise `nitrostream` via `host_userdata_go.sh`), `nitropool.Prepare(ctx, d, publicKey)` (or `nitropool.PrepareE2E(ctx, d, issuerPub, policySignerHex, deliveryGatePubKeyHex, bundleDigest)` for browser-to-VM E2E deployments using `nitropool.NewRouterPool`), and `Direct.Floor` in a separate provisioning process. Keep its durable ledger. Verify the release measurement independently and pin it in the service and KMS policy. Provide at least two effective guest slots across the inventory.
2. Provision a separate KMS key for each vault with the pooled key policy for this run, vault, PCR0, and derived PCR16. Grant the controller only the required describe, SSM, KMS Encrypt and issuer role assumption permissions. Restrict SSM to the owned hosts. Use the attestation module's revision-scoped role policies. Leave provisioning and termination permissions out of the service role.
3. Build `./cmd/nitrostream` for Linux arm64. Install and supervise it on each host with access to `/run/rhizome-direct/<handle>/v.sock`. Configure `-run`, `-listen` (private IP and port), `-ca` (dedicated controller CA), `-cert` (server certificate with the dialed IP SAN), and `-key`. Restrict network ingress to the controller. Loopback requires a separately secured tunnel. Certificate issuance, rotation, routing, and daemon installation are operator responsibilities.
4. Before restart after a crash, reconcile outstanding SSM commands and Sandbox records against the hosts. A pending start may have succeeded. Resolve orphaned guests and stale ledger entries under separate operator control. The adapter refuses hosts recorded as occupied. It has no automatic host replacement or crash recovery.

## Configuration

Supply an AWS SDK v2 `aws.Config` with an explicit region and the service identity. Set the following `nitropool.Config` fields.

| Fields | Value |
| --- | --- |
| `Run`, `Account`, `Bucket`, `StateDir` | The Direct run ID (`rzm-` and 12 lowercase hex digits), AWS account ID, bucket and absolute private directory containing the writable Direct ledger. |
| `Network`, `CPUOvercommit` | The Direct map with `VpcId`, `HostSubnet`, `TaskSubnet`, `SecurityGroup`, and the same overcommit setting used to prepare the image. |
| `Hosts` | Map each prepared EC2 instance ID to its private numeric IP and port. |
| `PCR0`, `SignerFile` | Approved 96-character lowercase hex measurement and private file holding the raw 32-byte Ed25519 seed for the public key in the EIF. |
| `CAFile`, `CertFile`, `KeyFile` | Dedicated host CA bundle, controller certificate and controller private key in PEM files. Keep keys in protected mounts. |
| `IssuerRoleARN`, `VaultKeys` | IAM issuer role ARN and a map from each controller vault ID to its distinct regional KMS key ARN. |

The controller owns publication freshness and generation checks. Each assignment gets a new revision issuer. The issuer verifies the Nitro chain, time, nonce, recipient, PCR0, and vault binding at PCR16. The reader client verifies proof of possession before requesting the revision envelope.

## Offline checks

Run `go test -race -count=1 ./...` and `go vet ./...` here. Tests use synthetic identities, SDK fakes, loopback TLS and a local Unix socket. A live Nitro boot, host networking, permissions and KMS recipient decryption still need a separately approved rehearsal.
