# Bounded security checks for server-side Particles

These five independent TLA+ models test proposed protocols in [the architecture draft](../architecture.html). The models describe a small set of possible participants and actions. TLC explores their possible orderings. A successful run establishes only the named properties for that model, its assumptions and finite bounds.

## Reproduce the evidence

Run from the repository root with Python 3.10+ and Java 11+. The runner checks the SHA-256 of the pinned tla2tools 1.7.4 jar before use. See [the evidence](EVIDENCE.md) for the exact tool versions, digest, outcomes and state counts.

```sh
tools/cloudproto/formal/check --list
tools/cloudproto/formal/check --spec KeyIsolation RevocationAndDelivery
tools/cloudproto/formal/check --out /tmp/cloudproto-formal-traces
tools/cloudproto/formal/check --write-evidence
```

The last command regenerates the evidence only after a successful full run. The runner builds configurations from its check catalog. Use the retained run.cfg and tlc.out for each individual trace.

- **Safety runs** must finish without a violation. Each run lists the rules checked together.
- **Covers** are deliberately inverted properties. A counterexample shows the requested history can actually happen. For example, one viewer can lose access while an authorized peer still receives a report.
- **Negative controls** weaken a rule and require TLC to violate a specific invariant. Some protections overlap. We explicitly disable redundant safeguards in selected runs to test each layer in isolation.
- **Assumption checks** show what depends on the environment. Turning off confidential memory isolation lets the host see guest secrets in the model. That test says nothing about the hardware implementation.

## [Key release](KeyIsolation.tla)

Two Particles share a hostile host with three possible guests. A can supply hostile code. The host can relay challenges, start an extra approved launcher with B’s binding or substitute a different image. The model allows up to three host operations, one challenge for A and two for B, with rotation before consumption. Each Particle has one assignment. B’s can retire.

A matching image and Particle measurement alone cannot distinguish two genuine copies of B. The issuer checks the attested public key against a key independently enrolled for that assignment. Correct enrollment is an assumption. An implementation that trusts the first response from the shared host does not meet it. The model treats keys as symbolic identities, with a separate image check even for the enrolled slot.

The issuer must conditionally consume the current challenge and mark the assignment spent before requesting decryption. The model treats this decision and submission as one transition. Each Particle has a single assignment identified by its pinned key for the duration of the run. Subsequent enrollment and key reuse across assignments are outside the claim. KMS evaluates the measurements separately. Retirement can occur while KMS is processing that authorized request. The resulting envelope may arrive after retirement. The model forbids new authorizations for retired assignments, not completion of an already authorized one. A failed submission can cost the assignment its only attempt.

The KMS-only PCR16 check deliberately removes both the issuer’s PCR16 check and the recipient pin. It exercises KMS rejection of a mismatched Particle. It does not claim that KMS alone distinguishes duplicate guests with identical measurements.

## [Revocation and delivery](RevocationAndDelivery.tla)

Two viewers, two Particles, two requests, up to two assignment generations on A, two time ticks and one forged reply suffice to exercise revocation, reassignment, expiry and reply substitution. A relay may present an authentic response to a different request. The gate checks the symbolic message authentication key and compares request identity, Particle, assignment and digest.

The authoritative access decision can change between admission and release. Both delivery models treat the final check and irrevocable release as one atomic event. The split-send controls queue a checked response and permit other events before release. Revocation can then intervene in both models, and a move or expiration can intervene in dashboard delivery. A real implementation must serialize the release decision with revocation or specify a weaker guarantee. Receipt at the browser can occur later. It assumes an honest delivery gate and unforgeable session authentication. It excludes upstream notification delay, permission caches, bytes already released and a malicious endpoint lying about response content.
## [Single writer and crash recovery](SingleWriterRollback.tla)

Three VM slots share one manifest. The model permits up to three writes, three sequence increments and three ownership epochs. One replacement can stage at a time. The host may replay any retained snapshot. The manifest service checks the current owner and epoch, expected parent sequence and durable snapshot before acknowledging a commit.

The model trusts the authenticated manifest read, commit request and acknowledgment path. The host can select snapshots to replay but cannot delete retained versions, forge a save receipt or change the manifest. With one active writer and a current-head check at cutover, omitting the parent-sequence check alone does not violate the modeled invariants. Omitting the initial load check allows stale staging but the cutover check still blocks activation.

The handoff control removes the check that the replacement still holds the latest version at cutover. A save between loading and switching owners can then cause rollback even if the replacement initially loaded the right snapshot. The crash cover requires a committed write, a later dirty write lost on crash, rejection of an older snapshot, recovery and a successful commit in the recovered epoch.

Recovery here reopens the current committed snapshot. The model excludes operator-directed restoration of historical contents, deletion of retained objects and client retry behavior after losing an acknowledgment. It assumes honest writers running the save protocol. A malicious app can corrupt the contents of its own next authorized save.

## [Release and access policy](DeploymentAccess.tla)

The model permits two deployments and three owner actions, with two Particles, two viewers and four possible bundles. The release approver binds an exact bundle to capabilities, key, database and origin. An authorized build can still contain malicious code. No property evaluates its behavior.

The deployment service checks the approved tuple and current capabilities at activation. The broker checks permission again at use. Revocation does not rewrite a running VM or erase data it already has. A staged release cannot restore a revoked capability just because the owner signed that build previously. Separate owner changes to viewers persist across deployment. The launcher must reject a substituted bundle, including a previous build presented in place of the active one.

RunningBundleMatchesActiveDeploy compares a VM with the release approved for its launch version. Activating another version does not evict that VM. An older release can be activated again if still approved and entitled. Only A accepts deployment submissions. The model assumes authenticated publisher and owner identities, correct authorization to target A, and an authentic current version-to-bundle mapping at launch. It checks activation and runtime guards, not who may submit a release for B. The model assumes trusted owner decisions and synchronous access to current policy. It leaves approval expiration, delayed propagation, already-dispatched operations and cryptographic implementation outside the state space.
## [Paid API calls](ApiBrokerBudget.tla)

The model uses two Particles, two VM identities, two request IDs, two workers, three clock ticks and up to three challenges. A hostile A can supply a different Particle, payload or price to the broker. The model assumes an authoritative VM assignment, unforgeable signed fields and access to the provider secret restricted to the broker. It does not test secret storage.

Separate configurations exercise four cases.

| Scenario | Per-app budget | Shared budget | Calls per app | Cost per call |
| --- | ---: | ---: | ---: | ---: |
| Two requests for A | 10 | 20 | 2 | 7 |
| A and B compete | 20 | 12 | 2 | 7 |
| Rate limit | 20 | 30 | 1 | 4 |
| Retry after timeout | 20 | 30 | 2 | 4 |

Costs are abstract units. The first three covers require two distinct approvals to overlap before a reservation. Only the named limit blocks the second request. The fourth requires a retry of the same ID after a provider timeout with enough budget and call allowance for a second charge. A fixed counter models one rate window. Window rollover and ledger cleanup are outside the model.

The transaction checks the grant and approval deadlines independently. NoCallOnExpiredApproval and NoCallOnExpiredGrant refer to validity at reservation. Neither rechecks at network transmission. API revocation is per Particle, without per-viewer routing. One model tick represents an ordering point, not a real duration. An approval issued before revocation can still be consumed afterward until its deadline. A reserved call can also be sent after revocation. The model assumes honest invocation of B’s grants and excludes theft of a valid B grant by A or the host. The delivery gate can withhold the answer but cannot undo disclosure to the provider. A used ID prevents a second reservation while its record is retained. This does not imply exactly-once processing by an external service.
## What remains outside the models

- The issuer, policy authority, deployment approval path, commit service and ledger are trusted off-host. Selected checks deliberately model a dishonest authorizer Lambda. A fully compromised control plane is outside the claim.
- Cryptography is symbolic. The checks assume Nitro memory isolation, signed measurements, correct locking of the assignment register, KMS recipient wrapping, appropriate IAM restrictions, immutable retained S3 versions and linearizable conditional updates to the authoritative records.
- The models do not establish that the actual Go code, AWS configuration or browser implements these transitions. They do not model the browser handshake, resource quotas, provider failures in full, backup retention or administrative key deletion.
- Each module uses its own state space. The runs do not prove safe composition across modules, arbitrary system sizes, freedom from side channels, availability or eventual progress. TLC deadlock checking is disabled. A hostile host can stop serving requests.
