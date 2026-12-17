---
type: EffortNote
id: "EFF-2026-12-17-06-39"
aliases: ["EFF-2026-12-17-06-39"]
name: "Rhizome Cloud warm readers and GitHub sync"
created-at: "2026-12-17T11:39:49Z"
status: complete
summary: "Open one-use readers from spare capacity and publish verified branch revisions to authorized subscribers."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-warm-readers-and-github-sync|SPEC-0150]]"]
closed-at: "2026-12-17T16:23:48Z"
pull-requests: ["#265"]
---

# Rhizome Cloud warm readers and GitHub sync

## Scope

Extend the read-only [AWS experiment](2026-12-16-16-26-rhizome-cloud-aws-feasibility.md) under tools/cloudproto. Deliver a runnable, integrated path from a signed push to an authorized view refresh, plus a faster path from spare VM to verified first read. Use a real watched working tree now. Preserve edits for a future writer. No push, real customer repository, production deployment, team gateway changes or model keys. Leave the earlier experiments reproducible.

## Spec Set (Frozen)

- [[docs/specs/technical/rhizome-cloud-warm-readers-and-github-sync|SPEC-0150]] (last updated 2026-12-17)

## Stories In Scope (Frozen)

- [[docs/specs/technical/rhizome-cloud-warm-readers-and-github-sync#^SPEC-0150-US1|SPEC-0150-US1]]: An authorized person can claim a prebooted reader without exposing the previous or next vault.
- [[docs/specs/technical/rhizome-cloud-warm-readers-and-github-sync#^SPEC-0150-US2|SPEC-0150-US2]]: The operator can preserve spare readers during normal demand and retire fragmented capacity.
- [[docs/specs/technical/rhizome-cloud-warm-readers-and-github-sync#^SPEC-0150-US3|SPEC-0150-US3]]: A person with current GitHub access sees the published revision for the configured repository and branch.
- [[docs/specs/technical/rhizome-cloud-warm-readers-and-github-sync#^SPEC-0150-US4|SPEC-0150-US4]]: A subscriber sees one coherent transition after a successful update and can recover after missing a notification.
- [[docs/specs/technical/rhizome-cloud-warm-readers-and-github-sync#^SPEC-0150-US5|SPEC-0150-US5]]: A hosted reader can search and open published notes without granting mutation or code execution to the browser or an assistant.

## Spec Coverage Checklist

US1 covers batches 1, 2 and 5. US2 covers 1 and 5. US3 covers 3 through 5. US4 covers 4 and 5. US5 covers the initial integration and batch 5.

## Plan

### Go migration amendment

Drew wants to reduce supply chain exposure and runtime complexity. Use Go for all hosted processes, AWS functions, control and publication logic, host tools and the experiment driver. Retain the browser assets and Node-based browser automation. Treat native Git, CGO SQLite, Docker and OS tools as dependencies. Pin Go dependencies and limit them to the processes that need them. Never load Python from Go. Check the final artifacts and entry points for Python dependencies.

1. Keep the existing protocol, Go guests and safety controls. Separate publisher, GitHub access, hosted HTTP, placement, journal and encrypted transport behind [controller contracts](../../tools/cloudproto/internal/hosted/contracts.go). One writer owns each journal. Test with synthetic identities and repositories.
2. Exercise signed delivery, permission caching, identity and revision fences, checkout preservation, replacement, two Chromium sessions, and the real Docker guest. Retain the v1 mailbox comparison and verify exact results under concurrency.
3. Port AWS identity, attestation, workload adapters, host preflight, cleanup, rehearsal, budget and recovery. Compare with the earlier offline conformance tests. Keep destructive paths disabled during verification. Test inventories and denials with fixtures. Require explicit scoped safety checks before any future live use.
4. Retire earlier Python prototypes only after Go parity is demonstrated. Ensure commands, builds, deployment templates, code, tests and operator docs agree. Record exceptions and keep a fallback reference where parity is incomplete. Local and Docker only. No live account, rollout, push or PR.

### One-hour GitHub permission amendment

For US3, use an absolute one-hour cache of positive GitHub decisions on reads, searches and subscriptions to the same active publication. Keep checks at admission and delivery. Revalidate on expiry or a change of credential, subject epoch, binding, reader or revision. Deny if revalidation fails. Invalidate affected permissions as part of processing verified webhook signals. If a signal is lost, a user may retain access for the remaining lifetime. Keep fresh remote checks for reader activation, key release and publication. This supersedes the requirement below to contact GitHub on every warm check. Retain local and Docker testing only.

### Revision 2

The [runtime watcher](../reference/subsystems/vault-runtime.md) owns local reconciliation. [Web subscriptions](../reference/subsystems/web.md) invalidate consumer state. The experimental reader opens a sealed SQLite index and Markdown bytes. It has neither Git nor a watcher. Keep the real watched checkout and its safe indexing projection in the trusted publisher, outside the untrusted EC2 parent. Keep the reader disposable. The first release allows no user writes. A later write service would need durable unpublished edits and a separate write authorization contract.

### Contracts fixed by this plan

- One controller owns placement and a durable per-vault record of repository binding, desired commit, published generation and object digest, stale or blocked reason, lease epoch and active recipient. Use one private controller SQLite database on durable local storage. Conditionally update assignment, ownership, published generation and the event outbox in one transaction. Keep controller state independent of readers and checkouts. Restart invalidates abandoned ownership before any key or result. Never trust a host, webhook or callback to choose an identity, upstream URL, target path, key or revision.
- The trusted GitHub connector binds an installation, numeric owner and repository IDs and a single configured branch. A verified subject maps explicitly to a GitHub user ID. Use a GitHub App user token with Contents read access for permission checks, installation credentials scoped to one repo for acquisition. No identity by email. Keep credentials in the connector and out of Git arguments, worktrees, guests, logs and messages. Retain the independent Cognito/Verified Permissions checks. Reject on any denial, fault, expiry, identity transfer or revoked generation. The integration test injects synthetic linked identities and a strict fake GitHub endpoint. No real login flows, customer traffic or account registration.
- Keep provider-neutral policy and lifecycle separate from GitHub, SQS and Nitro adapters. Reuse existing crypto, snapshot verification, budget and cleanup controls. No shared IAM changes, debug guests, relaxed measurements, direct model calls, checkout of executable repo configuration, Git hooks, filters, submodules, credential helpers or module execution. The service-owned Git checkout lives on durable private storage independent of VM and projection lifetimes. Only projections and test fixtures are disposable. No cleanup path may delete a checkout holding local work or whose status is uncertain. Use an allowlisted environment, pinned trusted CLI, private paths and resource limits. The test origin is a temporary local bare repository.

### Hosted read-only mode

Build a dedicated server and page under tools/cloudproto. Do not mount the local web application or any of its handlers. This trusted server terminates the encrypted guest session and sees the returned plaintext. It registers only published search, note read, capability, status and revision subscription operations. Reject unknown operations by default. Build the advertised operations, tool list and dispatch checks from the same server policy. Bind subject, vault and generation on the server. Never accept a client-supplied capability or read-write override. A hosted reader receives neither the checkout mount nor repository credentials. Only the private publisher may advance a clean tree and write its derived index. Local desktop and CLI behavior stay unchanged.

Use that policy to show a read-only label and omit editing, save, task and action controls, including shortcuts, context menus and deep links. Render untrusted notes inertly. Keep local agent harnesses, repository views, plugins, code mode, arbitrary MCP servers, child agents and scheduled tasks disabled. Test a synthetic assistant that can request only search and read through the same enforcement. Probe direct HTTP, tool calls and forged options with no mutation, external execution or provider access. The initial hosted UI has no live assistant or model picker.

### Future hosted assistant requirements

Use a bounded tool loop and a separate Go Lambda for OpenAI, independent of the authorizer and the Voyage and Jev brokers. This is a future requirement only. No live model calls, deployment or new account setup in this effort.

- Restrict [Lambda invocation](https://docs.aws.amazon.com/lambda/latest/dg/lambda-permissions.html) to a dedicated service role on the exact broker alias. No public endpoint. Browsers, EC2 parents, sandboxes and the login Lambda cannot invoke it directly. IAM limits who can reach the function. The broker independently validates each call before any provider request.
- The trusted issuer verifies a fresh authenticated user turn, current GitHub access, Cognito and Verified Permissions, the subject epoch and the active attested reader lease. Require explicit permission to send that vault's content to a model. Issue a short-lived signed single-use grant bound to broker audience, subject, session, turn, repository, vault, revision, generation, lease epoch, guest public key, operation, model, effort, token ceiling, canonical payload digest and nonce. Never sign arbitrary caller-supplied context. Require the assigned VM to prove possession of a private key generated inside the guest and bound to its verified attestation, signing the grant and request digest. A copied grant alone cannot authorize a call.
- Before sending content, verify both signatures and exact request binding, recheck active ownership and user access, then conditionally consume the nonce and reserve spend against user and global limits in one durable transaction guarded by the current epochs. Deny on uncertainty. Reject stale, forged, replayed and cross-vault calls with zero provider requests. Test two racing invocations, revoked users, reassigned guests and a compromised front end. Reauthorize each tool call, fence streamed delivery on revocation and cancel upstream where possible. Already transmitted content cannot be recalled.
- Pin [GPT-6.2 Sol at medium effort](https://developers.openai.com/api/docs/models/) in the broker. Reject arbitrary endpoints, tools, models, effort and fallback overrides. Prefer [AWS workload identity federation](https://developers.openai.com/api/docs/guides/workload-identity-federation/aws) for short-lived OpenAI access. If unavailable, only the broker may read its own KMS-protected project service account secret. Disable provider response storage, omit prompt and response logs and render assistant output as inert text without remote images. Keep credentials out of readers, browser sessions and the general server. The broker and OpenAI see submitted content. The broker and trusted issuer remain security boundaries. Enabling that data flow needs a separate decision.

### Publication and reader ownership

- Before sending either envelope, conditionally register exactly one recipient against the durable pending lease, epoch, assignment challenge and recipient fingerprint. Fence regenerated leases on controller restart and destroy ambiguous VMs. Test a race between identical measured guests and a crash between envelopes.
- One KMS key per vault protects fresh data keys for distinct revisions with exact context and attestation checks. A guest opens one revision only. Both refresh and relocation reserve a replacement slot, prepare and verify a new reader, then atomically switch the active recipient, lease epoch, published generation and durable notification. Check the expected prior generation and ownership in that transaction. Fence old handles and delayed responses before draining the old VM. At capacity, coalesce pending revisions and report stale while retaining the last authorized reader. Failed preparation leaves ownership intact. Test refresh racing relocation and revocation.
- Check the installation, numeric owner and repo, branch existence and current linked user's access to the exact published commit at every protected boundary, including subscription delivery. A subject epoch fences queued results separately from the vault lease. Recheck idle subscriptions before emitting content or metadata. Test missed branch deletion, disconnected clients and revoking one of two subscribers. Measure GitHub checks and rate limiting separately. No bypass on failure.
- Keep a stable opaque note identity inside the sealed projection manifest, independent of per-open handles. Carry identity across unambiguous renames. Treat ambiguous moves as deletion and addition. Resolve a stable selection to a new handle only after fresh authorization. Return a distinct removed result. Send generation invalidations without note content or paths. Handle deleting the last note with a verified empty revision. Report unsupported input explicitly.
- Resolve the tip from the connector before publishing. Accept a completed candidate only along a verified fast-forward chain from published revision to candidate to current tip, then catch up to the newest desired revision. Test continuous pushes faster than builds. On a history rewrite, immediately fence old content and handles. Build a clean projection at the new verified tip, with a new lineage epoch, and leave the diverged Git checkout intact. A local operator recovery command creates a separate fresh checkout and retains the old one.

### Local integration contracts

- The original Python 3.12 controller, since replaced by the Go migration above, owned the private SQLite database, Git connector, hosted HTTP/SSE and guest client. Tables separate binding and desired lineage, published generation and object reference, pending/active leases (epoch, challenge, fingerprint), subject epochs, outbox (vault, generation) and seen deliveries. Only the controller commits publication. Include the persisted lineage epoch in every publication comparison to fence pre-rewrite builds. The SQLite write lock never spans external I/O. The browser uses authenticated GET /status and /events and POST /search and /read with generation checks. Only the server chooses the vault. POST /webhook uses independent raw-body verification.
- A private Git checkout exports pinned regular-file blobs into a separate watched projection. Before any checkout or merge, validate the entire incoming tree. Disable system and global config, external hooks, symlinks, submodule recursion, credential helpers, filters, automatic GC and fsmonitor. Enable transfer.fsckObjects. Tracked settings are inert data only in the raw checkout. Never run Rhizome there or accept local Git config from upstream. The configured CLI watches only the service projection. A Go cloudseal command reads that directory and a manifest mapping relative paths to SHA-256 and stable random 16-byte IDs, creates a detached online backup and writes private key.bin and ciphertext.bin. Sealed note handles carry a per-open component and opaque stable ID. The trusted server may re-resolve the stable ID on a generation change. Legacy fixture mode remains available.
- The production topology would place the controller inside the VPC, with a private authenticated connection to a persistent host relay. Claims use that connection without SSM. Locally use private pipes or Unix sockets and the same bounded framing. The relay connects once to guest vsock port 5000 and streams the signed digest's raw regional ciphertext separately from control traffic. The local comparison uses the v1 real guest with mock S3 mailbox and fresh boot against a prebooted guest with persistent transport, identical snapshots, verified results and explicit simulated authorization.
- Pool mode uses four slots per simulated m6g.large host, maximum two hosts. Count free slots plus unassigned ready guests minus outstanding reservations, excluding draining capacity. Replenish at one remaining slot without duplicate boots. Require two spare slots after draining and cancel a drain on renewed demand. Count shutting-down hosts against the cap. Keep boot and teardown outside reservation locks.
- Version 2 uses length-prefixed frames and a fresh guest assignment nonce. Sign run, vault, epoch, lease, nonce and recipient fingerprint. Verify zero unlocked PCR16 before extending with a domain-separated, length-prefixed run and vault binding, then lock and verify it before attestation. Require PCR0 and PCR16 in KMS with per-revision encryption context and a stable per-vault policy. Stop the guest on ambiguous assignment or a second stream. Hardware enforcement needs a future live probe.
- Authenticate the transport keys via the issuer-signed bootstrap and the attested guest recipient proof. Disconnect retires the VM with no reconnect. Bind the concurrent grants to the handshake nonce and unique request sequence with a bounded replay window, at most eight concurrent operations and counter-derived directional nonces. Admit authenticated requests individually, dispatch in parallel and synchronize frame writes. Fence the session on EOF, framing, protocol or authentication failure. Isolate user denials, stale handles, invalid queries and caller deadlines. Keep admission, key release, grant and result checks distinct. Deduplicate adjacent identical checks only within one boundary.

### Batches

Start with a thin local integration through the safe projection, real watcher, sealed snapshot, existing test recipient, authorized read-only browser and one revision change. Freeze the handoff, event and revision interfaces before dividing the remaining work.

1. Under tools/cloudproto/aws, extend the Firecracker adapter and controller with host and guest ownership. Keep one ready host as the idle floor by default and aim for two unassigned 1 GiB VMs across eligible capacity. Account for real slots, CPU, memory, draining, pending launches and queued demand. Request another host at one remaining usable slot, counting handoff reservations. At the host cap, reserve the last usable slot for handoffs. Apply backpressure to new opens, coalesce concurrent opens and reconcile lost launch replies. Floor zero disables replenishment while idle. Pack onto the fullest suitable host. After 15 minutes of sustained surplus, stop new placement on the drain candidate, expire idle readers and move lingering readers only with room for the replacement and spare capacity. Fresh attestation precedes an atomic lease handoff. Fence old grants, handles and replies, then destroy the old VM. Roll back failed preparation without losing the original. Never terminate a host with an active reader. Test with a fake clock, restarts, races, host loss, 0/1/2 hosts and fragmented occupancy.
2. Add an explicit new mode for the Go guest, guestinit, recipient and issuer. A prebooted image pins the issuer and code in PCR0. It accepts one signed assignment for a fresh guest challenge. Extend and lock a custom PCR with a canonical vault binding. Check PCR0 plus that PCR in the attestation verifier and KMS policy before issuing the existing challenge and release envelopes. Keep dynamic generation, revision, recipient and session in the signed transcript. No key before independent proof and fresh authorization. Destroy ambiguous guests. Replace mailbox polling in this path with a persistent framed encrypted connection over a private relay and vsock. Keep sealed snapshots regional, stream them independently of workstation control frames. Bound requests and bytes, multiplex independent requests with authenticated IDs, unique directional nonces, replay rejection, deadlines and cancellation. Never reuse ambiguous sessions. Keep policy checks outside the per-vault I/O queue and fence delivery after revocation or replacement. Prove cross-language interoperability, hostile relay behavior, wrong measurements, replay and simultaneous requests. Test PCR operations via a dedicated fake recipient and build the Linux arm64 production binaries. Do not claim live hardware proof from these tests.
3. Implement a signed GitHub webhook handler plus deployable HTTP/Lambda and durable queue adapters. Verify the bounded raw body with HMAC-SHA256 before parsing, validate supported event, action, numeric IDs and exact ref. Deduplicate on delivery ID while tolerating retries. Acknowledge only durable enqueue within GitHub's deadline. Put only opaque routing metadata in the queue. Resolve the authoritative branch via GitHub, coalesce by binding, order by local generation and recheck upstream before publication. Reconcile on startup, wake and periodic ticks. Update active vaults promptly, refresh recently used ones without reader allocation and defer dormant work. Webhook removal signals fence access immediately. Fresh user read checks at admission, before key release, grants, events and answers remain mandatory even after missed events. Test spoofed and replayed payloads, collisions, API errors, reordered events, worker death, retry, transfers and access removal during open and a warm read.
4. Watch the real private Git working tree for changes and dirty state. Fetch a fixed verified commit under the sole writer lock. Check staged, ignored, untracked, unmerged and hidden edits, index flags, local commits and divergence. Allow only a clean fast-forward via git merge --ff-only --no-overwrite-ignore with hooks and external helpers disabled. Refusal leaves the checkout blocked. Preserve edits across restart and reader eviction. Test ignored collisions, assume-unchanged files and CRLF conversion. Compare working file bytes, Git index entries and local commit IDs before and after competing updates. Cover staged, unstaged, untracked, ignored and locally committed work against overlapping and unrelated pushes, a rewrite, restart and reader retirement. Test an edit arriving during fast-forward. All supported writers must take the same lock. Refuse in-place updates if exclusive ownership cannot be established. The checkout can be behind while readers follow committed changes.

   Always index a second, service-owned projection built incrementally from pinned regular Git blobs. Reject unsafe paths, links, submodules, name collisions and oversize trees. Exclude repository settings, hooks, runtime state and executable content. Pin offline settings with no lifecycle actions or provider access. Test malicious settings and links. Use actual Rhizome filesystem notifications for prompt reconciliation and explicit catch-up if hints are lost. Wait for the structural index, verify all paths, hashes, deletions and lexical results, then take a consistent SQLite online backup under the publication lock. Verify the exact packaged bytes reopen read-only with valid schema proof. Avoid copying a live WAL file or relying on a VACUUM that changes the schema cookie. No local edit or intermediate view may enter the snapshot. Preserve unchanged index work.
5. Integrate through one runnable entry point. Exercise all US5 denials and a synthetic read-only assistant against the dedicated hosted server. Prove the private publisher and desktop routes are unreachable through it. Deliver authenticated revision invalidations to a minimal read-only web subscriber using existing Rhizome subscription semantics. Refetch by generation, reconcile reconnects, handle removed notes and deny unauthorized events. Exercise actual Git pushes, a working tree watcher, real index and sealed snapshot, guest reads and an open browser through a controlled local service. Test search, notes, rename, deletion, edits, branch rewrite, failed publication, slow builders, revoked access and cold recovery. No claim of full hosted GraphQL or desktop parity.

### Verification and delivery

Capture timing before changes. Run five alternating baseline and candidate trials for 16 and 4,000 notes where available. Measure first verified pair, ready VM hit or miss, connection and restore stages, queue wait, 100 mixed warm queries and reads at one and four clients, and push receipt to visible refetch. Compare only equivalent verified workloads. Record median, range, p95, failure count, RSS, capacity and GitHub calls per read. Report the hourly read ceiling at the tested rate limit. The 1–3 second open and 2–5 second small push goals are targets. Distinguish loopback simulation from AWS. A controlled GitHub API and local Git remote avoid a live installation. Only local and Docker tests are authorized. No live Firecracker trial, AWS account calls, GitHub installations, live model calls or deployment. Never fall back to a less secure path for a timing.

Neon workers own disjoint changes on isolated branches after contract review. Integrate on this checkout. Run focused fresh Go tests with CGO, vendored FTS5 and race detection, nested module tests, Python suite, real Docker, security and browser tests, static checks, repository validation, frozen drift and make check-full. Update operator docs and evidence. Council with Astra, Fable and Neon reviews plan and implementation, and rechecks material findings. Stop on an unsafe trust boundary or destructive action and report unverified outcomes.

## Plan Approval

Drew approved revision 2 after council review on 2026-12-17 with “Approve with local and Docker tests only”. The current user is unconfigured, so the structured approver field is absent.

Drew approved the one-hour amendment on 2026-12-17. He chose a one-hour fallback if notifications fail and confirmed the proposed webhook invalidation, absolute expiry and denial on revalidation failure.

Drew approved the Go migration, including the one-hour cache, local and Docker tests only, and retirement of the earlier Python prototypes after parity is proven.

## Review Ledger

- council, revision 1. Codex GPT-6.3 Astra 7.5/10. WR-01 through WR-04 require durable recipient selection, conditional revision replacement, per-subject fences and unconditional safe projection. Incorporated in revision 2.
- council, revision 1. Claude Fable 5.2 6.5/10. WG-01 through WG-10 address safe checkout, handoff capacity, stable note identity, history changes, progress, ignored files, first integration, snapshot consistency, authorization cost and empty vaults. Keep fresh checks on both sides of a read. Measure their cost.
- council, revision 2. Codex GPT-6.3 Astra 10/10. Approved WR-01 through WR-04 and the hosted read-only controls in US5. Review covered the plan and spec only.
- council, revision 2. Claude Fable 5.2 8.5/10. Approved conditional on clarifying checkout retention and the hosted surface, with no further round requested. Added the preservation matrix, private checkout lifetime, dedicated trusted server and page, and explicit batch 5 tool and denial tests.
- council, revision 1. Antigravity Gemini 4 Neon 5.5/10. WRG-B1 through B7 clarified local relay and baseline, PCR16 assignment, multiplexing, spare arithmetic, safe working trees, handoff and controller ownership. Use SQLite online backup to preserve the schema proof. A rewritten branch fences prior content even while the old checkout remains intact.
- council, revision 2. Antigravity Gemini 4 Neon 8/10. Clarified pre-checkout validation, transport key binding and disconnect, persisted lineage and slot arithmetic. Retain PCR16 in both issuer and KMS checks. The [KMS condition documentation](https://docs.aws.amazon.com/kms/latest/developerguide/conditions-nitro-enclave.html) explicitly permits a custom PCR ID. Offline tests can verify policy construction only.
- council, final local plan. Antigravity Gemini 4 Neon 9.5/10. Approved the checkout, transport, slot accounting and measurement corrections at 1a511bfeb.

- council, implementation. Codex GPT-6.3 Astra 7/10. WR-05 through WR-10 cover membership replay, recovery after unsafe trees, durable selection identity, CRLF baselines, acquisition failure and lost claims.
- council, implementation. Claude Fable 5.2 6.5/10. Findings cover background error isolation, infrastructure directories, Unicode tokenization, stale search and note refresh, and recovery after a rewrite.
- council, implementation. Antigravity Gemini 4 Neon 7/10. Findings cover cancellation order, admission wakeups, dead spares, grant deadlines, issuer replay and unmatched benchmark settings.
- council, implementation rechecks. Claude Fable 5.2 approved at 9/10 after the worker, directory, Unicode and browser fixes. Codex GPT-6.3 Astra approved at 10/10 at f209e341b after WR-05 through WR-10. Antigravity Gemini 4 Neon approved at 9.5/10 after all six fixes. The later admission timing instrumentation is covered by the benchmark tests.

## Original Intended Delivery

A reproducible integrated read path for GitHub events, incremental indexing, publication, subscriptions and spare reader capacity.

## Actual Delivered

The [local trial](../../tools/cloudproto/aws/LOCAL.md) joins the GitHub App connector, mock policy checks, disposable Git origin, real watched Markdown working directory, SQLite backup, Docker guest, binary relay and dedicated browser. No account access or deployment. The earlier mailbox path remains available. The hosted model broker remains a design requirement.

### Go migration results

The [local controller](../../tools/cloudproto/internal/controller/controller.go), GitHub connector, publisher, guest client, web server and warm pool now run in a Go process. The watcher, sealer, relay and reader run separately. The browser still uses JavaScript. The test uses Node and Playwright, native Git and Docker. The journal uses CGO SQLite. The hosted test does not build or start the full CLI. The benchmark uses it to make synthetic fixtures.

The migration replaced the AWS experiment driver, Cognito and Verified Permissions client, attestation and KMS issuer, S3 transport, ECS and Firecracker adapters, host agent, cleanup and webhook functions with Go. The [operator reference](../../tools/cloudproto/aws/README.md) describes the isolated SDK modules. The local controller uses a simulated policy and recipient. It does not claim live Cognito login, KMS enforcement or a deployed hosted service. Keep the live provider brokers deferred.

After local parity checks, commit 83069ad4d retired all 59 tracked Python files, their requirements and the earlier host bootstrap. The previous source is available at 12a1cfbb8. The earlier [browser](2026-12-17-06-39-rhizome-cloud-warm-readers-and-github-sync/materials/browser.json) and [benchmark](2026-12-17-06-39-rhizome-cloud-warm-readers-and-github-sync/materials/benchmark.json) observations remain historical. Council verdicts above covered the earlier implementation and design.

The [dependency check](../../tools/cloudproto/aws/check-deps.sh) excludes cloud packages from the desktop entry point. On darwin/arm64 the stripped local controller including its fixture was 10.13 MiB, with go-sqlite3, x/sys and x/text as its three external modules. The stripped sealer was 5.70 MiB. The watcher was 25.23 MiB because it uses Rhizome's structural indexer. It still links transitive grammar, provider and embedding packages, without starting model work. The static Linux arm64 reader was 6.45 MiB. It uses a narrow read-only index with [differential tests](../../tools/cloudproto/internal/readindex/readindex_test.go) against the full store. Schema changes require checking the pinned validation proof.

### Visible updates and access checks

The [Go Chromium trial](2026-12-17-06-39-rhizome-cloud-warm-readers-and-github-sync/materials/go-browser.json) ran two independent sessions to generation four. A signed removal cleared one view while the other kept reading. The edit took 1.65 seconds from local push notification to visible content, the rename 1.15 seconds and the deletion 1.18 seconds. These are single observations. The same watcher stayed alive and the unpublished edit survived byte for byte.

The old path made 12 GitHub fixture requests per warm read. The first search by the second user now made six. A read at 3,599 seconds made zero. At 3,600 seconds a simulated outage denied the read. Verified revocations invalidate permissions on receipt. A missed signal can leave access valid for the remainder of the hour. Fresh user checks for publication and key release, credential changes, background branch checks, pagination and retries have separate costs. No hourly production capacity is inferred.

The local capacity tests simulate up to two four-slot hosts. They exercise the default one-host floor, two empty guests, replenishment at one usable slot, one reserved handoff slot at the cap, a zero floor, fragmented placement and relocation after sustained surplus. With both hosts full except the reserved slot, seven distinct vaults can be active. A guest belongs to one vault and may serve multiple authorized users. No EC2 launch or live fleet sizing was measured.

### Local performance

The [Go measurements](2026-12-17-06-39-rhizome-cloud-warm-readers-and-github-sync/materials/go-bench.json) compare a fresh Linux arm64 Docker guest using a loopback S3 mailbox with a prebooted Docker guest using a persistent relay and locally staged ciphertext. Both arms used the same verified synthetic snapshot per size, 1 GiB RAM, a 640 MiB Go memory target, a read-only filesystem and identical Docker isolation. Five alternating runs per size and arm completed. All 20 first pairs and 4,000 measured warm operations passed with zero failures. Each run discarded eight warmups before 100 mixed operations at each concurrency. Times are milliseconds. Each warm p95 pools 500 operations.

| Notes | Path | Median first verified search and read | Range | Warm p95 at one client | Warm p95 at four clients | Admission p95 at four clients |
| ---: | --- | ---: | ---: | ---: | ---: | ---: |
| 16 | Fresh guest and mailbox | 331.724 | 277.92–454.572 | 35.223 | 136.308 | 103.154 |
| 16 | Prebooted guest and stream | 42.992 | 37.251–46.333 | 1.304 | 1.992 | 0.006 |
| 4000 | Fresh guest and mailbox | 1884.155 | 1812.823–2093.069 | 75.685 | 208.413 | 178.277 |
| 4000 | Prebooted guest and stream | 878.836 | 693.302–2190.41 | 27.342 | 27.282 | 0.01 |

Admission runs from request entry to the first authorization callback, including scheduling and waiting for a transport slot. At 4,000 notes the median guest open stage was 349.0 ms for the mailbox and 349.1 ms for the stream. Median resident memory at open was 235.1 MiB and 176.9 MiB respectively. The mailbox serializes requests. The stream admits concurrent work. Neither arm fetched snapshot bytes on warm calls.

The stream started with a ready guest by construction. Its excluded preboot median at 4,000 notes was 164.6 ms. The baseline stages objects before claim. The stream includes staging the local object in the timed open. One large streamed first pair took 2,190 ms, slower than all five baseline samples. A lower median does not guarantee a faster tail. The trial compares combined changes with mock authorization. It excludes fleet misses, GitHub, AWS transport, KMS, Nitro and browser rendering. The watcher was split into separate files after this trial.

### Storage experiment

A separate synthetic 4,000-note build produced a 50,380,800-byte SQLite database without embeddings. The comparison used native LZ4 1.11.1 block compression and Zstandard 1.6.0 on darwin/arm64, alternating order for twelve in-memory passes, dropping three warmups and checking round-trip equality. Median times exclude disk, network, encryption and opening SQLite.

| Codec | Bytes | Compress ms | Decompress ms |
| --- | ---: | ---: | ---: |
| LZ4 default | 12,788,821 | 29.4 | 6.0 |
| zstd level 1 | 7,867,763 | 41.5 | 17.0 |
| zstd level 3 | 6,777,909 | 55.6 | 17.6 |
| zstd level 6 | 6,397,104 | 184.2 | 18.2 |

Prefer zstd level 3 for a future versioned envelope. It saved another 6.01 MB over LZ4 at a cost of 11.6 ms per decode. If transfer and decoding run sequentially, those bytes pay for the extra decoding below roughly 520 MB/s. This estimate ignores CPU contention and overlap. It also compressed the full 54,728,589-byte plaintext bundle to 7,289,703 bytes. A check on the already sealed 54,728,622-byte object at level 1 grew to 54,729,886 bytes. Compress before encryption, authenticate before decompressing, enforce output and memory limits and skip expansion. Measure vector-heavy vaults and the actual target CPU first. This comparison did not change snapshot formats for compression.

### Verification scope

For the Go migration, the root cloud suite passed with FTS5, Docker and the race detector. The isolated Go modules passed vet and race tests including SDK response fixtures, the two authorizer builds, signed cleanup rehearsal, key release, host accounting and static Lambda packaging. The desktop check passed with 269 frontend tests, 236 native tests, one native test ignored, and lifecycle checks. No installed app was replaced. The first repository gate flagged an oversized watcher and temporary helper formatting. The watcher is now split by responsibility and the temporary helper removed from the Go scan.

A second repository run exposed a test that relied on Git overlooking a same-size working tree edit. The test now establishes a clean Git status using CRLF normalization, then verifies the retained checkout byte for byte. Four fresh race runs passed. The final `make check-full` at aafeb7f3f passed, including 311 web test files (2,755 passed, four expected failures) and both integration stages. The dependency check, static arm64 builds, repository validation and frozen-scope drift check passed. Tests ran on macOS arm64 and local Docker. Windows and live providers were not exercised.

The following observations predate the Go migration.

- The repository gates `make check` and `make check-full` passed, including both integration stages. They covered the Go changes and the main web application. They ran before the last Python and evidence changes. Dedicated Python, Chromium and Docker checks cover the separate hosted prototype.
- All eleven root-module cloud packages passed a fresh race run with `fts5 cloudproto_docker`. Focused race runs passed in the relay, recipient, guestinit and authorizer modules, including the test-only authorizer build. The local Chromium trial passed again after the delivery check.
- A stricter Python pass with warnings as errors exposed unclosed test pipes and a journal lock in the restart fixture. It also exposed the replay test's assumption that the first valid reply would always reach the caller before the duplicate. The test now holds final authorization until the replay retires the session and requires denial. The 52-test focused rerun passed. The final full run with warnings treated as errors passed all 325 tests and 67 subtests in 208.79 seconds.
- The file-size check and focused Ruff checks for syntax, undefined names, imports, loop captures and self-comparisons passed. The optional Ruff 0.17.7 default check still reports 31 findings across broad exception handlers, exception type preferences and obsolete lint annotations. Treat exceptions from callbacks at the service boundary as failures without recording raw provider messages or secrets.

- Repository validation and frozen-scope-drift reported zero issues. An earlier portfolio drift check matched all five stories. Its final graph query timed out even with a longer deadline. Separate final closure-drift-pack and story-acceptance-pack reads confirmed all five locators and summaries against the approved scope, with no owed checks recorded.

## Execution Notes

- 2026-12-17T11:41:25Z. Verified the four story locators. The combined code-mode read timed out. Individual effort, decisions and frozen-spec queries succeeded. The current user is unconfigured.
- A disposable one-note Git clone on macOS with a minimal ontology and embeddings disabled received a real fast-forward while served locally. The subscribed node.updated arrived after 253 ms. The new FTS term was present and the old term absent at 272 ms. These observations include polling delay. No inference about event ordering, browser paint, Linux or production latency. The targeted native race tests and 33 browser invalidation tests passed.
- The existing session readOnly field gates sending chat messages. It does not enforce vault permissions. The hosted surface needs its own admission checks.
- Two disposable Git clones both reported clean status with an ignored draft. A default fast-forward replaced the draft. Adding --no-overwrite-ignore refused the merge, kept the draft bytes and left HEAD unchanged.

- Before source changes, tools/cloudproto/run.sh bench passed all ten restores, forged-allow and revocation probes. On darwin/arm64, Go 1.27.4 and Docker 29.10.1, the SPEC-0148 loopback path measured a 127.604 ms median first response for 16 notes (120.375–143.205 ms) and 683.530 ms for 4,000 (659.336–729.417 ms). Every warm series reported zero object GETs and zero failures. This older local reader lacks the guest protocol and GitHub checks. Use it for regression context only.

- The real watcher uses the existing SyncWatcher barrier through a dedicated private process. The service-owned projection follows approved Git blobs. The repository checkout observer checks dirtiness separately. Changes in the checkout cannot configure the runtime.
- The [ownership selector](../../pkg/app/noteownership/selector.go) skips infrastructure directories even with a nonempty ignore file. Limit the projection to eligible regular Markdown and keep the system context convention separate. Preserve the original checkout bytes.

## Deviations

Drew clarified the checkout requirement after the initial scope freeze and raised the need for a read-only assistant and UI. Revision 2 includes US5 and preserves local edits. All five story locators and summaries match the spec. Frozen-scope-drift reported zero issues.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Keep the [reproducible checkout-to-subscription test](../../tools/cloudproto/aws/LOCAL.md) with the operator commands. Before deployment, measure the GitHub request budget on a real installation and validate PCR enforcement and fleet behavior on hardware. Real model calls, writes and any new compressed wire format need separate decisions.

## Status

Go migration implemented and verified locally with Docker. Earlier council review covered the original design and prototype. The [AO reader follow-up](2026-12-17-10-51-rhizome-cloud-ao-reader.md) adds separate sign-in, enrollment and hosted chat under a later approval. No deployment or production change.
