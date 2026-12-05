---
type: EffortNote
id: EFF-2026-12-05-10-15
aliases: [EFF-2026-12-05-10-15]
name: General query engine performance
created-at: 2026-12-05T15:15:00Z
status: active
summary: Eliminate four general query and view-loading bottlenecks across Rhizome's GraphQL executor, noderead hydration, server read cache, SQLite write lanes, and web kit freshness without any starter-specific logic.
governing-specs:
  - "[[experiences]]"
  - "[[ontology-graphql-query-contract]]"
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

In progress.

## Execution Notes

- 2026-12-05T15:15:00Z: Effort opened on branch `t3/general-query-engine-performance` from `d14ace5de` (`origin/main`).
- 2026-12-05T15:18:00Z: Captured synthetic baseline benchmarks (`go test -tags fts5 -run '^$' -bench ... -benchtime=3x`, Apple M4 Pro):
  - `BenchmarkQuery1300_PathOnly`: `53.7 ms/op`, `65.9 MB/op`, `500,920 allocs/op`
  - `BenchmarkQuery1300_SelectiveScalars`: `57.6 ms/op`, `67.0 MB/op`, `523,924 allocs/op`
  - `BenchmarkQuery1300_SectionsIndexBacked`: `444.4 ms/op`, `387.7 MB/op`, `3,362,915 allocs/op`
  - `BenchmarkQuery1300_ColdContentParallel`: `101.0 ms/op`, `76.5 MB/op`, `599,840 allocs/op`
  - `BenchmarkQuery1300_MultiRootOrientation`: `90.2 ms/op`, `105.7 MB/op`, `768,380 allocs/op`
  - `BenchmarkWebGraphQL_SectionsCachedRepeat` (400 notes): `76.8 ms/op`, `43.2 MB/op`, `451,113 allocs/op` (cache bypassed)
  - `BenchmarkWebGraphQL_RecordMultiRootCachedRepeat` (400 notes + 80 RECORD): `12.7 ms/op`, `14.4 MB/op`, `122,682 allocs/op` (cache bypassed)
  - `BenchmarkWebGraphQL_ReadDuringValidationChurn` (400 notes): `13.8 ms/op`, `12.6 MB/op`, `108,772 allocs/op` (cache busted on validation write)

## Deviations

None.

## Closure Checklist

- [ ] Synthetic ~1,300-note before/after benchmarks recorded.
- [ ] Focused Go (`-race`), TLA+ `derived-work-verification`, and Vitest checks pass.
- [ ] `make check-full`, `./scripts/rzm validate`, and `frozen-scope-drift` pass.
- [ ] Subsystem notes (`graphql-query`, `noderead`, `web`, `stores`) and `CONTEXT.md` updated.
- [ ] Sol Loop (`gpt-6.2-sol`), Astra (`gpt-6.2-astra`), and Carbon (`gemini-4-carbon`) reviews completed and findings resolved.

## Compounding Follow-ups

To be populated at closure.

## Status

Active — capturing baseline synthetic benchmarks before launching parallel lanes.
