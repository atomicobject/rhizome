---
type: EffortNote
id: "EFF-2026-12-22-15-52"
aliases: ["EFF-2026-12-22-15-52"]
name: "Typed reads during startup indexing"
created-at: "2026-12-22T15:52:26Z"
closed-at: "2026-12-22T16:32:03Z"
status: complete
pull-requests: ["#307"]
summary: "Keep typed views usable while startup indexing runs: ignore label-only schema edits, publish the ontology before code, and wait briefly for a pending publication."
governing-specs: ["[[docs/specs/technical/public-api-graphql-rest-contract|SPEC-0057]]", "[[docs/specs/technical/ontology-indexed-read-model-contract|SPEC-0040]]"]
---

# Typed reads during startup indexing

## Scope

Opening a vault whose schema changed since the last run made every typed view fail for the length of the startup index, about 12 seconds in this repository. The saved index was present, but the schema check rejected it. This effort keeps those views usable.

Included:
- Type-level `@display` labels no longer count as a schema change for the stored ontology.
- The ontology publishes before code is indexed.
- Typed GraphQL and query-recipe reads wait up to 10 seconds for a pending publication.

Excluded: changes to stored row formats, the startup gate, ownership reconciliation, and the web client's retry.

## Spec Set (Frozen)

- [[docs/specs/technical/public-api-graphql-rest-contract|SPEC-0057]] (last updated 2026-07-15 when frozen)
- [[docs/specs/technical/ontology-indexed-read-model-contract|SPEC-0040]] (last updated 2026-08-03)

## Stories In Scope (Frozen)

Requirements-only technical specs with no story block targets.

## Spec Coverage Checklist

- SPEC-0057: a typed read waits for a pending publication, then returns the existing retry response. A mismatch that waiting cannot fix fails at once.
- SPEC-0040: stored rows, readiness rules, and full-rebuild parity stay the same.

## Plan

1. Split the schema hash. `Schema.Hash` covers what stored rows depend on, and `Schema.SourceHash` covers every authored byte for in-memory caches that show labels.
2. Reorder `indexcore.Publish` to notes, metadata, ontology, then code. Resolve note-to-code mentions again once code is indexed, because note ingestion reads the code index.
3. Poll for publication in the web query admission path, with a bound and early rejection.
4. Prove it with regression tests and paired startup timings on a disposable copy, then run the review stack.

### Plan Approval

On 2026-12-22 Drew was given three proposed fixes (ignore display-only ontology changes, update the ontology before the code index, have queries wait briefly for the update) and replied "Do all three /full-send astra reviewer". No repository current user was configured.

## Original Intended Delivery

The three fixes above, merged after an Astra review.

## Actual Delivered

- `pkg/ontology/schema/schema_hash.go` computes both hashes. Vaults without type labels keep their old hash.
- Only a type that lists `Section` among its interfaces takes the Section fields. Label text no longer adds them. Materialization version 33 rebuilds saved rows once.
- `pkg/app/indexcore/publish.go` publishes the ontology before `index_code`, and `note_mentions.go` replaces the mentions of the ingested notes once code is current. An ontology build failure is reported after code is indexed, as before. A failed ontology write now ends the run before code is indexed, because it cancels the shared writer.
- `pkg/app/web/ontology.go` waits for a pending publication through `awaitPublishedQuerySchema`.
- A label-only edit in a running app still tells open pages to reload the schema.

## Execution Notes

- 2026-12-22T15:41:47Z: A plain reorder lost note-to-code mentions for code indexed in the same run. Three guard tests caught it, and the mention refresh fixes it.
- 2026-12-22T16:32:03Z: `make check-changed RACE=1` and the integration suites pass. One unrelated `projectionwatch` test with a 250 ms deadline missed it once while a review shared the CPU, then passed 10 of 10 runs alone.
- 2026-12-22T15:50:00Z: Both builds stored the same 559 note-to-code mentions after the same startup. So did a new-build run that was killed while indexing code and then restarted.

### Measurements

A disposable clone of this repository, embeddings off, on an Apple silicon Mac. Each run starts from a saved index at `8c0ce2ed7` with the files of `c80741d22` checked out, then starts `rzm serve` and queries efforts and stories. "Old" is `c80741d22`. Builds alternated.

| Change since the last run | Build | Runs | First answer (s) | Failed requests before it | Index complete (s) |
| --- | --- | ---: | ---: | ---: | ---: |
| Type labels, notes, code | Old | 7 | 11.5 to 13.9 | 43 to 52 | 13.8 to 17.0 |
| Type labels, notes, code | New | 6 | 0.13 to 0.80 | 0 | 13.8 to 18.2 |
| New schema field, notes, code | Old | 2 | 12.8, 13.8 | 48, 51 | 15.9, 16.9 |
| New schema field, notes, code | New | 2 | 6.3, 5.7 | 0 | 16.6, 16.0 |

The mention refresh took 46 to 61 ms in an ordinary run and 111 to 127 ms in recovery runs that checked every note. The slowest new run (0.80 s, 18.2 s) was the first launch of a freshly built binary, with the round 1 review fixes.

The first start after upgrading rebuilds the ontology once, because the materialization version changed. Typed reads waited 5.6 seconds for a full rebuild in this repository.

## Review Ledger

| Round | Reviewer | Head | Verdict | Findings and resolution |
| --- | --- | --- | --- | --- |
| 1 | Codex GPT-6.3 Astra (xhigh) | `572e5660e` | `CHANGES` | R1 (blocker): a display group named `Section` could add fields to a type. Section detection now reads only the interface list. R2: the wait now bounds every database read and stops when a newer Rhizome wrote the index. R3: a failed ontology write cancels the shared writer, so code cannot be indexed after it; the docs now limit the promise to build failures. R4: the embedding signature uses the type name in place of its label. R5: the refresh replaces a note's mentions. R6: the refresh stops on cancellation. Both nits fixed. |
| 2 | Codex GPT-6.3 Astra (xhigh) | `92b59e0c8` | `CHANGES` | R1 to R6 resolved for their original cases. R7 (blocker): the Section fix changes fields for the same schema hash, so the materialization version moves to 33. R8: a failed lookup during the refresh now fails the run, so recovery repairs it. R9: a request that waited checks the schema on disk again before it runs. R10: comments between label arguments no longer count as a schema change. R11: comment corrected. |
| 3 | Codex GPT-6.3 Astra (xhigh) | `8c3394845` | `CHANGES` | R7 to R11 resolved. R12: a label edit during the wait left the current user unresolved; the request now keeps the schema it was prepared with. R13: schema admission reads the files again on every check, so a selected-note read that waited is covered (0.18 ms per check). R14: a label line after a comment no longer causes a rebuild. |
| 4 | Codex GPT-6.3 Astra (xhigh) | `18740594d` | `APPROVE` | R12 to R14 resolved. R15 (nit): a label placed before another directive on an indented line after a comment still causes one extra rebuild. Left as is, because the layout is unusual and the cost is one rebuild. R16 (nit): two test callbacks could hang if a file write failed. Fixed. |
| 5 | Greptile CLI (`greptile review --json`) | `0877ed4fd` | `5/5` | No comments. |
| 6 | Codex GPT-6.3 Astra (xhigh) | `6013c258d` | `CHANGES` | Reviewed a Windows mention fix and the note indexer version bump that Greptile asked for with it. The bump could drop note vectors in a vault without an ontology and lose mentions after a failed lookup. Both commits are reverted. The Windows bug predates this effort and needs its own change. |

## Deviations

- Astra reviews in place of Sol, at Drew's request.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- On Windows, a mention with two or more folders, such as `@embeddings.codeindex.types.Item`, does not link to its code, because `matchesTailQualifier` compares backslashes with slashes. The same function matches `api` against `src/api2` on every platform. A fix needs a note repair that keeps existing vectors and mentions.
- A note replaced by a rename while an index batch runs can keep its old sections under its new metadata, so search returns old text. CI hit this once in `TestProjectionDirectoryChangeSyncAndSealLifecycle`. A Linux probe that repeats that step with random pauses of up to 12 ms failed 40 of 1,395 rounds on `c80741d22` and 46 of 1,360 on `6013c258d`, so this effort did not introduce it.

## Status

Complete. Astra approved the change, and the race, integration, and content checks pass locally.
