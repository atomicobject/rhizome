---
type: EffortNote
id: "EFF-2026-12-16-13-44"
aliases: ["EFF-2026-12-16-13-44"]
name: "Rhizome Cloud local prototype"
created-at: "2026-12-16T18:44:55Z"
status: complete
summary: "Publish and restore encrypted synthetic vaults through AWS Emulator and measure authorized read-only queries."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-local-prototype|SPEC-0148]]"]
closed-at: "2026-12-16T20:15:13Z"
pull-requests: ["#265"]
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

The [local runner](../../tools/cloudproto/README.md) built and verified two synthetic vaults, published encrypted revisions through the SDK helper to AWS Emulator, and checked search and follow-up reads through a real isolated decision helper. The always-allow image could not widen grants. The test rejected another vault's valid object and retained the prior revision after eviction.

The [complete local benchmark output](2026-12-16-13-44-rhizome-cloud-local-prototype/materials/bench.txt) covers five fresh readers per corpus on a 14-CPU Apple Silicon Mac with Go 1.27.4, Docker 29.10.1 and AWS Emulator 1.0.1289-1. Images were prebuilt and the OS cache was left intact. Every fourth query used a multi-hit term. All ten readers made exactly one GET each, none on warm reads. All 4,330 decisions, including warmup and cold requests, completed with zero reported failures.

- First correct response on 4,000 notes took 576 to 647 ms with a median of 602 ms. The 16-note median was 124 ms. Transferring the 54,728,622-byte ciphertext through the emulator and local pipes accounted for 388 ms of the median 4,000-note trial. Median peak reader RSS was 237 MiB, with a high of 250.4 MiB. This excludes the runner, emulator and authorization container.
- The mixed 4,000-note search p95 was 8.29 ms over loopback versus 7.82 ms direct at concurrency one, and 8.68 ms versus 8.05 ms at four. Each pooled series includes 500 successful samples. The single-slot decision helper changes request pacing. Subtracting direct from loopback under concurrency does not isolate authorization overhead. An earlier single-hit-only run even had a lower loopback p95 at four clients (1.35 vs 1.93 ms). The mixed workload supersedes that run.
- Both local targets were met. These results cannot predict semantic ranking, cloud storage, VM boot, actual AWS enforcement or latency under production load.

## Execution Notes

- 2026-12-16T18:44:55Z Created the effort and verified three ready story locators. Current user is unconfigured.

- 2026-12-16T19:43:09Z Started the approved local experiment. Three Neon workers own the S3 adapter, the indexed snapshot and the authorization helper. From tools/cloudproto, `go test -mod=vendor -tags fts5 -race -count=5 service.go http.go service_test.go boundary_test.go` passed with controlled fixtures, including revocation during authorization and reads racing eviction. The runtime code evidence query succeeded on retry after the concurrent source edit ended.

- 2026-12-16T19:50:59Z Integrated helper 3f0beeef6 and separated Docker tests with an explicit build tag. Ran `go test -mod=vendor -tags 'fts5 cloudproto_docker' -race -count=1 ./tools/cloudproto/cmd/authorizer ./tools/cloudproto/internal/decision`, the same race tests with only fts5, and vet with both tags. All passed. No helper containers remained.

- 2026-12-16T19:53:26Z Integrated the snapshot package at 8b4024312. Ran `RZM_CLOUDPROTO_CLI="$PWD/bin/darwin/rzm-cli" go test -tags fts5 -mod=vendor -count=1 -race ./tools/cloudproto/internal/snapshot` including the 4,000-note case. A separate diagnostic used an in-memory object source with a real Docker authorizer and five 16-note reader processes. This only checked component integration. It does not count as emulator evidence. Reader-local IDs expire on eviction. The runner checks bytes in the new reader before it accepts a trial.

- 2026-12-16T19:56:35Z Integrated c0becca6f. Ran `tools/cloudproto/run.sh smoke` and `tools/cloudproto/run.sh bench` successfully. Vet and fresh race tests passed in tools/cloudproto/s3helper and in the root module with `-mod=vendor -tags 'fts5 cloudproto_docker'` for ./tools/cloudproto/... . The first `make check-full` flagged a temporary diagnostic Go overlay in the ignored audit directory. Removed that local probe before repeating the gate.

- 2026-12-16T20:08:09Z The second `make check-full` passed while review edits were in progress. It did not include all fixes. After those edits, repeated `go vet ./...` and `go test -race -count=1 ./...` in s3helper. From the root ran `go vet -mod=vendor -tags 'fts5 cloudproto_docker' ./tools/cloudproto/...` and `go test -mod=vendor -tags 'fts5 cloudproto_docker' -race -count=1 ./tools/cloudproto/...` with RZM_CLOUDPROTO_CLI pointing to the checkout binary. All passed. Ran `tools/cloudproto/run.sh smoke` and `tools/cloudproto/run.sh bench` again, both passed. No matching Docker containers remained. The full raw report is from the tools/cloudproto tree 3986956d0 before the README clarification. The earlier report omitted the random image tag line.

- 2026-12-16T20:14:05Z Final verification on reviewed tree 1e9e6dd17. The third `make check-full` passed, including the new cleanup package, 311 web test files and integration checks. Some unchanged packages and integration checks used cached results. `./scripts/rzm validate` and `./scripts/rzm validate frozen-scope-drift` both reported zero issues. Repeated both modules’ vet and fresh race commands above, including the Docker tests. They passed. Local logs are in .audit/cloud-full3.log, .audit/cloud-focused-final.log, .audit/cloud-validate-final.log and .audit/cloud-drift-final.log. No Windows or live cloud run was performed.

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

### Implementation council

The first round assessed tree 466e6eb61 against the approved prototype. All scores are out of ten at extra-high effort.

| Round | Reviewer | Score | Findings and corrections |
| --- | --- | --- | --- |
| 1 | Fable 5.2 | 8 | W1 platform checks, P1 direct comparison, V1 gate evidence. E1 retain raw output, C1 bounded cleanup, D1 reproduction and M1 unused fields. |
| 1 | Gemini 4 Neon | 8.3 | N7 synchronize helper cleanup, N8 cancel before waiting, N9 broaden workload and report stages, N10 exercise denial and revocation and avoid stale fetches, N11 record reruns. |
| 1 | GPT-6.3 Astra | 7.5 | R5 platform checks, R6 reject ambiguous JSON, R7 require positive lexical probes, R8 cancel blocked reads, R9 report failed container removal. |
| 2 | Fable 5.2 | 9.2 | Approved pending final gate and evidence. Corrected the timeline and saved the post-fix checks. |
| 2 | Gemini 4 Neon | 9.5 | Approved pending final gate. N7–N11 resolved. |
| 2 | GPT-6.3 Astra | 9.5 | Approved pending final gate. R5–R9 resolved. The reader reports a generic startup failure if the helper cannot start. |

All final gate conditions passed. Round 2 reviewed tree 1e9e6dd17. The approval covers the local synthetic prototype only.

## Deviations

- Drew specified managed authentication and authorization with an isolated small Go process during planning. Revision 3 adds this boundary to US2 and the implementation requirements. The three stories remain unchanged. No live infrastructure is authorized.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Future cloud experiments should budget for simultaneous ciphertext and plaintext during restore. The measured peak leaves little memory headroom at 256 MiB.

## Status

Verified locally against the three frozen stories. No publication, deployment or live data access. Production IAM, Cognito, Verified Permissions, hardware isolation and cloud latency are separate future decisions.
