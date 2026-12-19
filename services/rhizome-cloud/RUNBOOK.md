# Rhizome Cloud Operations & Bootstrap Runbook

This runbook covers the one-time manual bootstrap in your AWS child org (`us-east-1`), Workspace sign-in and GitHub App setup using the AWS-default `https://<dist>.cloudfront.net` URL, initial enablement, and opting into automated release maintenance.

## 1. Initial manual bootstrap (creates the CloudFront URL first)

Run against your AWS child org profile with `EnableService=false` (no backend compute or secrets required yet):

```sh
AWS_PROFILE=<your-child-org-profile> python3 services/rhizome-cloud/deploy/bootstrap.py \
  --stack rhizome-cloud \
  --region us-east-1 \
  --workspace-auth saml \
  --create-oidc   # omit if token.actions.githubusercontent.com already exists in this account
```

This creates the private VPC, `/28` Nitro `HostSubnet`, CloudFront distribution (`https://<dist>.cloudfront.net`), WAF WebACL, S3 OAC buckets, DynamoDB tables, KMS keys, ECR repositories, separated IAM roles, GitHub OIDC `DeployRole`, and empty Secrets Manager placeholders, and attaches `stack-policy.json`.

`bootstrap.py` prints the exact URLs and role ARNs to use in Steps 2–5:
- `CloudFrontOrigin`: `https://<dist>.cloudfront.net`
- `SamlAcsUrl`: `https://<dist>.cloudfront.net/auth/saml/acs` (SAML)
- `GoogleOAuthRedirectUri` (OIDC only): `https://<dist>.cloudfront.net/auth/google/callback`
- `GitHubAppCallbackUrl`: `https://<dist>.cloudfront.net/auth/github/callback`
- `GitHubWebhookUrl`: `https://<dist>.cloudfront.net/webhook`
- `PublisherKeyIssuerRoleArn`: set as `issuer_role_arn` in `PublisherConfigParam`
- `DeployRoleArn`: save for Step 5 (GitHub Actions release automation)

## 2. IT & GitHub App setup

### Google Workspace

For SAML, ask the administrator to create a [custom SAML app](https://knowledge.workspace.google.com/admin/apps/set-up-your-own-custom-saml-app) called Rhizome Cloud.

| Google field | Value |
| --- | --- |
| ACS URL | Copy `SamlAcsUrl` exactly |
| Entity ID | Copy `CloudFrontOrigin` without a trailing slash |
| Start URL | Leave blank |
| Signed response | Enabled |
| Name ID format | EMAIL |
| Name ID | Basic Information → Primary email |
| App attribute | Map a single admin-managed text field to `rhizomeSubject` |

Assign each user a unique UUIDv4 in that field. Keep it across email changes. Never reuse it or let users edit it. The signed identifier and Workspace issuer bind GitHub links to a person even if an email address changes hands.

Restrict assignment to the approved pilot users in Workspace. Ask the administrator for Google's IdP metadata XML over a trusted channel. Verify the issuer and signing certificate with the administrator before trusting it. Store the complete XML as a string in the `saml_metadata_xml` field of the `PolicySecrets` JSON alongside the other policy secrets. Omit Google OAuth credentials in this mode. Keep metadata out of SSM and CI. Only the policy task receives `RHIZOME_CLOUD_SAML_METADATA_XML`.

For an empty, previously bootstrapped stack that has never served users, apply the updated `deploy/stack.yml` through a CloudFormation update change set. Set `WorkspaceAuth=saml`, preserve the other parameters and check for replacements before execution. Keep `EnableService=false` until steps 3 and 4 are ready. The image deployment script reuses the deployed template. Changing the image alone cannot select SAML. Keep populated OIDC stacks on OIDC. Encrypted GitHub links are bound to the original provider and require a separate migration before switching.

After enablement, start sign-in from Rhizome Cloud. The Workspace launcher cannot initiate a session. Verify that Google returns to the ACS and the signed-in user can link GitHub. Test an unassigned account separately. Before certificate expiry, coordinate rotation with IT, refresh the XML in the existing secret, roll the policy task and repeat sign-in. Updating Secrets Manager alone leaves a running task on its previous configuration.

Existing stacks default to `WorkspaceAuth=oidc`. For that mode, use an internal Workspace OAuth web client with `openid` and `email` and register `GoogleOAuthRedirectUri`.

### GitHub App

- Create a GitHub App (not a classic OAuth App) with repository `Contents: Read-only` and `Metadata: Read-only`.
- Set User authorization callback URL to `GitHubAppCallbackUrl` and Webhook URL to `GitHubWebhookUrl` with a random >=32-character webhook secret (subscribing to `push`, `repository`, `installation`, `installation_repositories`, `member`, `organization`, `team`).
- Generate and download the App RSA private key PEM; install the App on the specific repositories you want to enroll.

## 3. Generate authority keys & populate Secrets Manager out of band

Generate independent keys locally (never commit them or pass them through CI):
- `master_key_b64` (32 random bytes, base64)
- `policy_seed_b64` (32-byte Ed25519 seed, base64; derive 64-hex `policy_signer_hex` public key)
- `issuer_seed_b64` (32-byte Ed25519 seed, base64; derive 64-hex `issuer_public_key_hex` public key)
- `manifest_key_pem` (ECDSA P-256 private key PEM; export 65-byte uncompressed public key base64 as `RHIZOME_VERIFIER_PUBKEY`)
- `delivery_gate_key_pem` (ECDH/ECDSA P-256 private key PEM; export 130-hex uncompressed public key as `delivery_gate_pubkey_hex`)
- `internal_auth_secret` (32+ random chars shared between `cloudpolicy`, `cloudrouter`, and `cloudpublisher`)
- Separate mTLS CA + host server cert/key (`WithNitrostreamTLS`) and Router client cert/key (`nitro_ca_pem`, `nitro_client_cert_pem`, `nitro_client_key_pem` in `RouterSecrets`). (`OriginVerifySecret` is auto-generated by Secrets Manager during bootstrap.)

Populate the three Secrets Manager secrets created in Step 1 (`PolicySecrets`, `RouterSecrets`, `PublisherSecrets`) and the three SSM Parameters (`PolicyConfigParam`, `RouterConfigParam`, `PublisherConfigParam`) out of band using `aws secretsmanager put-secret-value` and `aws ssm put-parameter`.

## 4. Prepare Nitro hosts, build initial artifacts, and enable serving

1. Build `web/cloud/dist` with your pinned verifier public key and note `bundle_digest` from `web/cloud/dist/bundle-manifest.json`:
   ```sh
   (cd web && RHIZOME_REQUIRE_VERIFIER_PUBKEY=1 RHIZOME_VERIFIER_PUBKEY="<base64-65B-p256-pub>" node cloud/build.mjs)
   ```
2. Build static Linux ARM64 `cloudguest`, `recipient`, `guestinit`, `hostagent`, `relay`, and `nitrostream`, then run `Direct.Create` (passing `WithNitrostream` and `WithNitrostreamTLS`), `nitropool.PrepareE2E` (pinning `issuerPub`, `policyPub`, `deliveryGatePub`, and `bundle_digest`), and `Direct.Floor(ctx, 1)` against the stack's `VpcId`, `HostSubnetId`, `ServiceSubnetAId`, `NitroHostSecurityGroupId`, and `ObjectsBucketName`. Upload the Direct ledger to `s3://<ObjectsBucketName>/state/direct-ledger.json` and provision per-vault KMS keys with the pinned `PCR0` and derived `PCR16`.
3. Build and push the initial commit-SHA ARM64 images (`Dockerfile.policy`, `Dockerfile.router`, `Dockerfile.publisher`) to the stack's ECR repositories.
4. Enable serving and upload the immutable `web/cloud/dist` bundle to `AssetsBucket`:
   ```sh
   AWS_PROFILE=<your-child-org-profile> python3 services/rhizome-cloud/deploy/deploy.py \
     --stack rhizome-cloud \
     --image-tag "$(git rev-parse HEAD)" \
     --deployment-id "initial-$(date +%s)" \
     --enable-service \
     --assets-dir web/cloud/dist
   ```

## 5. Opt into automatic release maintenance

Once the manual child-org deployment is verified, configure the `rhizome-cloud` GitHub Environment (restricted to `main`) with:
- Variable `RHIZOME_CLOUD_AWS_REGION` = `us-east-1`
- Variable `RHIZOME_CLOUD_STACK` = `rhizome-cloud`
- Variable `RHIZOME_CLOUD_DEPLOY_ROLE_ARN` = `<DeployRoleArn from Step 1>`
- Variable `RHIZOME_CLOUD_VERIFIER_PUBKEY` = `<base64-65B-p256-pub>`

You can test `.github/workflows/rhizome-cloud-deploy.yml` via manual `workflow_dispatch` while keeping automatic release deploys disabled. When ready for every public release to maintain Rhizome Cloud automatically, also set `RHIZOME_CLOUD_STACK` and `RHIZOME_CLOUD_DEPLOY_ROLE_ARN` as **repository** variables (which enables the post-publish `rhizome-cloud` job in `.github/workflows/release.yml`). While those repository variables are unset, `.github/workflows/release.yml` cleanly skips Rhizome Cloud deployment so existing Rhizome CLI/desktop/team-api releases are unaffected. Once set, each release automatically builds, verifies, deploys, and smoke-tests Rhizome Cloud from the canonical release commit (skipping unchanged commits).
