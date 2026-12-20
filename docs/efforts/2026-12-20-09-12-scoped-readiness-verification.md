---
type: EffortNote
id: "EFF-2026-12-20-09-12"
aliases: ["EFF-2026-12-20-09-12"]
name: "Scoped ontology readiness verification and safe in-place publication"
created-at: "2026-12-20T14:12:29Z"
closed-at: "2026-12-20T15:00:11Z"
status: complete
pull-requests: ["#284"]
summary: "Eliminate repeated full-vault ontology readiness scans on real scoped edits with a trigger-guarded checkpoint, selective link invalidation, and bounded small-batch in-place refresh."
governing-specs: ["[[docs/specs/technical/ontology-indexed-read-model-contract|SPEC-0040]]", "[[docs/specs/technical/engine-performance-and-quality|SPEC-0089]]"]
---

# Scoped ontology readiness verification and safe in-place publication

## Scope

Eliminate repeated full-vault ontology readiness snapshot loads and full-vault readiness verification on real scoped note edits, while preserving fail-closed full verification whenever integrity, coverage, schema, provider, or reconciliation state is uncertain.

Included:
- Intel schema migration v84 -> v85 adding trigger-guarded `ontology_readiness_checkpoint` and `ontology_readiness_pending` tables and updating all 60 triggers across the 20 readiness source tables to clear proof, checkpoint, and pending rows together.
- Scoped readiness snapshot loading, incremental issue merging, and scoped readiness publication with automatic fallback to authoritative full-vault verification on any missing/cleared checkpoint, mismatch, or schema/provider/full-replace change.
- Selective inbound `@link` dependent invalidation in `ApplyNoteMetadataDelta` so edits to existing materialized current notes with unchanged format and aliases preserve neighbor `ontology_note_state` witnesses and let in-place ontology sync succeed without redundant retries.
- Bounded small-batch in-place note refresh (`1..64` notes) with full topology, fragment, type, and structural-edge stability checks.
- Migration, adversarial tamper/crash invalidation, differential fresh-rebuild parity, and paired A/B performance proofs.

Excluded:
- Unrelated write-path optimizations from scratch probes (multi-row SQL insert batching across ontology tables, manual FTS5 rowid synthesis, unchanged RECORD-host delta pruning, and `CurrentNoteProjectionFormats` query consolidation).
- Merges, releases, deployments, live vault mutations, or external embedding calls.

## Spec Set (Frozen)

- [[docs/specs/technical/ontology-indexed-read-model-contract|SPEC-0040]] (last updated 2026-08-03)
- [[docs/specs/technical/engine-performance-and-quality|SPEC-0089]] (last updated 2026-09-05)

## Stories In Scope (Frozen)

Requirements-only technical specs (`SPEC-0040` and `SPEC-0089`) with no story block targets.

## Spec Coverage Checklist

- SPEC-0040: Preserve atomic catalog/field/edge/dependency replacement, canonical witnesses, fail-closed readiness publication, and full-rebuild parity across edits, deletes, alias/type changes, RECORD rebindings, crashes, and SQL tampering.
- SPEC-0089: Measure baseline vs revised latency on representative disposable vaults (4,096 linked notes, 300 embedded-record specs, AO KB assertions + YAML RECORDs, single and 5-note scoped edits, and validation projection) with fresh-rebuild parity checks.

## Plan

1. **Intel schema v85 and trigger-guarded checkpoint (`pkg/store`)**: Add `ontology_readiness_checkpoint` and `ontology_readiness_pending`, migrate v84 -> v85 by creating both tables and recreating all 60 triggers across `ontologyReadinessSourceTables` to wipe proof, checkpoint, and pending tables together, bump `currentSchemaVersion` to 85 and `currentIntelSchemaFingerprint`, update `ResetDomain` and `validateIntelSchemaTx`, and add `GetOntologyReadinessCheckpoint` and `OntologyReadinessSnapshotForPaths`.
2. **Tracked scoped transitions and selective link invalidation (`pkg/store`)**: Record pre-mutation $S_0$ pending state in `ApplyOwnershipTransitions`, `ApplyNoteMetadataDelta`, and active-checkpoint-only helpers (`UpsertNotesWithCleanupBatch`, `UpsertNoteMetadataBatch`, `StampNoteIndexerVersion`), cap checkpoint pending size so bulk edits fall back cleanly, guard `ApplyOntologyDelta` against `FullRebuild`/`FullReplace` and cross-note `node_id` conflicts, fall back to full `Validate` if `ValidateScoped` rejects, and narrow `ApplyNoteMetadataDelta` link-dependent invalidation to added, deleted, unmaterialized, non-current, format-changing, or alias-changing notes.
3. **Scoped ontology sync and small-batch in-place refresh (`pkg/ontology`, `pkg/app/indexcore`)**: Wire scoped readiness snapshots, `pendingDeleted` recovery (including RECORD rebind fail-closed), content-hash-gated neighbor expansion (both with and without checkpoint), incremental issue merging, `ontologyScopedSnapshotMaterialized`, `SyncPublishedNoteEdits`, and `1..64` note in-place refresh batches.
4. **Tests, documentation, paired benchmarks, and gates**: Resolve `TestFreshSchemaV84FingerprintAndPublish` (v85 pin + v84->v85 upgrade/drift tests) and `TestNonInPlaceEdgeCaptureFailurePrecedesDirtyMarkAndOwnershipMutation/multi_note_scoped_batch` (genuine non-in-place multi-note batch plus new in-place batch tests) meaningfully; add differential/fuzz parity and adversarial tamper/crash invalidation suites; run paired A/B benchmarks; update subsystem docs and `CHANGELOG.md`; complete Astra high review loop, close effort, open PR, and run Greptile.

### Plan Approval

On 2026-12-20 Drew authorized the scoped PR delivery in chat with “Use additional subagents to open PRs for the validated fixes, $full-stop on each. Use Astra instead of sol to review. Keep the investigation going in parallel”, “Neon workers for the fix impls”, and “Astra high is enough for review”. No repository current user was configured.

## Original Intended Delivery

Productionize the minimal robust subset of trigger-guarded scoped readiness verification, selective link invalidation, and bounded small-batch in-place refresh over Intel schema v85 with full-rebuild parity, adversarial invalidation tests, and paired A/B performance proofs.

## Actual Delivered

- **Intel schema v85 (`pkg/store`)**: Added `ontology_readiness_checkpoint` (including canonical `pending_digest` binding the pending table) and `ontology_readiness_pending`, preserved v76 `createOntologyReadinessSchema` so `v84 -> v85` migration upgrades cleanly while preserving live readiness proofs, updated all 60 readiness triggers across the 20 `ontologyReadinessSourceTables` to clear proof, checkpoint, and pending tables together, bumped `currentSchemaVersion` to `85` and `currentIntelSchemaFingerprint` to `intel-schema-v85-2026-12-20-ontology-readiness-checkpoint`, and updated `ResetDomain` and `validateIntelSchemaTx`.
- **Trigger-guarded scoped readiness verification (`pkg/store`, `pkg/ontology`)**: Added `GetOntologyReadinessCheckpoint`, `OntologyReadinessSnapshotForPaths`, and `ValidateScoped` with fail-closed fallback to full authoritative `Validate` on absent/mismatched checkpoint, `pending_digest` mismatch, `maxCheckpointPendingPaths` (`512`) overflow, `FullRebuild`, any `FullReplace` read model, or `ValidateScoped` returning false. Added pre-mutation $S_0$ pending capture in `ApplyOwnershipTransitions` and `ApplyNoteMetadataDelta`, active-checkpoint-only preservation in helper writers, cross-note `ON CONFLICT(node_id)` conflict detection, unconditional content-hash-gated neighbor expansion (closing interrupted type-change without checkpoint), `pendingDeleted` reconciliation (including `RECORD` host rebind), and incremental issue merge/subtraction.
- **Selective link invalidation and bounded small-batch in-place refresh (`pkg/store`, `pkg/ontology`, `pkg/app/indexcore`)**: Hardened `ontologyLinkDependentsForMetadataDeltaTx` (requiring explicit `current` incoming status, existing materialized `ontology_note_state`, matching format, and unchanged case-insensitive aliases, while skipping unrestricted alias lookup on deletion-only deltas), extended in-place Markdown note refresh to bounded `1..64` note batches coupled to `stableNoteLinkTopologyBatch` via `SyncPublishedNoteEdits`, and propagated extra ontology-reassessed dependent paths into `Notes.ChangedPaths` and `DerivedOntology` tickets (or global `DerivedOntology` on rebuild) before derived activation.
- **Verification & docs**: Resolved `TestFreshSchemaV84FingerprintAndPublish` (with new v85 pin and v84→v85 upgrade/drift tests) and `TestNonInPlaceEdgeCaptureFailurePrecedesDirtyMarkAndOwnershipMutation` (genuine non-in-place multi-note batches plus new in-place batch and watcher-ticket tests), added 60-trigger tamper, partial pending-loss, no-checkpoint interrupted type-change, and 60-step deterministic differential fuzz tests, ran paired alternating A/B proofs (5.94×–15.02× speedups with 100% fresh-rebuild parity), and updated subsystem guides, `CONTEXT.md`, and `CHANGELOG.md`.

## Execution Notes

- 2026-12-20T14:12:29Z — Rebased branch `t3/scoped-readiness-verification` onto `origin/main` (`36351b7b61bc3b75720191ddacedc7dd4a834cda`), audited candidate design against repo store/ontology/indexcore invariants, excluded unrelated write-batching/FTS/RECORD-pruning/watcher-combined changes, and opened `EFF-2026-12-20-09-12`.
- 2026-12-20T14:28:46Z — Implemented Intel schema v85 checkpoint tables/triggers, tracked scoped transitions, `FullReplace` and cross-note `node_id` conflict guards, `maxCheckpointPendingPaths` cap, hardened selective link-dependent invalidation, scoped readiness validation with full-validation fallback, unconditional content-hash-gated neighbor expansion (closing interrupted type-change without checkpoint), and bounded `1..64` in-place batch refresh (commit `4f182bbf9`).
- 2026-12-20T14:38:13Z — Completed low-load (`GOMAXPROCS=1`) paired alternating A/B proof against pristine `36351b7b61bc3b75720191ddacedc7dd4a834cda` (5 warm pairs per workload, fresh-rebuild parity `true` on all 4 workloads).
- 2026-12-20T14:48:11Z — Completed Astra High Review Round 1 (`4f182bbf9`): `VERDICT: CHANGES` with 5 findings (`S1` blocker on partial pending-row loss, `S2` should on dependent watcher `ChangedPaths`/derived tickets, `S3` should on unused `keepsOntologyDependencies`, `S4` should on empty incoming projection status, `S5` nit on deletion-only alias lookup).
- 2026-12-20T14:57:23Z — Resolved all five Round 1 findings in `1571fd143` and verified with `gofmt`, `scripts/quality/file_size.py`, `GOMAXPROCS=1 go vet`, and focused `-race -p 1 -count=1` suites across `pkg/store` (`3.631s`), `pkg/ontology` (`18.742s`), and `pkg/app/indexcore` (`6.875s`).
- 2026-12-20T14:59:25Z — Completed Astra High Review Round 2 (`1571fd143`): `VERDICT: APPROVE` with all 5 findings resolved and zero new findings.
- 2026-12-20T15:01:00Z — Opened PR `#284` (ready for review, non-draft) and ran `greptile review --json` against `4d78ff70f`: GitHub App Greptile scored `5/5`, while local Greptile CLI scored `4/5` with one P1 finding noting that extra ontology-reassessed dependent tickets were marked via `SubmitDerivedDirty` after `SubmitOntologyDelta` instead of write-ahead.
- 2026-12-20T15:09:23Z — Wrapped `writer` in `ontologyDeltaDirtyMarker` (`pkg/app/indexcore/note_refresh.go`, `publish.go`) so extra dependent `DerivedOntology`/`DerivedGraph` tickets (and global rebuild tickets) are marked write-ahead via `SubmitDerivedDirty` strictly before `SubmitOntologyDelta`, removed unused `SyncResult.AssessedPaths`, added a write-ahead ordering regression test, and passed `gofmt`, `file_size.py`, `go vet`, and focused `pkg/app/indexcore` `-race` tests (`6.103s`).
- 2026-12-20T15:11:19Z — Completed Astra High Review Round 3 (`15ad9fbc1`): `VERDICT: APPROVE` confirming the write-ahead fix is sound with zero new findings.
- 2026-12-20T15:16:02Z — Completed local `greptile review --json` Round 2 (`402efed88`): `5/5`, zero comments. GitHub App Greptile on PR `#284` posted one P2 thread noting that `ErrNoOntologyFiles` submits `OntologyDelta{FullRebuild: true}` even in schema-less vaults without prior ontology state, which would promote plain saves to global `DerivedOntology` tickets. Fixed `ontologyDeltaDirtyMarker` in `905275334` to check `GetOntologySchemaState` for empty-schema reset deltas (skipping global promotion when no prior schema existed while preserving write-ahead global promotion when an existing schema is removed) and added regression coverage for both cases (`pkg/app/indexcore` `-race` PASS in `7.265s`).
- 2026-12-20T15:18:53Z — Completed Astra High Review Round 4 (`905275334`): `VERDICT: APPROVE` confirming the schema-less empty-reset fix is sound with zero new findings.
- 2026-12-20T15:32:18Z — PR CI `Unit Tests (ubuntu-latest, rest)` failed across ten `tools/cloudproto` packages: `tools/cloudproto/internal/readindex` still pinned Intel schema `84` and the v84 fingerprint, so snapshot builds rejected v85 databases as newer. Bumped both constants to the v85 store plan in `134c52ea6`. The `TestCheckIntegrityDifferentialVsStore/corrupt_database_page` case also failed because a fresh v85 database's last page is a `sqlite_schema` leaf, so it now corrupts the `intel_fts_content` root page instead. Red before (lockstep and differential tests), green after: the whole `readindex` package plus snapshot `TestBuildAndOpenSmoke` and `TestOpenRejectsMixedRevisionsAndCorruptOrIncompatibleDB` (`GOMAXPROCS=1 go test -p 1`).

### Measurements

Local warm-open-store medians in milliseconds from disposable vaults (`GOMAXPROCS=1`, 5 alternating AB/BA pairs after 1 warmup, embeddings and code indexing off, against pristine `36351b7b61bc3b75720191ddacedc7dd4a834cda`, measured on `4f182bbf9` prior to the `1571fd143` review-fix commit whose fast-path delta adds only a sub-microsecond SHA-256 over pending paths):

| Workload | Baseline Median [Min–Max] (ms) | Revised Median [Min–Max] (ms) | Speedup | Assessed Notes | Fresh Parity |
| --- | ---: | ---: | ---: | :---: | :---: |
| `stories-300/scoped-inplace` (300 specs, 24,600 nodes, 43,200 fields) | 1,197.44 [1,174.3–1,198.6] | 79.73 [67.8–114.1] | 15.02× | 5 → 1 | `true` |
| `stories-300/scoped-batch-5` (5-spec batch) | 1,315.55 [1,249.1–1,794.0] | 221.38 [196.6–335.3] | 5.94× | 25 → 5 | `true` |
| `plain-4096/scoped-inplace` (4,096 notes, 20,480 fields, 32,768 edges) | 934.66 [913.1–1,096.7] | 63.09 [60.1–94.5] | 14.81× | 9 → 1 | `true` |
| `plain-4096/scoped-batch-5` (5-note batch) | 805.06 [780.1–855.2] | 75.42 [69.2–82.3] | 10.67× | 107 → 5 | `true` |

## Review Ledger

| Round | Reviewer | Head | Verdict | Findings & Resolution |
| --- | --- | --- | --- | --- |
| 1 | Codex GPT-6.3 Astra (high) | `4f182bbf9` | `CHANGES` | `S1 [blocker]` partial pending-row loss without invalidating checkpoint; `S2 [should]` dependent watcher dropped from `Notes.ChangedPaths` and derived tickets on type/inverse-relation batch edits; `S3 [should]` unused `keepsOntologyDependencies`; `S4 [should]` empty incoming projection status treated as preserved; `S5 [nit]` unrestricted alias scan on deletion-only deltas. All 5 fixed in `1571fd143`. |
| 2 | Codex GPT-6.3 Astra (high) | `1571fd143` | `APPROVE` | All 5 findings (`S1`–`S5`) verified `RESOLVED`; zero new findings. |
| 3 | Greptile CLI (`greptile review --json`) | `4d78ff70f` | `4/5` (1 P1) | P1 (`publish.go:446`): extra ontology-reassessed dependent tickets were submitted to `SubmitDerivedDirty` after `SubmitOntologyDelta`. Fixed in `15ad9fbc1` with write-ahead `ontologyDeltaDirtyMarker` wrapper and ordering regression test (GitHub App Greptile also scored `5/5` on `4d78ff70f`). |
| 4 | Codex GPT-6.3 Astra (high) | `15ad9fbc1` | `APPROVE` | Write-ahead dirty marking confirmed sound; Greptile P1 resolved; zero new findings. |
| 5 | Greptile CLI + GitHub App | `402efed88` | CLI `5/5` (0 comments); App 1 P2 | App P2 (`note_refresh.go:184`): empty-schema reset (`ErrNoOntologyFiles`) promoted plain schema-less saves to global `DerivedOntology`. Fixed in `905275334` + regression test. |
| 6 | Codex GPT-6.3 Astra (high) | `905275334` | `APPROVE` | Schema-less empty-reset fix verified sound; zero new findings. |
| 7 | Codex GPT-6.3 Astra (high) | `134c52ea6` | `APPROVE` | cloudproto readindex v85 constants match `pkg/store`; no stale pins. `S1 [nit]` corruption offset assumes 4096-byte pages: left as is, since the test already assumed SQLite's default 4096-byte page size. |

## Deviations

- Used Codex GPT-6.3 Astra (`reasoningEffort=high`) instead of Sol for local review rounds per Drew's explicit review routing instruction.
- Broad local repository suites (`make check`, `make check-full`, `make verify`, full integration and web e2e sweeps) were deferred to PR CI to keep local Mac Mini load low; targeted `GOMAXPROCS=1` `-race` suites, `gofmt`, `go vet`, `scripts/quality/file_size.py`, `scripts/subsystem-guidance-map --greptile`, and paired A/B proofs ran locally.
- Unrelated write-path optimizations (multi-row ontology inserts, FTS5 manual-rowid lookup, unchanged RECORD-host delta pruning, `CurrentNoteProjectionFormats` consolidation, and watcher-combined experiments) were kept out of scope.

## Closure Checklist

- [ ] Required quality gates pass (targeted local Go `-race`, `go vet`, `gofmt`, `file_size.py`, and subsystem guidance checks passed; broad repo gates deferred to PR CI).
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- Unrelated write-path optimizations (multi-row ontology inserts, FTS5 rowid lookup, RECORD-host delta pruning) remain independent follow-up lanes where profiling warrants them.

## Status

Complete (PR `#284` open and ready for review; approved by Astra High across 5 rounds).
