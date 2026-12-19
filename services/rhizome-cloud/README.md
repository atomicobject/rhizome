# Rhizome Cloud (Split-Authority E2E Deployment)

Deployable AWS IaC, container builds, and release-automation helpers for Rhizome Cloud ([SPEC-0153](../../docs/specs/technical/rhizome-cloud-e2e-deployment.md)), wiring PR #267's browser-to-VM end-to-end encryption and separated AWS authorities behind an AWS-default CloudFront (`*.cloudfront.net`) HTTPS origin.

## Authority topology

| Component | Runtime & IAM Role | Owns | Explicitly denied |
| --- | --- | --- | --- |
| Browser E2E verifier UI | Private S3 + CloudFront OAC (`https://<dist>.cloudfront.net`) | Immutable `web/cloud/dist` bundle + pinned release-verifier P-256 public key | Router cannot modify or serve UI JS |
| `cloudpolicy` | ECS Fargate ARM64 (`PolicyGateRole`) | Google Workspace SAML or OIDC (`atomicobject.com`), GitHub App OAuth links, encrypted catalog (`PolicyStateTable`), live GitHub access checks, Ed25519 `E2EPermit`/`OuterPermit` signing, atomic P-256 `DeliveryGate` key unwrap, optional `modelbroker` challenge approval | Vault KMS decrypt, Nitro EC2/SSM, `PublisherSecrets`, `RouterSecrets` |
| `cloudrouter` | ECS Fargate ARM64 (`RouterRole`) | Outer permit verification (`PolicyPubKey` only), per-vault quotas, `nitropool` warm Nitro host connections (`nitrostream` mTLS), opaque E2E ciphertext relay | All KMS ops, `sts:AssumeRole`, `PolicySecrets`, `PublisherSecrets`, `PolicyStateTable`, `AssignmentsTable` writes |
| `cloudpublisher` | Private ARM64 EC2 `t4g.small` + encrypted EBS (`PublisherIssuerRole`) | Private Git mirrors, `projectionwatch`/`cloudseal`, `/webhook` HMAC verification, sealed snapshot S3 uploads, Nitro attestation + KMS `Decrypt(Recipient)` Key Issuer RPC, `AssignmentsTable` publication | `PolicySecrets`, `RouterSecrets`, `PolicyStateTable`, OpenAI secrets |
| Nitro compute hosts | 1–2 private Graviton `m6g.large`/`c6g.large` (`Direct` stack) | `hostagent`, supervised mTLS `nitrostream`, confidential Firecracker Nitro Sandboxes (PCR0 pins Issuer, Policy, DeliveryGate, and `bundle_digest`) | All KMS, Secrets Manager, DynamoDB, and public ingress |
| Optional Model Broker | `tools/cloudproto/aws/modelbroker/stack.yaml` | Dedicated OpenAI key + atomic DynamoDB `Authority`/`Ledger` budgets | Disabled when unconfigured |

## Local verification

```sh
(cd tools/cloudproto/aws/cloudsplit && go vet -tags fts5 ./... && go test -tags fts5 -race -count=1 ./...)
python3 -m unittest discover -s services/rhizome-cloud/deploy -p '*_test.py'
(cd web && ./node_modules/.bin/tsc --noEmit -p cloud && node cloud/build.mjs && node --test cloud/e2e.test.mjs && node --test cloud/e2e-browser.test.mjs && node --test cloud/browser.test.mjs)
```

For initial child-org bootstrap, Workspace sign-in and GitHub setup, see [RUNBOOK.md](RUNBOOK.md).
