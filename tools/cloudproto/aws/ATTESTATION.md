# AWS Nitro attestation and KMS key release

This package implements the attestation verifier, KMS key lifecycle, and static Linux ARM64 NSM helper for SPEC-0149.

## Components

- `recipient/` builds the static `linux/arm64` Go binary installed as `/recipient` in the confidential guest image. It generates one ephemeral 2048-bit RSA keypair in memory, requests attestation documents from `/dev/nsm`, and decrypts 32-byte secrets from AWS KMS CMS envelopes.
- `attest.py` provides the Python 3.12 workstation backend using `boto3`, `cryptography`, and `cbor2`.
- `test_attest.py` runs offline negative, policy, lifecycle, and Python-to-Go roundtrip tests with zero AWS calls or credentials.
- `fixtures/aws_nitro_root_g1.pem` stores the pinned AWS Nitro Enclaves Root-G1 certificate (SHA-256 `641a0321a3e244efe456463195d606317ed7cdcc3c1756e09893f3c68f79bb5b`).

## Attestation verification

`verify(nonce, document, public_key, measurements)` accepts a challenge `nonce` (1 to 512 bytes), a Nitro `COSE_Sign1` `document`, an RSA SubjectPublicKeyInfo DER `public_key` (at least 2048 bits), and a `measurements` dictionary. It returns `None` on success and raises `AttestationError` on any violation.

The verifier enforces these checks:

1. Decode the outer `COSE_Sign1` structure (tagged with CBOR tag 18 or untagged 4-element array) with no trailing bytes.
2. Require protected header `{1: -35}` (ES384) and an empty unprotected header map.
3. Decode the CBOR attestation payload with no trailing bytes and reject unknown fields.
4. Require `digest == "SHA384"`, non-empty `module_id`, and a positive millisecond `timestamp` within the freshness window (default 300 seconds old and 30 seconds future skew).
5. Verify that `cabundle[0]` matches the pinned AWS Nitro Root-G1 certificate, check every certificate's validity against both current time and document timestamp, enforce `BasicConstraints`, `pathLenConstraint`, `KeyUsage`, critical extensions, and AKI-to-SKI links, and reject duplicate certificates.
6. Verify the raw 96-byte P-384 ECDSA signature over the COSE `Sig_structure` with the validated leaf certificate.
7. Match `nonce`, `public_key`, and every requested measurement in constant time. `measurements` must include lowercase `pcr0` or `pcr17` as 96 lowercase hex characters and may include other lowercase `pcr<0..31>` keys or `pcr8_service_name` (such as `ecs.amazonaws.com`). All-zero debug PCR values are always rejected.

## KMS VaultKey and IAM policies

`VaultKey(session, run, vault, revision, measurements, role_arn)` manages one ephemeral symmetric KMS key bound to a `run` matching `rzm-<12 lowercase hex>`, opaque `vault` and `revision` identifiers, validated `measurements`, and a caller-created dedicated issuer IAM role ARN.

- `create(secret)` verifies the STS caller account against `role_arn`, creates a symmetric KMS key tagged with `RunId=run`, `ManagedBy=rhizome-cloudproto-aws`, `VaultId=vault`, and `RevisionId=revision`, and encrypts the 32-byte `secret` with encryption context `{"run": run, "vault": vault, "revision": revision}`.
- `wrap(document, secret=None)` assumes `role_arn` through STS and calls `kms:Decrypt` with `Recipient` (`RSAES_OAEP_SHA_256`). Pass `secret=None` to wrap the original vault secret from `create()`, or pass a fresh 32-byte session secret to encrypt and wrap under the same key and context. `wrap()` fails closed if KMS returns `Plaintext` or a mismatched `KeyId`.
- `close()` verifies the STS account, disables the key if enabled, schedules deletion at the shortest allowed interval (default 7 days), and returns a `DeletionReport` with `status="pending_deletion"` and the UTC `deletion_date`. Repeat calls are idempotent and never report scheduled deletion as completed.
- `VaultKey.find_run_keys(session, run)` and `VaultKey.cleanup_run(session, run)` locate and schedule deletion for orphaned customer-managed keys tagged `RunId=run`, skipping AWS-managed keys, other runs, and inaccessible foreign keys.
- `probe_negative_access(valid_document=..., wrong_measurement_document=..., debug_document=...)` exercises unauthorized decrypt and key-export calls as both the operator session and the issuer role, raising `NegativeProbeFailureError` if any call is not denied with `AccessDeniedException`.

Policy helpers let the caller create and scope the dedicated issuer role:

- `kms_key_policy(...)` allows key administration on the account root, restricts `kms:Decrypt` to `role_arn` with exact encryption context and `kms:RecipientAttestation:*` conditions, and adds explicit `Deny` statements on `Principal: "*"` for non-issuer callers, absent recipients, mismatched measurements, mismatched or unexpected context keys, and non-decrypt export actions (`GenerateDataKey*`, `DeriveSharedSecret`, `ReEncrypt*`, `CreateGrant`).
- `issuer_role_policy(key_arn, run, vault, revision, measurements)` is passed to STS as an inline session policy for each key. It scopes that session to the exact key ARN, `aws:ResourceTag/RunId`, encryption context, and attestation measurements.
- `issuer_permissions_boundary(account_id, region, run)` limits the issuer role to `kms:Encrypt` and `kms:Decrypt` on keys tagged `RunId=run` in the target account and region.
- `issuer_trust_policy(principal_arn, external_id=None)` restricts `sts:AssumeRole` to the designated caller principal.

## Commands

Run the Go unit and race suite and build the static Linux ARM64 binary:

```sh
(cd tools/cloudproto/aws/recipient && go vet ./... && go test -race -count=1 ./...)
(cd tools/cloudproto/aws/recipient && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags='-s -w' -o recipient .)
```

Run the Python negative, policy, lifecycle, and Go roundtrip suite:

```sh
uv run --python 3.12 --with boto3 --with cryptography --with cbor2 --with pytest pytest -v tools/cloudproto/aws/test_attest.py
```
