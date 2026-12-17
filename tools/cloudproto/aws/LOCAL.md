# Local hosted reader trial

Run from the repository root on macOS or Linux. Use Go with CGO, Git, Docker with Linux arm64 support, Node and the web checkout's Playwright Chromium installation. The trial builds Go executables and starts Chromium through Node. Only the benchmark builds the full Rhizome CLI to generate synthetic fixtures. Initial setup can download public packages and builder images. The trial uses local bare Git, synthetic identities and a test recipient. It needs no GitHub login or AWS credentials.

```sh
tools/cloudproto/aws/run-local.sh test
tools/cloudproto/aws/run-local.sh bench
```

The test command exercises a synthetic repo and a real local browser. It runs the hosted server on IPv4 loopback for the duration of the test. Browser session tokens travel on a private pipe. Only the test harness writes to the disposable fixture origin. An application user cannot edit the vault, invoke a task or execute repository code. No live model is configured.

The benchmark runs the previous mailbox path and the prebooted path with equivalent sealed inputs. Compare first verified search and note retrieval separately from steady-state requests. Neither arm measures live GitHub, IAM, KMS, Nitro hardware or cross-region network latency. Keep the machine free of concurrent builds while collecting timings.

## Capacity and latency

The [pool](../internal/warmpool/config.go) defaults to one ready host, two spare guests, four slots per host and a two-host cap. It requests the next host when one usable slot remains and reserves the last slot at the cap for a handoff. After 15 minutes of sustained surplus it can move a reader onto a fuller host and retire the empty one. Set `Floor = 0` to allow the last host to retire when idle. An arriving request can still wait for a boot. The local trial simulates hosts and runs the reader processes in Docker.

The [comparison](../internal/trials/compare.go) times the first verified search and read starting at claim. Preboot and publication happen before that timer. Warm admission time runs from request entry to the first authorization callback, after transport slot acquisition. It includes local validation and scheduling. Each measured batch uses mixed unique searches, broad searches and reads. Raw times exclude the live access checks.

The [controller](../internal/controller/access.go) caches a positive GitHub decision for at most one hour from the start of validation. Reads check permission at admission and again before delivery. Warm reads on the same publication need zero GitHub requests. A cache miss in the single-page fixture took six requests. Publication, reader activation and key release require fresh proof. Branch polling and webhook handling run separately.

A signed membership event invalidates the affected user immediately on receipt. If delivery fails, revoked access may persist until the earlier of credential expiry or the one-hour deadline. An expired permission cannot survive an outage or rate limit. Cache entries never survive a restart or a change to the link, reader or publication.

## What changes on a push

1. A verified delivery tells the controller to check the configured branch. The journal stores a delivery ID and routing kind. Only the authenticated connector resolves a revision. Duplicate notifications coalesce. Periodic and wake checks recover from missed events.
2. The publisher keeps the real Git checkout on private storage. Local changes can block a fast-forward without entering the index. The service copies only approved committed Markdown into a separate projection. Repository configuration never controls the indexer.
3. A private [watcher process](../cmd/projectionwatch/main.go) runs Rhizome without a web listener. Its synchronization barrier checks files against persisted metadata even if an OS event was missed. The publisher verifies the packaged index and note bytes before selecting a revision.
4. A spare reader proves its assignment before receiving keys. Refresh uses a replacement reader. One [journal transaction](../internal/controller/journal.go) advances the generation, swaps the lease and records the notification. Old handles become stale. On failed preparation the prior snapshot remains available while access and history still permit it.
5. The dedicated hosted page receives an invalidation and refetches its current selection. The server authorizes reads and notifications against the linked user. A user losing access cannot revoke a peer's grant.

## Publishing and recovery

The hosted snapshot includes regular non-executable Markdown from the verified tip. The projection skips hidden paths, Rhizome infrastructure directories such as vendor and build, and system CONTEXT.md files. The checkout contains the underlying tracked files. Unsafe incoming trees block advancement. Once the next safe commit arrives, the worker retries. After a history rewrite a previously published commit is ineligible for new reads. Disconnects and replacements require a new lease.

When the local working tree is dirty or divergent, the publisher can still prepare a safe revision from committed blobs. To inspect it call `Publisher.Status(ctx)` on the private [checkout](../internal/publisher/publisher.go). The operator-only `Publisher.Recover(ctx, commit)` preserves the existing tree below the checkout root's retained directory and creates a new one from the verified commit. Never automate removal of retained trees. The four-generation browser test uses this separation to check that an unpublished edit remains byte-identical after a rename and deletion upstream.

Pass `Controller.Enqueue` to [ingress.New](../internal/ingress/webhook.go). This lets the controller deduplicate the delivery and invalidate affected grants in the same transaction. Map subjects to stable numeric GitHub user IDs from verified links. A direct membership event can invalidate one person's pending request. Queue messages omit those IDs. On such an ambiguous signal the controller rechecks all linked subjects while retaining the reader. Only a successful remote check can repopulate an invalidated entry.

## Boundaries

The local controller, publisher and hosted server are trusted. The controller holds a private local wrapping key and can decrypt the simulated vault. The hosted server sees returned plaintext. A Docker process with a test recipient exercises protocol behavior without providing confidential computing. Never install this test image in a live fleet. An actual deployment must verify measurements against real attestation documents and prove that the KMS policy denies wrong recipients.

Only test directories are cleaned up by the trial. Keep a real checkout and its controller storage outside any disposable VM or projection. Retain the checkout if its status is ambiguous. Never discard local work to restore service. This trial provides no user write API, GitHub write token, live assistant, production authentication endpoint or deployment.
