# Local hosted reader trial

Run from the repository root on macOS or Linux. Use Go with CGO, Git, Docker with Linux arm64 support, Python 3.12 via uv, Node and the web checkout's Playwright Chromium installation. The build uses the pinned Python requirements and the existing guest builder. Initial setup can download public packages and builder images. The trial uses local bare Git, synthetic identities and a test recipient. It needs no GitHub login or AWS credentials.

```sh
tools/cloudproto/aws/run-local.sh test
tools/cloudproto/aws/run-local.sh bench
```

The test command exercises a synthetic repo and a real local browser. It runs the hosted server on IPv4 loopback for the duration of the test. Browser session tokens travel on a private pipe. Only the test harness writes to the disposable fixture origin. An application user cannot edit the vault, invoke a task or execute repository code. No live model is configured.

The benchmark runs the previous mailbox path and the prebooted path with equivalent sealed inputs. Compare first verified search and note retrieval separately from steady-state requests. Neither arm measures live GitHub, IAM, KMS, Nitro hardware or cross-region network latency. Keep the machine free of concurrent builds while collecting timings.

## What changes on a push

1. A verified delivery tells the controller to check the configured branch. The journal stores a delivery ID and routing kind. Only the authenticated connector resolves a revision. Duplicate notifications coalesce. Periodic and wake checks recover from missed events.
2. The publisher keeps the real Git checkout on private storage. Local changes can block a fast-forward without entering the index. The service copies only approved committed Markdown into a separate projection. Repository configuration never controls the indexer.
3. A private [watcher process](../cmd/projectionwatch/main.go) runs Rhizome without a web listener. Its synchronization barrier checks files against persisted metadata even if an OS event was missed. The publisher verifies the packaged index and note bytes before selecting a revision.
4. A spare reader proves its assignment before receiving keys. Refresh uses a replacement reader. One [journal transaction](publication.py) advances the generation, swaps the lease and records the notification. Old handles become stale. On failed preparation the prior snapshot remains available while access and history still permit it.
5. The dedicated hosted page receives an invalidation and refetches its current selection. The server authorizes reads and notifications against the linked user. A user losing access cannot revoke a peer's grant.

## Boundaries

The local controller, publisher and hosted server are trusted. The controller holds a private local wrapping key and can decrypt the simulated vault. The hosted server sees returned plaintext. A Docker process with a test recipient exercises protocol behavior without providing confidential computing. Never install this test image in a live fleet. An actual deployment must verify measurements against real attestation documents and prove that the KMS policy denies wrong recipients.

Only test directories are cleaned up by the trial. Keep a real checkout and its controller storage outside any disposable VM or projection. Retain the checkout if its status is ambiguous. Never discard local work to restore service. This trial provides no user write API, GitHub write token, live assistant, production authentication endpoint or deployment.
