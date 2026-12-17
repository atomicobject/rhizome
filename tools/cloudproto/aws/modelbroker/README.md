# Private hosted answer broker

The root controller depends only on [modelcall](../../internal/modelcall/client.go). A trusted issuer built outside the root Go module creates the client with `modelbroker.NewClient(aliasARN, issuerSigner, lambda.NewFromConfig(cfg))`. The signer implements `crypto.Signer` with a dedicated Ed25519 key. The Lambda knows its public key. Only the Lambda reads the provider secret.

## Issuer contract

Call `client.Ask(ctx, turn, signGuest, authorize)` once per authenticated turn. Build the evidence from authorized guest reads. Never accept a serialized turn, evidence, subject, guest key, or signing instructions from the browser. Use the stable AO subject for billing. `Epoch` is the subject revocation epoch. `Lease` must identify a unique attested assignment, including its lease epoch. Never reuse lease or session identifiers.

The authorization callback checks the same authenticated session, subject epoch, Cognito and Verified Permissions decisions, fresh GitHub access to the exact revision, active guest assignment, and explicit consent for this vault. The client checks before guest signing, before issuer signing, and before delivering an answer. The guest signs the digest prefixed with `rhizome-model-turn-v1\x00`. The nonce identifies the turn. Both signatures bind the full turn and the hash of the exact provider request.

The alias accepts one canonical JSON envelope with a lifetime of at most 30 seconds. It returns one JSON string of up to 32 KiB. Render that string as text, with no Markdown, HTML, links, images, or tool execution. The provider can see the question and evidence. Revocation cannot retract data already sent.

## Durable authority

The trusted lifecycle service owns the authority table. This integration is required before enablement. The local SQLite controller does not populate the table. An empty table denies all calls.

`modelbroker.AuthorityBindings(turn)` returns three pairs of DynamoDB string attributes, keyed by `pk` with value `bindingHash`. Each row also needs `allowed` (Boolean true) and `validUntil` (numeric Unix seconds covering the entire grant). The key prefixes distinguish the records.

| Prefix | Required state |
| --- | --- |
| `subject/` | The current AO subject epoch is active. |
| `session/` | This session is live for the subject, epoch, vault and repository, with explicit model consent. |
| `lease/` | The assigned guest key, lease, generation, repository and revision match the active vault publication. |

Publish those records under the lifecycle service's ownership checks. Fence the old records before acknowledging revocation, loss of consent, handoff or logout. Advance the subject epoch on revocation, including consent withdrawal, so re-enabling access cannot revive old grants. Never recreate authority as a side effect of asking a question.

The Lambda checks all three records, inserts the nonce once, and charges the subject and global counters in one DynamoDB transaction. Limits are positive integer millionths of a US dollar over the ledger's lifetime. The global limit must cover the subject limit. At the supplied standard rates of $2 and $10 per million input and output tokens, the reservation is `2 * (serialized request bytes + 4096) + 10 * 4096` microdollars. The extra input allowance covers framing. There are no automatic resets or refunds. Only nonce rows expire.

## Offline verification

Run `./test-local.sh` with the cached DynamoDB Local image. It runs the race suite with a disposable loopback database, synthetic keys and intercepted HTTP. Run `GOPROXY=off go test -race -count=1 ./...` to skip the Docker test.

[stack.yaml](stack.yaml) declares an empty Secrets Manager secret, a dedicated KMS key and alias, two tables, and a versioned arm64 Lambda. The issuer role gets invoke permission only on the live alias. The handler rejects unqualified invocation. Account operators must exclude other IAM invocation grants and provision the lifecycle writer separately. Each configuration change requires a new release identifier. The stack has no public endpoint. Deployment, account setup, secret provisioning, and real model calls require separate authorization.
