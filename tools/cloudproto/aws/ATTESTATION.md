# AWS Nitro attestation and KMS key release

This package implements the attestation verifier, KMS key lifecycle, and static Linux ARM64 NSM helper for SPEC-0149.

## Components

- `recipient/` builds the static `linux/arm64` Go binary installed as `/recipient` in the confidential guest image. It generates one ephemeral 2048-bit RSA keypair in memory, requests attestation documents from `/dev/nsm`, and decrypts 32-byte secrets from AWS KMS CMS envelopes.
- The [Go issuer](attestation/README.md) verifies the document, enforces recipient uniqueness and stages KMS release.
- `fixtures/aws_nitro_root_g1.pem` stores the pinned AWS Nitro Enclaves Root-G1 certificate (SHA-256 `641a0321a3e244efe456463195d606317ed7cdcc3c1756e09893f3c68f79bb5b`).

## Attestation verification

Use `attestation.Verify` for vault-specific readers and `attestation.VerifyPooled` for spare readers. Both require a challenge, attestation document, public key and expected measurements. Reject the reader on any error.

The verifier enforces these checks:

1. Decode the outer `COSE_Sign1` structure (tagged with CBOR tag 18 or untagged 4-element array) with no trailing bytes.
2. Require protected header `{1: -35}` (ES384) and an empty unprotected header map.
3. Decode the CBOR attestation payload with no trailing bytes and reject unknown fields.
4. Require `digest == "SHA384"`, non-empty `module_id`, and a positive millisecond `timestamp` within the freshness window (default 300 seconds old and 30 seconds future skew).
5. Verify that `cabundle[0]` matches the pinned AWS Nitro Root-G1 certificate, check every certificate's validity against both current time and document timestamp, enforce `BasicConstraints`, `pathLenConstraint`, `KeyUsage`, critical extensions, and AKI-to-SKI links, and reject duplicate certificates.
6. Verify the raw 96-byte P-384 ECDSA signature over the COSE `Sig_structure` with the validated leaf certificate.
7. Match `nonce`, `public_key`, and every requested measurement in constant time. `measurements` must include lowercase `pcr0` or `pcr17` as 96 lowercase hex characters and may include other lowercase `pcr<0..31>` keys or `pcr8_service_name` (such as `ecs.amazonaws.com`). All-zero debug PCR values are always rejected.

## KMS VaultKey and IAM policies

The [issuer reference](attestation/README.md) covers per-revision and pooled keys, least-privilege roles, negative probes, replay protection and cleanup. Live enforcement of the pooled policy remains unverified.

## Commands

Run the Go unit and race suite and build the static Linux ARM64 binary:

```sh
(cd tools/cloudproto/aws/recipient && go vet ./... && go test -race -count=1 ./...)
(cd tools/cloudproto/aws/recipient && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o recipient .)
```

Run the offline attestation, policy, key lifecycle and recipient interop tests.

```sh
(cd tools/cloudproto/aws/attestation && go vet ./... && go test -race -count=1 ./...)
```
