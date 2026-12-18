# Rhizome Cloud AO reader

This is the single-controller alpha entry point for [SPEC-0151](../../../../docs/specs/technical/rhizome-cloud-ao-reader.md). For the split-authority, browser-to-VM end-to-end encrypted AWS deployment (`cloudpolicy`, `cloudrouter`, `cloudpublisher`, CloudFront OAC + VPC Origins, CloudFormation IaC, and release automation under [SPEC-0153](../../../../docs/specs/technical/rhizome-cloud-e2e-deployment.md)), see [services/rhizome-cloud/README.md](../../../../services/rhizome-cloud/README.md) and [services/rhizome-cloud/RUNBOOK.md](../../../../services/rhizome-cloud/RUNBOOK.md). The [local trial](../LOCAL.md) uses disposable identities and simulated recipients. The hosted executable has no switch for either. Merging the source does not deploy it.

## Build and check locally

From the repository root, with the pinned Go toolchain, CGO, Git and the web lockfile dependencies installed, run the following commands. The server, watcher and sealer must target the controller OS and architecture.

```sh
(cd web && ./node_modules/.bin/tsc --noEmit -p cloud && node cloud/build.mjs && node --test cloud/browser.test.mjs)
(cd tools/cloudproto/aws/cloudserver && go test -mod=readonly -race ./... && go build -mod=readonly -trimpath -o /tmp/cloudserver .)
for name in projectionwatch cloudseal; do
  go build -mod=vendor -tags fts5 -trimpath -o "/tmp/$name" "./tools/cloudproto/cmd/$name"
done
```

Use a private artifact directory for service execution. The build paths above are temporary. Install the two helpers there and serve only the generated `web/cloud/dist` directory. The guest, recipient and host bridge have different build targets in the [Nitro pool guide](../nitropool/README.md). Ship the guest and client together because the signed handshake includes a per-lease model public key.

## Boundaries

| Component | Responsibility |
| --- | --- |
| `web/cloud` | Shares Rhizome UI components and styles. The browser receives the authorized note directory (paths, titles, collections, link targets and opaque handles), selected note text and an HttpOnly session cookie. It gets no OAuth or provider credential. |
| `cloudserver` | Terminates TLS, authenticates AO members, links GitHub App identities, maintains an encrypted catalog, verifies webhooks, checks read permissions and signs bounded model turns. It is trusted with plaintext and signing material. |
| Git, `projectionwatch`, `cloudseal` | Keep the real writable checkout private. Index the safe Markdown projection of committed blobs. Preserve local edits. Verify and encrypt a consistent SQLite snapshot. |
| `nitrostream`, Firecracker, `guestinit`, `cloudguest`, `recipient` | The host forwards a private stream to a Nitro Sandbox. The recipient binds one vault in PCR16. The issuer verifies PCR0, PCR16 and the recipient before wrapping the revision key. Firecracker runs the confidential VM. |
| [Model broker](../modelbroker/README.md) | A private Go Lambda holds the OpenAI credential. It checks both signatures and fresh approval, then atomically consumes the request and reserves spend. |

The service must run as one writer on an encrypted private volume. Protect the raw checkout, projection, Git mirror, journal, browser account links, OAuth secrets, logs, backups and issuer keys. A compromised controller or publisher can expose note content. Guest isolation does not protect plaintext already at those endpoints. Do not log callback queries, cookies, request bodies, notes or model output.

The AO Google Workspace check lasts at most an hour. GitHub user links require a fresh link within eight hours or sooner on token expiry. Signed changes invalidate cached repository access for open vaults. A missed change can leave a successful proof usable for up to one hour. Model requests require fresh access to the published commit. The browser checks the current generation every five seconds while active. A server-side revocation cannot recall bytes already delivered. Enabling chat allows the selected note and question to leave Rhizome for OpenAI. The current limit is 32 KiB per note and 4 KiB per question. There are no tools, conversation history, attachments or model selection.

## Configuration for a separately authorized rehearsal

Use absolute paths. The `-config` argument points to a private JSON file (mode 0600). Keep secrets on protected mounts outside the repository and data volume. Unknown fields are rejected. `-check` validates local files and enrollment only. It makes no SDK, GitHub or OpenAI calls. Starting without `-check` accesses AWS and starts readers, so it requires deployment approval.

| JSON fields | Required values |
| --- | --- |
| `Origin`, `Listen`, `Certificate`, `TLSKey` | Exact HTTPS origin with no trailing slash, bind address with port, matching PEM chain and private key. Use TLS 1.3 directly or pass TCP through. Preserve Host. |
| `Root`, `Assets`, `Artifacts`, `MasterKeyFile` | Existing mode 0700 state directory, isolated read-only Cloud build, trusted helper directory and a separate file containing 32 random bytes. Keep the same master key and origin across restarts. Changing either requires migration. |
| `GoogleClientID`, `GoogleClientSecret`, `GitHubClientID`, `GitHubClientSecret`, `GitHubAppID`, `GitHubAppKeyFile` | Google OIDC web credentials, GitHub App user credentials, numeric app ID and path to the App RSA private key. Register exact callback paths `/auth/google/callback` and `/auth/github/callback`. Use read-only contents access. |
| `WebhookSecret` | GitHub webhook secret of at least 32 random characters. Send signed JSON deliveries to `/webhook`. Subscribe to pushes, repository and installation changes and access removals supported by [ingress](../../internal/ingress/classify.go). |
| `Nitro` | [Prepared pool configuration](../nitropool/README.md#configuration) in us-east-1. Omit `VaultKeys`. Use the pinned release image, dedicated mTLS credentials, existing private Direct ledger, and a separate raw 32-byte signing seed. |
| `Vaults` | Array of 1–128 entries with numeric `InstallationID`, `OwnerID`, `RepoID`, literal `Branch` and distinct same-account `KeyARN`. The KMS policy uses the vault ID from [BindingOpaqueKey](../../internal/ghsource/validate.go). The picker requires both this enrollment and the user's own GitHub access. |
| `Broker` | Optional object with `AliasARN` ending in `:live`, `AuthorityTable` and `SignerFile` pointing to an independent 32-byte Ed25519 seed. The broker must pin the corresponding public key. Omit the object to disable chat. Never set an OpenAI credential on the server. |

The service uses the AWS SDK identity chain. Restrict the controller role to the prepared inventory and the broker's issuer permissions. The host role must have no access to user tokens, the issuer, the broker, the authority table or the model key. Reserve the budget and secret for the broker role only. Do not give the controller permission to create or terminate hosts. The alpha uses one or two prepared hosts, pools empty guests, expires idle readers and preserves one slot for a replacement. It cannot scale the actual EC2 inventory. After an unclean stop reconcile outstanding launches and sandbox records before restart.

Hardware measurements, IAM and KMS enforcement, certificate rotation, real OAuth flows, webhook delivery, API quotas, account cleanup and provider billing require separate live verification. The synthetic test budget is not a production spend policy.
