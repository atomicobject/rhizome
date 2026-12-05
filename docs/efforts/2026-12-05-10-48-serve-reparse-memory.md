---
type: EffortNote
id: "EFF-2026-12-05-10-48"
aliases: ["EFF-2026-12-05-10-48"]
name: "Index-only reparse and serve memory"
created-at: "2026-12-05T15:48:38Z"
status: complete
plan-approved-by: Drew Colthorp
summary: "Make the index the only thing that parses notes and only changed notes, and cut rzm serve startup allocation churn."
governing-specs: ["[[docs/specs/technical/vault-runtime-coordination|SPEC-0104]]","[[docs/specs/technical/persistent-diagnostics|SPEC-0116]]","[[docs/specs/technical/engine-performance-and-quality|SPEC-0089]]"]
closed-at: "2026-12-05T21:13:51Z"
pull-requests: ["#213"]
---

# Index-only reparse and serve memory

## Scope

`rzm serve` allocated about 26 GB in its first ~30 seconds on an unchanged 4,244-note vault (APFS clone of drews-vault), while its live Go heap was about 50 MB. The footprint (514–614 MB steady, 1.1–1.5 GB peak) is churn left behind, not retained caches. SQLite settings are not a cause. The indexer already parses only changed notes; the waste comes from work around it that re-reads and re-parses the whole vault on every trigger:

- Startup marks the vault cache stale unconditionally (`pkg/app/bootstrap/live_indexing.go:103`, plus `ReplaceSelectionPolicy` with an unchanged policy), forcing a full recrawl whose completion is reported as a resync. The resync drives a full discovery, full-scope derived tickets for every domain (`indexcore.Publish` marks scopes before planning), a full metadata projection, and a `ValidationInvalidated "resync"` event.
- Validation runs the whole suite up to four times per startup (boot catch-up publication, `readiness.go:135`, `readiness.go:371`, and the resync event), never comparing the published snapshot's inputs, and every run re-projects every note from disk.
- `ProjectBoundNodeFromSnapshot` prepares the whole document again per section; the identifier block-id check alone was 11.2 GB (43%).
- `structuredLinkSeal` hashes and JSON-encodes the whole note once per link.
- The vault cache is a second index that projects every note just to hold frontmatter, tags, and aliases SQLite already stores.
- `metadataStateHash` includes the vault's absolute base path, so a copied index (`rzm new-worktree`) forces a full metadata and ontology rebuild.

Outcome: the index is the only thing that parses notes, and only changed ones; an unchanged restart re-parses nothing and runs no validation suite; memory evidence is recorded so regressions show up in reports.

Exclusions (follow-ups): deleting the vault cache outright (needs occurrence-level code-reference parity in `doc_links` and the watcher decoupled from cache recrawls); persisting provider projections so validation and ontology read them from SQLite; cutting defensive `ProjectionFacts` copies; SQLite `cache_size`; a default Go memory limit; SQLite mmap and the graph response cache stay as they are. Files owned by EFF-2026-12-05-10-15 are not edited: `pkg/noteformat/projection_memo.go`, `pkg/ontology/noderead/*`, `pkg/ontology/query/*`, `pkg/store/{derived_work,validation_state,validation_snapshot_store,chunks,session_items,store,write_count}.go`, `pkg/app/bootstrap/derived_members.go`, `pkg/app/web/{global_events,graphql_public,graphql_read_cache,index_generation}.go`, `web/kit`, `web/src`.

## Spec Set (Frozen)

- [[docs/specs/technical/vault-runtime-coordination|SPEC-0104]] (last updated 2026-11-22)
- [[docs/specs/technical/persistent-diagnostics|SPEC-0116]] (last updated 2026-11-09)
- [[docs/specs/technical/engine-performance-and-quality|SPEC-0089]] (last updated 2026-09-05)

## Stories In Scope (Frozen)

- [[docs/specs/technical/vault-runtime-coordination#^SPEC-0104-US9|SPEC-0104-US9]]: Starting the runtime on a vault whose notes, code, schema, and configuration are unchanged since the last index reads and hashes sources but re-parses nothing, schedules no full derived work, and runs no validation suite; a one-note save parses only that note.

## Spec Coverage Checklist

- SPEC-0104-US9 AC1 (unchanged startup does no re-parse, recrawl, full derived work, or suite run) → B2, B3; integration restart test.
- SPEC-0104-US9 AC2 (no-change resync publishes nothing) → B2; publish scope tests, derived-work TLA+ checks.
- SPEC-0104-US9 AC3 (validation reruns only on input change; manual refresh always runs) → B3; per-input-class tests.
- SPEC-0104-US9 AC4 (one prepare per document and schema; one digest per link scan) → B1; counting tests and benchmarks.
- SPEC-0104-US9 AC5 (copied index does not rebuild) → B2; path-copy parity test.
- SPEC-0116 runtime memory evidence requirement → B1; job report and event tests.
- SPEC-0089 measured before/after, behavior preserved → B5 measurement on the clone; full CI.

## Plan

Planned by a council (GPT Astra, Gemini Neon, Claude Opus at xhigh) that converged on the same root causes; this plan merges their proposals. Neon workers implement each batch in its own worktree; the lead integrates on `t3/serve-reparse-memory`. B1 and B2 run in parallel (disjoint files), then B3 and B4.

### B1 — Hot paths and memory evidence
- Memoise the prepared document on `ontology.DocumentSnapshot` per schema (next to the existing root memo in `pkg/ontology/prepared_document.go`), so `ProjectBoundNodeFromSnapshot` and every caller prepare once. Make the identifier block-id check prepare each note once.
- `pkg/markdownsyntax/link_spans.go`: hash the source once per scan and write seal fields straight into the hasher instead of `json.Marshal`; same for `StructuredLinkSourceFingerprint` copies. Confirm seals are never persisted; tamper rejection must still hold.
- Memory evidence (SPEC-0116): `runtime/metrics` allocated bytes during each lane job, live heap and heap released at its end, in job reports; a bounded `runtime.memory` event only on material change. The loopback pprof hook (`RHIZOME_PPROF_ADDR`) is already committed with tests.
- Exit: tests show one preparation per note for 1/10/100 sections and one digest per scan for 1/10/100 links; seal tamper tests pass; markdown projection benchmark allocations drop; `go test -race ./pkg/ontology/... ./pkg/validate/... ./pkg/markdownsyntax/...` passes.

### B2 — Stop the no-op startup and resync cascade
- Replace the unconditional startup `MarkStale` with a watcher-owned startup reconcile (one stat/hash discovery, no cache recrawl); do not mark the cache stale when `ReplaceSelectionPolicy` receives an unchanged policy.
- A resync or full discovery that finds no change publishes no `ValidationInvalidated` and activates no derived tickets; `indexcore.Publish` hashes bytes first and projects only notes whose content hash, format, or projection version changed. Pending recovery, selection or configuration changes, and forced rebuilds keep full scope.
- Remove the absolute base path from `metadataStateHash` (with an indexer version bump) only if a path-copy test shows rebuilt rows are identical; otherwise keep it and record why.
- Invariants: vault-runtime contract (watcher input retention, lane ownership, SPEC-0104-US3), notemeta read-and-hash rule B09 (never an mtime-only skip), no state-only publications.
- Exit: restart test on an unchanged fixture vault asserts zero recrawls, zero projections after discovery, zero full-scope tickets, zero invalidations; offline edits, same-size timestamp-preserving rewrites, renames, and recovery still converge; derived-work TLA+ checks pass.

### B3 — Validation freshness decision
- One input fingerprint (build version, effective checks, schema, note content state, code-index revision, internal files validation reads) stored with the published snapshot. Boot catch-up, both readiness call sites, and resync events reuse a matching complete snapshot instead of running the suite; startup requests coalesce into at most one run. Manual refresh always runs. Repair authority is created on demand under current generation checks.
- Exit: each input class forces a rerun; two startup signals cause zero suite runs when current and one when stale; manual refresh and repair after restart work; publication races with an external write are fenced.

### B4 — The vault cache stops parsing
- Cache entries keep content and stat only; alias readers use `Store.CurrentNoteAliases`, property readers use `note_property_values`; delete the cache's dead surface (`Version`, tag index, `NoteAdapter.Frontmatter`, unused methods). Code references stay on the cache until a follow-up adds occurrence parity. `noderead/resolve_paths.go` is left for after EFF-2026-12-05-10-15.
- Exit: initial crawl performs zero projections; CLI/MCP/web alias, property, and health results match before and after on fixtures.

### B5 — Measure, review, close
- Re-run the profiled clone twice with identical provider availability (the first run absorbs relocation unless B2 removes it). Targets for the unchanged restart: allocations in the first 60 s ≤ 1.5 GB (from ~26 GB), peak footprint ≤ 300 MB (from 1.1–1.5 GB), steady footprint ≤ 200 MB (from 514–614 MB). Record actuals in Actual Delivered.
- Sol loop, council code review rounds, CI, close on the branch, pull request left for Drew to merge.

## Plan Approval

- plan-approved-by:: Drew Colthorp, 2026-12-05, in chat: "/council with astra, neon, and opus xhigh to plan a comprehensive set of changes ranging from the optimization issues throughout the system and the core design flaws and execute when we have a good plan. Use neon workers for dev. /full-stop". Approved scope: the council's merged plan above (B1–B5), delivered in one pull request left unmerged for Drew under the `full stop` authorization mode.
- Drew Colthorp, 2026-12-05, in chat, upgrading the mode: "/full-send this. After merge, proceed to the vault cache cleanup and whatever is necessary to do that well, and have things end up clean and fast. I'm hoping this simplifies and improves the code and architecture, in addition to perf wins. Council as needed". This pull request is now squash-merged under `full send` once the merge gate passes; the vault cache removal follows as a separate effort.

## Original Intended Delivery

An unchanged `rzm serve` restart re-parses nothing and runs no validation suite; startup allocation churn drops by an order of magnitude; memory evidence appears in job reports.

## Actual Delivered

Delivered batches B1, B2, B3, and B5 (with B4 moved to the follow-up vault-cache removal effort per recorded deviation):

- **B1 (Hot paths & memory evidence):**
  - Single-slot memoized `PreparedDocument` with immutable shared core and copy-on-bind mutable fields on `ontology.DocumentSnapshot`; identifier migration benchmark dropped from **17.9 MB → ~1.07 MB** per run (100 sections).
  - Single-pass source digest in `pkg/markdownsyntax/link_spans.go` replacing per-link JSON marshal; link-scan benchmark dropped from **3.06 MB → ~131 KB** per run (100 links).
  - `runtime/metrics` job allocation and heap metrics in lane job reports, bounded `runtime.memory` event on material `HeapLive`/`HeapReleased` changes, and loopback `RHIZOME_PPROF_ADDR` profiling hook.
- **B2 (Stop no-op startup & resync cascade):**
  - Single startup full discovery (`AutomaticBootCatchUp`) with watcher subscription and watch-root installation synchronized before boot scan; cold vault-cache warmup no longer triggers a second full read or resync; `ReplaceSelectionPolicy` with an unchanged policy no longer marks cache stale.
  - `indexcore.Publish` hashes bytes first, projects only changed notes, skips maintenance on proven no-op boot catch-up, retires orphaned `ontology_node_embedding_state` and `intel_chunks` rows by `note_path`/`chunk_id`, preserves `notes.indexer_version` across `ReplaceNoteMetadataSnapshot`, scopes `DerivedCode` tickets to actual code-embedding inputs (`doc_links(dst_kind='anchor')`, `DefDeltas`, retired code), and keeps `notes` and `ontology` retry paths separate while marking `DerivedNotes` on offline ontology schema transitions.
  - Unavailable embedding providers no longer block structural boot catch-up; `derivedScheduler` parks pending `ready=1` tickets (`CodeEmbeddingsFor` aligned across live runtime and boot indexing) and wakes on events instead of 250 ms polling.
  - Watcher ingress drops vault-local custom `indexPath` DBs and SQLite sidecars, routes `Ignored` and admitted hidden paths strictly to validation-only (never `affected`/`resync` or global graph), filters parent directory rescan entries from `cache.RefreshResult.Drained` on hidden swap renames, and installs `fsnotify` watches on non-hidden user-ignored directories for `IncludeIgnored` subscribers.
  - Removed absolute vault path from `metadataStateHash` (verified with path-copy parity test).
  - Updated derived-work TLA+ model (`check --deep` 29/29 and `check --resync` 25/25 passing).
- **B3 (Validation freshness decision, narrowed per deviation):**
  - Single startup validation owner: serve's readiness coordinator decides reuse from the stored input fingerprint after successful boot catch-up (boot catch-up skips validation when `AutomaticBootCatchUp` is set). Always binds writes to the writable index store.
  - Streaming final disk check (`NotesMatchPublishedState`, ~1.7 MB vs. ~65.7 MB benchmark), bounded preemption/external-priority retries, and writer-drain cancellation no longer joined onto projection errors (eliminating the corrupt-index livelock).
  - Coarse live validation invalidation rule: any validation-relevant non-indexed vault change emits one coalesced `ValidationInvalidated` per batch.
- **B5 (Measured before/after on 4,244-note APFS vault clone, embeddings enabled, no API key):**
  - Unchanged restart: **>300 s → 5 s** to idle; **27,701 MB → 1,545–1,547 MB** total allocated (~1,181 MB is the recorded vault-cache warmup deviation; `boot-catch-up` job **465.8 MB / 0.48 s**, `ontology.SyncPublishedPaths` **0 B / 0 calls**, non-cache `Provider.Project` **0 B**); peak footprint **959 MB → 116–121 MB**; steady footprint **268 MB → 116–121 MB**; peak RSS **1,176 MB → 154–156 MB**; live heap **41 MB**; validation-refresh jobs **0**.

## Execution Notes

- 2026-12-05T15:48:38Z: Effort opened on `t3/serve-reparse-memory` from `d14ace5de` after council planning (Astra, Opus, Neon at xhigh).
- 2026-12-05T18:20:00Z: Completed initial B1–B3 implementation batches; Round 1 council (Astra 5, Opus 6, Neon 6) + Sol (5) + independent Astra xhigh review (4) identified validation livelock on corrupt index, startup race, and derived-work gaps.
- 2026-12-05T19:15:00Z: Merged Fix A/B/C and ran Round 2 reviews (Sol 7, Astra 6, Opus 6, Neon 5); unified live validation invalidation to one coarse rule and dispatched R2-A, R2-B1, R2-B2.
- 2026-12-05T19:57:00Z: Profiled unchanged restart on merged R2 branch; Fix R3 resolved orphaned `ontology_node_embedding_state` rebuild loop (dropping `boot-catch-up` from 8.19 GB / 14.4 s to 465.8 MB / 0.48 s) and `ReplaceNoteMetadataSnapshot` `indexer_version` preservation.
- 2026-12-05T20:06:58Z: Live APFS clone measurement confirmed unchanged restart settles in 5 s at 1,545–1,547 MB total alloc and 116–121 MB peak/steady footprint (0 validation refreshes, 0 non-cache projections).
- 2026-12-05T20:18:00Z: Round 3 reviews (Neon 9 APPROVE, Astra 7, Opus 7, Sol 7); dispatched R4-Watcher and R4-Indexing for custom `indexPath` loop, `CodeEmbeddingsFor`, ignored/hidden event isolation, `fsnotify` user-ignored dirs, notes/ontology retry separation, and `DerivedCode` scoping.
- 2026-12-05T21:00:00Z: Round 4 reviews (Opus 9 APPROVE, Astra 8, Neon 8, Sol 8 — zero blockers); applied remaining 3 small fixes directly (watched ignored-dir move/remove event, filtering existing non-internal dirs from `cache.RefreshResult.Drained` on swap renames, marking `DerivedNotes` on `needOntologyGlobal`, plus admitted `.rhizome` dir events).
- 2026-12-05T21:11:43Z: Final verification passed — Sol R5 **9/10 APPROVE**, Neon R5 **10/10 APPROVE** (alongside Opus R4 **9/10 APPROVE**). Rebased cleanly onto `origin/main` (`c29f4fed1`, zero file overlap with #212).

## Deviations

Record differences from the frozen plan and scope, with their authority.

- **B4 moves to the vault cache removal effort.** The cache warmup still projects every selected note once per start, so SPEC-0104-US9 AC1 ("zero projections") is met for indexing, validation and derived work, but not for the cache. Drew directed the vault cache cleanup as the next effort ("After merge, proceed to the vault cache cleanup"), and deleting the cache removes this pass rather than patching it. Because AC1 is partial until that effort lands, `SPEC-0104-US9` stays `draft` rather than `satisfied`. Authority: full-send instruction, 2026-12-05.
- **B3 narrowed after review.** Validation snapshot reuse applies only to the startup decision, after a successful reconciliation. Live invalidations always rerun validation, coalesced. One final disk check stays on publishing runs; the duplicate drift layers are deleted. Reason: council round 1 and an independent review showed missing inputs and a live livelock in the broader design. Authority: full-send review-fix scope.
- **Deferred:** `derived_work_sequence` keeps one row per historical path and kind (independent review S12). It lives in `pkg/store/derived_work.go`, which EFF-2026-12-05-10-15 owned. Follow-up: a monotonic generation per kind, or compaction of retired path sequences.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- Remove the vault cache altogether in the follow-up effort so the remaining ~1.18 GB startup warmup projection disappears and `SPEC-0104-US9` AC1 can be marked `satisfied`.
- Compact or switch `derived_work_sequence` to a per-kind monotonic generation in `pkg/store/derived_work.go`.
- Order `DocLinksForAnchors` by a stable key (e.g. `src_path`) instead of `updated_at DESC` so top-5 related doc labels in code embeddings do not depend on edit history.

## Status

Closed on `t3/serve-reparse-memory` after rebase onto `origin/main`, TLA+ verification resync, full `make check`, and Sol/Council approval. Ready to open and merge PR under `full-send`, then proceed to the vault cache removal effort.
