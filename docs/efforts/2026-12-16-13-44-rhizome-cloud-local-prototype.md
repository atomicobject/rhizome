---
type: EffortNote
id: "EFF-2026-12-16-13-44"
aliases: ["EFF-2026-12-16-13-44"]
name: "Rhizome Cloud local prototype"
created-at: "2026-12-16T18:44:55Z"
status: active
summary: "Publish and restore encrypted synthetic vaults through AWS Emulator and measure authorized read-only queries."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-local-prototype|SPEC-0148]]"]
---

# Rhizome Cloud local prototype

## Scope

Build a local read-only experiment using two synthetic vaults and AWS Emulator. No deployment, real vaults, cloud authorization, product changes or production security claims.

## Spec Set (Frozen)

- [[docs/specs/technical/rhizome-cloud-local-prototype|SPEC-0148]] (last updated 2026-12-16)

## Stories In Scope (Frozen)

- [[docs/specs/technical/rhizome-cloud-local-prototype#^SPEC-0148-US1|SPEC-0148-US1]]: A developer publishes synthetic Markdown and its real SQLite index to the local emulator and restores them without the original workspace.
- [[docs/specs/technical/rhizome-cloud-local-prototype#^SPEC-0148-US2|SPEC-0148-US2]]: A local client can search one vault and read the matching Markdown without gaining access to the other vault.
- [[docs/specs/technical/rhizome-cloud-local-prototype#^SPEC-0148-US3|SPEC-0148-US3]]: A developer can repeat a workload and distinguish restore cost from the latency of a resident vault.

## Spec Coverage Checklist

- US1. Batches 1 and 2 prove the real SQLite and source pairing, authenticated round trip, clean restore and safe revision replacement.
- US2. Batch 2 verifies authorization, revision consistency, bounded reads, cleanup and isolation under concurrency.
- US3. Batch 3 measures cold and warm paths and validates the result of every timed request.

## Plan

### Revision 3

Today Rhizome reads notes from disk and facts from SQLite. The local prototype must prove a publisher can move both together and a reader can serve the exact selected revision. The experiment ends with a rerunnable command and measured evidence. It does not establish a public API or production storage format.

### Contracts fixed by this plan

- Keep the runner, publisher, crypto and reader in the root module under `tools/cloudproto`. Use CGO, `-mod=vendor -tags fts5` and the same checkout's CLI. The [macOS watcher](../../pkg/vault/watchhub/CONTEXT.md) depends on a vendored patch. Only the S3 helper has a nested module and AWS SDK. It exchanges bounded ciphertext and operation results through private pipes. The helper never imports Rhizome or receives decryption keys. Leave the engine, vendor tree, shipped builds and team gateway unchanged.
- A trusted local runner owns an in-memory catalog. Generated opaque credentials map to synthetic subjects and explicit grants scoped to one vault and permitted actions. Each catalog entry identifies the active revision, opaque object reference and secret key. The store cannot select a revision. Hand off secrets and control messages by inherited pipes, never command arguments, environment variables or logs. A local user with host access is trusted. Use only synthetic data.
- Seal a bounded versioned payload with a fresh random AES-256-GCM key and nonce per immutable publication. Include the exact SQLite bytes, a list of Markdown files and their SHA-256 digests. Bind format, vault and revision as unambiguous associated data. Reject oversized input before allocation, authenticate before parsing and enforce count, length and uniqueness limits. Use server-issued opaque note IDs and an in-memory map. Write only a fixed database filename in a private temporary directory. Releasing a reader closes handles and removes its files.
- Gemini 4 Neon workers at extra-high effort own implementation batches after approval. Integrate sequentially across the shared fixture and reader interfaces. Review security, performance and code structure with Claude Fable 5.2, Gemini 4 Neon and GPT-6.3 Astra at extra-high effort. Stop for changes to the frozen scope or trust model. Do not publish, deploy or use live vaults.

### Authorization boundary

The production direction uses [Cognito and Verified Permissions](https://docs.aws.amazon.com/cognito/latest/developerguide/amazon-cognito-authorization-with-avp.html). A managed identity check precedes a small, separately packaged Go function, for example Lambda. Give that function only a sanitized decision request and permission to ask for a policy evaluation. Keep raw tokens, query text and results out of it. No access to reader artifacts, storage, decryption, network routes to the data service, token creation, role delegation, policy changes or deployments. An independent trusted enforcement point must verify the original identity and exact action and vault with AWS before key release and reads. Ignore caller-supplied identity or policy facts. No grant based only on the function's response. Define revocation explicitly before any live work because [token validity can outlast revocation](https://docs.aws.amazon.com/verifiedpermissions/latest/apireference/API_IsAuthorizedWithToken.html).

Locally, build a standalone standard-library Go decision helper, separately from the reader and S3 adapter. Execute it with an empty working directory, allowlisted environment and only its bounded decision pipes. The trusted reader resolves the local token and enforces an independent grant for each request before any object fetch, decryption or cached response. Send the helper only an opaque subject, vault, operation and single-use request ID. Its synthetic rules exercise the process boundary. A matching allow is necessary but insufficient. Deny on mismatch, malformed output, timeout or exit. No AWS SDK, credentials or data in this helper. Inspect its Go dependency graph, binary inputs, environment and messages in tests. No Cognito, Lambda or policy engine emulation claims. Run the helper as an unprivileged, long-lived Docker process with a read-only image containing only the static helper, no mounts, no network and no inherited host handles beyond its decision stream. Use an isolated build context. Check container configuration and use a test helper to confirm it cannot read a canary file from the fixture or reader directory. A developer controlling Docker or the host remains trusted.

Build the helper separately from `tools/cloudproto/cmd/authorizer` in the root module with CGO disabled. Start one helper container per reader process and keep it alive for all requests to that reader. At both concurrency levels, serialize one complete request and reply at a time over the same pipes. Include queue time in the caller deadline. A queue timeout denies only that caller. On an in-flight timeout, broken pipe, malformed or mismatched reply, deny the request, discard the connection and reap the helper. Start a fresh helper for the next request with a new request ID. Never retry an ambiguous decision or consume a late reply. Invalidate performance runs with a helper restart.

### Batch 1. Prove both dependencies

- Provide one local runner. Pin the Docker base by digest and the AWS Emulator RPM by version and verified checksum. Build for the host architecture using the [Docker guide](https://docs.aws.amazon.com/emulator/latest/userguide/getting-started-docker.html). Use an unprivileged random loopback port selected before launch, the same inside and outside Docker. Retry port conflicts with a fresh directory. Use a private per-run mount, telemetry off, bounded readiness and cleanup on handled exit. Never mount the user's AWS directory.
- Prove a Go SDK v2 path-style S3 upload and download of known opaque bytes. Use the emulator-issued CA and credentials explicitly. Restrict the transport to its literal loopback endpoint, with no redirects, proxy, metadata service or ambient AWS configuration. Assert that an invalid certificate or nonlocal endpoint fails. Count requests at the transport. Require an actual emulator run. No fallback to AWS or silent skip.
- Build deterministic fixtures with colliding paths, distinct sentinel terms and varied note sizes. Disable embeddings and providers, isolate the home and environment, and run the same-build CLI index in disposable roots. With exclusive ownership, checkpoint and close all writers, require no outstanding WAL and package a standalone database. Verify the exact copy opens through [OpenReadOnlyExisting](../../pkg/store/open.go). Preserve schema validation. Compare [CurrentNoteMetadataRows](../../pkg/store/note_metadata.go) with the complete generated source set, requiring current projections, matching paths and content hashes. Reject deliberately mixed revisions. Verify lexical hits and expected bytes before proceeding.

### Batch 2. Exercise publication and authorized reads

- Prove that a replacement helper returning allow for every request cannot expand the caller’s grants. For a valid synthetic identity with insufficient permissions, assert the helper received the request and returned a matching allow before the independent grant check denied access. Also exercise the wrong action or vault, an expired or revoked credential and a warm reader. Assert forbidden requests return no data and trigger zero additional fetches or decryptions. Verify helper denial, unavailable helper and stale or mismatched replies fail closed. Include real helper IPC in end-to-end timings and report its cost separately.

- Upload ciphertext under a new immutable object identity. Fetch, decrypt, validate and open the candidate before changing the catalog. Remove the fixture workspace before the serving test. The loopback reader receives the trusted selection from the runner. Test a fresh process with no previous reader files or handles.
- Expose bounded lexical search via [SearchIntelFTSFiltered](../../pkg/store/intel_search.go) and note read only. Authenticate before vault lookup or object access on every request, including cache hits. Limit request and response sizes and deadlines. Require the result revision for note reads. Serialize publication, eviction and admission per vault. Let admitted reads finish against one revision and drain them before disposal. Acknowledged revocation denies all new requests.
- Require tests for absent, wrong and revoked tokens, unknown and traversal-like IDs, wrong keys, swapped or replayed objects, truncation, oversized or duplicate entries, validly sealed corrupt or incompatible databases and interrupted publication. Hold a read across replacement and require matching bytes or explicit stale status on follow-up. Verify the previous selection still restores after failed replacement and eviction. Race reads against eviction and revocation. Assert zero warm S3 calls and scan captured logs and errors for secret and content sentinels.

### Batch 3. Measure and review

- Time the complete request to a correct response on a small smoke fixture and a 4,000-note workload. Run five independent fresh reader processes, with a live emulator and no reader cache. Measure reader launch through first answer, including helper container startup from the prebuilt image. Report helper startup, authorization queue wait, pipe round trip, fetch, decrypt and verify, write, database open and first query separately. Report median and range, transport counts, payload sizes and peak reader RSS separately from indexing and helper costs. Describe OS page cache, machine load, tool versions and limits.
- Compare direct read-only access against loopback with the same fixed varied query and note mix. Alternate order over five runs at concurrency 1 and 4. Direct access measures the storage baseline without authorization or HTTP. For every warm loopback operation at each concurrency, time the authorization queue wait and pipe round trip separately within total latency. Report those distributions alongside the baseline and assert one decision per successful request. Local IPC does not predict Cognito or Verified Permissions latency. Fix keep-alive and connection pool settings. Report discarded warmup separately, then at least 100 timed requests per operation per run and concurrency. Report per-run and pooled p50 and p95 plus error counts. Verify identity and contents for each result. Fail the command on any correctness mismatch. Investigate repeat misses of 1 s median first result or 150 ms warm search p95 at concurrency 1. These are exploratory local targets. Report misses and uncertainty.
- Document commands, cleanup, limits and findings. Run fresh tests with `-count=1`, vet and race in both modules, the real Docker integration twice, and timing without race instrumentation. Run `make check-full`, `./scripts/rzm validate` and `./scripts/rzm validate frozen-scope-drift` serially. Inspect the full diff, obtain independent implementation scores, fix accepted issues and recheck. Keep [emulator security limitations](https://docs.aws.amazon.com/emulator/latest/userguide/security.html) explicit. Real KMS authorization, hardware isolation and cloud performance require separate future work.

## Plan Approval

2026-12-16, revision 3, explicit approval in chat. The current user is unconfigured.

> Approve revision 3 and proceed locally with Neon workers after council review

## Original Intended Delivery

A local end-to-end prototype with the AWS emulator and performance tests.

## Actual Delivered

Planning only.

## Execution Notes

- 2026-12-16T18:44:55Z Created the effort and verified three ready story locators. Current user is unconfigured.

## Review Ledger

Each reviewer used extra-high effort. Scores assess the local plan out of ten for feasibility, security, maintainability and test evidence. The first two revisions are preserved in the session. The third incorporates the authorization requirement. These scores do not cover code.

| Revision | Reviewer | Score | Verdict and findings |
| --- | --- | --- | --- |
| 1 | Fable 5.2 | 6.5 | Revise F1 vendored build, F2 Docker pinning, F3 source consistency and F4 process memory |
| 1 | Gemini 4 Neon | 7.5 | Revise N1 benchmark controls, N2 build reproducibility and N3 failure assertions |
| 1 | GPT-6.3 Astra | 8 | Revise R1 schema proof, R2 source consistency, R3 build flags and R4 concurrent replacement |
| 2 | Fable 5.2 | 9 | Approved F1–F4 fixes |
| 2 | Gemini 4 Neon | 9 | Approved N1–N3 fixes |
| 3 | GPT-6.3 Astra | 9.5 | Approved R1–R4 fixes and the new authorization boundary |
| 3 | Fable 5.2 | 8.5 | Approved. Adopted F5, isolate the local helper with Docker and a canary check |
| 3 | Gemini 4 Neon | 8 | Clarify N4 helper lifecycle, N5 timing attribution and N6 build placement and always-allow test evidence |
| 3 recheck | Gemini 4 Neon | 9.5 | Approved. N4–N6 resolved by specifying helper lifetime and recovery, separating authorization timings and requiring proof of a matching allow before independent denial. |

## Deviations

- Drew specified managed authentication and authorization with an isolated small Go process during planning. Revision 3 adds this boundary to US2 and the implementation requirements. The three stories remain unchanged. No live infrastructure is authorized.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

None yet.

## Status

Active. The council completed its review. Start with the local emulator and index checks.
