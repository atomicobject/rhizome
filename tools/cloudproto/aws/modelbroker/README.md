# Private hosted answer broker

The root controller depends only on [modelcall](../../internal/modelcall/client.go). A trusted issuer built outside the root Go module creates the client with `modelbroker.NewClient(aliasARN, issuerSigner, lambda.NewFromConfig(cfg), authorityTable, dynamodb.NewFromConfig(cfg))`. The signer implements `crypto.Signer` with a dedicated Ed25519 key. The Lambda knows its public key. Only the Lambda reads the provider secret.

## Issuer contract

Call `client.Ask(ctx, turn, signGuest, authorize)` once per authenticated turn. Build the evidence from authorized guest reads. Never accept a serialized turn, evidence, subject, guest key, or signing instructions from the browser. Use the stable AO subject for billing. `Epoch` is the subject revocation epoch. `Lease` must identify a unique attested assignment, including its lease epoch. Never reuse lease or session identifiers.

The authorization callback checks the same authenticated session, subject epoch, verified AO Google identity and current catalog membership, fresh GitHub access to the exact revision, active guest assignment, and explicit consent for this vault. The client runs `authorize(ctx)` before guest signing, before issuer signing, while approving the live invocation challenge, and before delivering an answer. The guest signs the digest prefixed with `rhizome-model-turn-v1\x00`. The nonce identifies the turn. Both signatures bind the full turn and the hash of the exact provider request.

The alias accepts one canonical JSON envelope with a lifetime of at most 30 seconds. It returns one JSON string of up to 32 KiB. Render that string as text, with no Markdown, HTML, links, images, or tool execution. The provider can see the question and evidence. Revocation cannot retract data already sent.

## One-time invocation challenge

Every synchronous invocation proves live controller authority through a one-time challenge in the `Authority` DynamoDB table, with no chat input or secrets stored in DynamoDB:

1. After verifying the alias, grant window, canonical payload, and both Ed25519 signatures, the Lambda writes a random 32-byte challenge to `pk = challenge/<nonce-hex>` via conditional `PutItem` (`attribute_not_exists(pk)`), bound to `grantDigest` (SHA-256 of the canonical grant and provider request body) with TTL `purgeAt` (`Expires + 300`).
2. While `Invoke` is active, the trusted Go client polls `challenge/<nonce-hex>` with strongly consistent reads (`ConsistentRead: true`) and bounded backoff for a short bounded wait. When the row appears, it verifies `grantDigest` matches and that no approval exists yet, re-runs the live `authorize(ctx)` callback, and conditionally updates that exact challenge (`approved = true`, `approvedUntilMs <= min(now + 2.5s, Expires * 1000)` — never exceeding 3 seconds or the signed grant expiry).
3. The Lambda polls `challenge/<nonce-hex>` with strongly consistent reads and bounded backoff, verifies the provider secret and KMS binding, and executes one DynamoDB `TransactWriteItems` transaction that atomically:
   - deletes (consumes) the `Authority` row only if `grantDigest`, `challenge`, `approved = true`, and `now < approvedUntilMs <= min(now + 3s, Expires * 1000)` all match,
   - inserts `nonce/<nonce-hex>` into `Ledger` once (`attribute_not_exists(pk)`), and
   - charges the subject and global counters in `Ledger`.

Limits are positive integer millionths of a US dollar over the ledger's lifetime. The global limit must cover the subject limit. At the supplied standard rates of $2 and $10 per million input and output tokens, the reservation is `2 * (serialized request bytes + 4096) + 10 * 4096` microdollars. The extra input allowance covers framing. There are no automatic resets or refunds. Both `Authority` challenge rows and `Ledger` nonce rows expire via DynamoDB TTL (`purgeAt`); spend counter rows never expire.

The template separates IAM permissions.
- Only `IssuerRoleName` can approve an existing challenge (`dynamodb:GetItem` and attribute-restricted `dynamodb:UpdateItem` on `Authority`, with no `PutItem`, `DeleteItem`, or `Ledger` access).
- Only `ExecutionRole` can issue challenges (attribute-restricted `dynamodb:PutItem` excluding `approved` and `approvedUntilMs`), consume them inside `TransactWriteItems` (`dynamodb:DeleteItem` with `dynamodb:EnclosingOperation = TransactWriteItems`), reserve spend in `Ledger`, and read the provider secret.

## Offline verification

Run `./test-local.sh` with the cached DynamoDB Local image. It runs the race suite with a disposable loopback database, synthetic keys and intercepted HTTP. Run `GOPROXY=off go test -race -count=1 ./...` to skip the Docker test.

[stack.yaml](stack.yaml) declares an empty Secrets Manager secret, a dedicated KMS key and alias, two TTL-enabled tables, and a versioned arm64 Lambda. The issuer role gets invoke permission only on the live alias plus challenge approval access on the authority table. The handler rejects unqualified invocation. Account operators must exclude other IAM invocation grants. Each configuration change requires a new release identifier. The stack has no public endpoint. Deployment, account setup, secret provisioning, and real model calls require separate authorization.
