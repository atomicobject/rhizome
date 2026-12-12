---
type: EffortNote
id: EFF-2026-12-05-10-15
aliases: [EFF-2026-12-05-10-15]
name: General query engine performance
created-at: 2026-12-05T15:15:00Z
status: complete
summary: Eliminate four general query and view-loading bottlenecks across Rhizome's GraphQL executor, noderead hydration, server read cache, SQLite write lanes, and web kit freshness without any starter-specific logic.
governing-specs:
  - "[[docs/specs/technical/experiences]]"
  - "[[ontology-graphql-query-contract]]"
pull-requests: ["#212"]
closed-at: "2026-12-07T19:12:34Z"
---

# General query engine performance

## Scope

Improve general Rhizome GraphQL query execution, note/section hydration, server read-cache coverage, and browser freshness stability for large vaults (~1,300+ notes, mixed Markdown and YAML `RECORD` types):

1. **Index-backed Markdown section reads & parallel cold projections:** Serve `FieldKindSection` fields (structure, scalar/enum/link fields, outbound `SUBTREE` `@neighbors`, nested index-backed sections) from indexed SQLite rows (`ontology_nodes`, `ontology_node_field_values`, `ontology_edges` `section_neighbor`) with zero disk opens and full server read-cache coverage; parallelize unavoidable cold content/projection reads across a bounded worker pool and upgrade `noteformat.projectionMemo` to a 4,096-entry LRU.
2. **Selective note hydration:** Pass exact requested property names into `CurrentNotePropertyValues`, skip unselected tags/issues/catalog-fields/assessments, reuse `OntologyNodesByTypePlan` type rows, and skip no-op `Scope.Execute` calls.
3. **Concurrent multi-root GraphQL execution & `RECORD` read-cache coverage:** Run independent read-only top-level GraphQL roots concurrently in a bounded worker pool with deterministic result/error/warning merging, and classify `RECORD` embedded node fields in `graphQLFieldKey` so YAML/JSON record queries hit the read cache.
4. **Decoupled generation & composite `useQuery` freshness:** Decouple content/graph generation (`epoch.writes.schema.views.config`) from validation generation (`withValidationWriteTx`) and exclude derived-work tickets / embedding chunks (`withEmbeddingWriteTx`) from moving content generation or emitting `index.changed`; eliminate composite `useQuery` self-racing and inherit unanimous response generations in `web/kit`.

Exclusions: no starter-specific (`ao-kb`) logic, no SQLite schema migrations unless strictly required, and inbound `SUBTREE` section neighbor body scans remain projected.

## Spec Set (Frozen)

- [[experiences|SPEC-0136]] (R4 and R8 amended in this effort)
- [[ontology-graphql-query-contract|SPEC-0042]]

## Stories In Scope (Frozen)

- [[experiences#^SPEC-0136-US5|Read once per index change]]
- [[experiences#^SPEC-0136-US8|Know it stays fast]]

## Spec Coverage Checklist

- Index-backed Markdown section selections open zero note files and hit the server read cache.
- Cold content and projection reads parallelize across a bounded worker pool without thrashing `noteformat.projectionMemo`.
- Note hydration loads only requested properties, tags, catalog fields, and assessments.
- Multi-root GraphQL operations execute independent read-only roots concurrently with deterministic ordering and race-free state.
- YAML/JSON `RECORD` index-backed fields are classified in `graphQLIndexFields` and covered by `TestGraphQLReadCacheClassifiesEveryReachableField`.
- Validation runs and embedding/derived-work passes never advance `IndexGeneration`, never bust unrelated read-cache entries, and never refetch unrelated browser queries; validation-reading queries (`validation` root, `issueCount`) still refresh on validation updates.
- Composite `useQuery` wrappers over `graphql()` do not self-race or lose their response generation.
- Synthetic ~1,300-note Go benchmarks permanently track before/after performance without external vault dependencies.

## Plan

Execute via a baseline commit (effort, SPEC-0136 amendment, synthetic ~1,300-note benchmarks), followed by three non-overlapping parallel worktree lanes:

1. **Lane 1 (`pkg/ontology/query`, `pkg/ontology/noderead`, `pkg/noteformat`):** Selective note hydration, index-backed Markdown section resolution + parallel cold projections + LRU `projectionMemo`, and bounded concurrent multi-root execution.
2. **Lane 2 (`pkg/store`, `pkg/app/bootstrap`, `pkg/app/web`):** Split store write lanes (`withValidationWriteTx`, `withEmbeddingWriteTx` for `derived_work*`/`intel_chunks`/`session_items`), stop `index.changed` on pure embedding derived acks, decouple `IndexGeneration` from `ValidationGeneration`, fix `RECORD` + index-backed `Section` read-cache classification, and run `derived-work-verification` TLA+ checks.
3. **Lane 3 (`web/kit`, `web/src`):** Track `validationGeneration` alongside `generation`, shallow unanimous generation inheritance + `stampGeneration` helper for composite `useQuery` wrappers, fix `frameGeneration.read` self-racing, and scope `validate.changed` invalidation to validation-dependent queries.

Integrate all three lanes, measure after benchmarks, update subsystem contracts and `CONTEXT.md` notes, run `make check-full` + validation gates, then complete Sol Loop (`gpt-6.2-sol`) and independent reviews from Astra (`gpt-6.2-astra`) and Carbon (`gemini-4-carbon`).

## Plan Approval

Drew Colthorp approved proceeding efficiently with parallel subagents, Sol Loop, and independent reviews from Astra and Carbon in chat on 2026-12-05.

## Original Intended Delivery

Eliminate all four general engine bottlenecks with synthetic ~1,300-note before/after Go benchmarks, deterministic work-counter tests, TLA+ derived-work verification, web unit tests, and full review coverage.

## Actual Delivered

Implemented all four general query and view-loading performance improvements across three merged worktree lanes plus integration polish:
- **Index-backed Markdown sections, parallel cold projections, and byte-capped LRU memo:** `SectionSelectionReadsIndexOnly` + batched SQLite section resolution (`ontology_nodes`, `ontology_node_field_values`, `ontology_edges` with authored `OccurrencesJSON` ordinals at `OntologyMaterializationVersion = 31`), bounded parallel cold content/projection reads (`min(GOMAXPROCS, 8)` fenced by `cacheGeneration`), and a 4,096-entry / 32 MiB byte-budgeted LRU in `pkg/noteformat/projection_memo.go`.
- **Selective note hydration & flag-gated assessment decode:** `NoteHydrateFields` mask + incremental per-path `noteHydrateState`, `Scope.SeedNoteTypes`, `Scope.IssueAssessmentsByPaths` (skipping `assessment_json` decode for healthy notes when `MaterializationVersion == OntologyMaterializationVersion`), authored `updatedAt`/`issueCount` shadowing handling, skipped no-op `Scope.Execute` calls, and skipped `ROW_NUMBER()`/`MAX() OVER` window functions in `OntologyNeighborhood` when `PerSourceLimit <= 0` (`joined AS MATERIALIZED`).
- **Concurrent multi-root GraphQL execution & `RECORD`/section read-cache coverage:** Bounded concurrent read-only root execution (`min(units, max(2, min(GOMAXPROCS, 4)))`) with deterministic merging; `EmbeddedRecord` + concrete-note `SectionSelectionReadsIndexOnly` classification in `pkg/app/web/graphql_read_cache.go`.
- **Decoupled generation & web kit freshness:** `withValidationWriteTx` + persisted `Store.ValidationStateRevision` + `ValidationGeneration` (`Rhizome-Validation-Generation`, `extensions.validationGeneration`, `/api/v1/status`, `GlobalEvent.ValidationGeneration`, edit-session and query-recipe view propagation); `withEmbeddingWriteTx` for `derived_work.go`, `replaceIntelChunks`, and `session_items.go`; `GlobalEventIndexChanged` gated to `DerivedGraph` only; `web/kit` `validationGeneration` tracking, shallow unanimous generation inheritance + conflict preservation + `stampGeneration`, and cold-mount composite `useQuery` self-race fix.

## Review Ledger

- **Sol Loop (`codex/gpt-6.2-sol`, 5 rounds):** Resolved all 14 findings (`S1`–`S14`) with focused regression tests: copied section `SelectionSet` slices (`S1`), authored `section_neighbor` `OccurrencesJSON` ordering + `OntologyMaterializationVersion = 31` (`S2`), cross-type overlapping `@contains` sibling ambiguity (`S3`), complete `projectionMemo` byte estimation + bounded UTF-8 HTML script slicing (`S4`, `S14`), explicit `generationConflict`/`validationGenerationConflict` propagation (`S5`), non-looping error settlement (`S6`), edit-session + query-recipe view `ValidationGeneration` propagation (`S7`, `S8`), 32-child unanimous-inheritance cap (`S9`), joined validation-dependent view flight reruns (`S10`, `S13`), section fallback error reporting (`S11`), and deterministic joined-flight test cleanup (`S12`).
- **Independent Review — Astra (`codex/gpt-6.2-astra`):** Fixed both findings (`A1` cross-process `SetValidationError` invalidation via `Store.ValidationStateRevision`; `A2` applying `first` before hydrating outbound subtree targets).
- **Independent Review — Carbon (`antigravity/gemini-4-carbon-high`):** Fixed `C1` (`codeGeneration` 5-part token), `C2` (concrete-note section cache admission + nested target note-file check + embedded section neighbor exclusion), `C3` (`Note`/`Node` concrete types + `intersectStrings` nil-vs-empty), `C4` (`OnlyProperties` upgrade key clearing & section-summary catalog restoration), `C5` (same cross-process validation state revision as `A1`), `C6` (torn multi-batch `readNodes` conflict preservation), `C7` (`ReadOverlay` guard in `resolveSectionStructuralField`), `C9` (`/api/v1/status` + `GENERATION_MESSAGE` + payloadless validation invalidation), and `C10` (overlay `ResolvedType` seeding, OR-accumulated `usesValidation`, SPEC-0136 wording). Verified `C8` is a false positive (`markdownsyntax.ATXHeading` rejects empty Markdown headings) and added a regression test for punctuation-only headings.

## Execution Notes

- 2026-12-05T15:15:00Z: Effort opened on branch `t3/general-query-engine-performance` from `d14ace5de` (`origin/main`).
- 2026-12-05T15:18:00Z: Captured synthetic baseline benchmarks (`go test -tags fts5 -run '^$' -bench ... -benchtime=3x`, Apple M4 Pro).
- 2026-12-05T15:45:00Z: Completed and merged all 3 parallel worktree lanes cleanly (`t3/web-validation-generation`, `t3/decouple-query-write-lanes-cache`, `t3/optimize-query-hydration-sections`) with zero conflicts.
- 2026-12-05T16:07:00Z: Split oversized files for the 500-line ratchet, wired `graphql_read_cache.go` directly to `SectionSelectionReadsIndexOnly`, added 32 MiB byte budget to `noteformat.projectionMemo` (per parallel memory effort coordination), added `Scope.IssueAssessmentsByPaths` flag-gated assessment decode fast path, and fixed authored `updatedAt`/`issueCount` shadowing in `selection_needs.go`.
- 2026-12-05T16:05:52Z: Measured synthetic before/after benchmarks (`-benchtime=3x`, Apple M4 Pro):

| Benchmark | Baseline (`99639a5a4`) | Final (`91894a6eb`) | Speedup |
| --- | ---: | ---: | ---: |
| `BenchmarkQuery1300_PathOnly` | 53.7 ms (65.9 MB, 501K allocs) | **7.2 ms** (11.9 MB, 84K allocs) | **7.5×** |
| `BenchmarkQuery1300_SelectiveScalars` | 57.6 ms (67.0 MB, 524K allocs) | **15.2 ms** (18.8 MB, 158K allocs) | **3.8×** |
| `BenchmarkQuery1300_SectionsIndexBacked` | 444.4 ms (387.7 MB, 3.36M allocs) | **82.0 ms** (133.7 MB, 782K allocs) | **5.4×** |
| `BenchmarkQuery1300_ColdContentParallel` | 101.0 ms (76.5 MB, 600K allocs) | **28.3 ms** (26.0 MB, 196K allocs) | **3.6×** |
| `BenchmarkQuery1300_MultiRootOrientation` | 90.2 ms (105.7 MB, 768K allocs) | **33.9 ms** (56.6 MB, 380K allocs) | **2.7×** |
| `BenchmarkWebGraphQL_SectionsCachedRepeat` (400 notes) | 76.8 ms (43.2 MB) | **0.16 ms** (124 KB) | **484×** |
| `BenchmarkWebGraphQL_RecordMultiRootCachedRepeat` (400+80) | 12.7 ms (14.4 MB) | **0.17 ms** (96 KB) | **77×** |
| `BenchmarkWebGraphQL_ReadDuringValidationChurn` (400 notes) | 13.8 ms (12.6 MB) | **0.23 ms** (69 KB) | **61×** |

- 2026-12-07T19:12:34Z: Closed after the merge of PR #212 on authority of Drew Colthorp in chat on 2026-12-07: "OK close those out." The closure pass was skipped on the branch; delivery, checklist, and review evidence above were already complete. No stories marked `satisfied` (see Status).

## Deviations

- Added a 32 MiB estimated retained-byte budget alongside the 4,096-entry cap on `noteformat.projectionMemo` so long-lived `rzm serve` processes bound resident heap even on large vaults.
- 2026-12-06, from outside this effort (frozen-scope-drift acknowledged via EFF-2026-12-06-12-35): EFF-2026-12-06-12-35 (SPEC-0145) added the "Grouped Counts" section (`groupCounts`) to SPEC-0042. It's an additive root, it changes none of the behavior this effort froze, and this effort's scope stays the same.
- Noted pre-existing gap in `pkg/markdownsyntax/structure/projection_inline.go:ScanInlineFieldsInSegment` (stops inline values at `\n` when populating `ontology_node_field_values`, while `SectionInlineProperties` joins continuation lines); tracked as a follow-up rather than widening scope into markdown syntax indexing.

## Closure Checklist

- [x] Synthetic ~1,300-note before/after benchmarks recorded.
- [x] Focused Go (`-race`), TLA+ `derived-work-verification`, and Vitest checks pass.
- [x] `make check-full`, `./scripts/rzm validate`, and `frozen-scope-drift` pass.
- [x] Subsystem notes (`graphql-query`, `noderead`, `web`, `stores`) and `CONTEXT.md` updated.
- [x] Sol Loop (`gpt-6.2-sol`), Astra (`gpt-6.2-astra`), and Carbon (`gemini-4-carbon`) reviews completed and findings resolved.

## Compounding Follow-ups

- Consider supporting multiline inline continuation lines in `pkg/markdownsyntax/structure/projection_inline.go:ScanInlineFieldsInSegment` so indexed `ontology_node_field_values` matches `SectionInlineProperties` on multiline inline properties.

## Status

Complete. Delivered in PR #212 (`c29f4fed1`, merged 2026-12-05). Closed after the merge on 2026-12-07: the work was finished and verified before the PR, but `effort-close` was not run on the branch. SPEC-0136-US5 and SPEC-0136-US8 stay `draft` because this effort delivered only their query-engine share; their frame-reuse and CI-regression criteria belong to other SPEC-0136 work.
