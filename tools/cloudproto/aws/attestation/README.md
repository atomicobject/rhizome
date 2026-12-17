# AWS Nitro attestation and KMS key lifecycle (Go)

Module `github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation` (package `attestation`) ports `attest.py`, `pooled_attest.py`, and `issuer.py` to Go with stdlib, pinned `aws-sdk-go-v2`, and `github.com/fxamacker/cbor/v2`.

## Verification API

- `PinnedAWSRootCertificate() (*x509.Certificate, error)` parses and validates the embedded AWS Nitro Root-G1 certificate against `AWSNitroRootG1SHA256`.
- `Verify(nonce, document, publicKey []byte, measurements map[string]string, opts *VerifyOptions) error` validates COSE_Sign1 (tagged 18 or untagged, ES384 only, exact CBOR, duplicate-key rejection), X.509 certificate chain against the pinned root, time bounds, nonce, canonical 2048-bit+ RSA SPKI public key, and required PCR0/PCR16/PCR17/PCR8 measurements.
- `VerifyPooled(nonce, document, publicKey []byte, run, vault, pcr0 string, extra map[string]string, opts *VerifyOptions) (map[string]string, error)` computes canonical `ExpectedPCR16(run, vault)` from `VaultBindingBytes(run, vault)` and verifies exact PCR0 + locked PCR16.
- Validators and helpers: `ValidateRunID`, `ValidateOpaqueID`, `ValidateBindingID`, `ValidateRoleARN`, `ValidateKeyARN`, `ValidatePrincipalARN`, `ValidatePCR0`, `ValidateMeasurements`, `ValidateRSASPKIDER`, `EncryptionContext`, `MeasurementConditions`, `VaultBindingBytes`, `ExpectedPCR16Bytes`, `ExpectedPCR16`, `PooledMeasurements`.

## Policy and issuer role API

- Legacy policies: `KMSKeyPolicy`, `IssuerRolePolicy`, `IssuerPermissionsBoundary`, `IssuerTrustPolicy`.
- Pooled policies: `PooledKMSKeyPolicy`, `PooledIssuerRolePolicy` (pass `revision == ""` for the vault-level role policy or a concrete revision for a `<= 2048`-byte STS inline session policy).
- CloudFormation issuer role: `IssuerTemplate`, `IssuerTemplateForRegion`, `CreateIssuerRole(ctx, cfClient, run, principal, opts)`.

## KMS key lifecycle API

- `NewAWSClients(cfg aws.Config, assumedFactory AssumedKMSFactory) (AWSClients, error)` wraps `*sts.Client` and `*kms.Client` while letting callers (such as request/byte limiters or mocks) intercept assumed-role KMS clients.
- Legacy per-revision key: `NewVaultKey(VaultKeyConfig)` with `Create`, `Wrap`, `ProbeNegativeAccess` (9 probes), `Close`, `KeyPolicy`, `IssuerRolePolicy`.
- Pooled per-vault key: `NewPooledVaultKey(PooledVaultKeyConfig)` with `Create`, `EncryptRevisionDEK`, `WrapRevisionDEK`, `WrapRevisionDEKBlob`, `WrapSessionSecret`, `VerifyAndWrapRevisionDEK`, `VerifyAndWrapSessionSecret`, `ProbeNegativeAccess` (13 probes), `Close`, `KeyPolicy`, `IssuerRolePolicy`.
- Run-level inventory and cleanup: `FindRunKeys(ctx, clients, run, expectedAccountID)` and `CleanupRun(ctx, clients, run, expectedAccountID, pendingWindowDays)`.

## Integrated handshake adapters

Both adapters implement `HandshakeAdapter` and bind directly to `tools/cloudproto/internal/hosted.Assignment`:

```go
issuer, err := attestation.NewPooledRevisionIssuer(vaultKey, revision, wrappedDEK, opts)
// or attestation.NewVaultKeyIssuer(legacyKey, opts)

assignment := hosted.Assignment{
    Attest: issuer.Attest, // func(ctx context.Context, nonce, document, publicKey []byte) error
    Wrap:   issuer.Wrap,   // func(ctx context.Context, document, challenge []byte) ([]byte, error)
}
```

Each adapter enforces single-handshake stage order (`new -> challenge -> release -> spent`), exact SHA-256 document binding, handshake expiry, optional cross-handshake uniqueness via `RecipientRegistry`, and burns the issuer on any ambiguous KMS error. Passing a non-nil 32-byte `challenge` wraps a session secret; passing a `nil` challenge in the `release` stage releases the vault data key.

## Offline tests and limitations

Run all unit, policy, lifecycle, and Go-only recipient interop tests with:

```sh
cd tools/cloudproto/aws/attestation
go test -race -v ./...
```

All tests use synthetic PKI chains, an in-memory IAM/STS/KMS/CloudFormation evaluator, OpenSSL BER CMS wrapping, and compiled Go `tools/cloudproto/aws/recipient` test binaries. Offline verification cannot prove live AWS KMS `kms:RecipientAttestation:PCR16` evaluation, live AWS Nitro hardware NSM signatures, or live IAM/CloudFormation deployment behavior.
