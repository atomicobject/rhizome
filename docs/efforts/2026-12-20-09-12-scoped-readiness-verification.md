---
type: EffortNote
id: "EFF-2026-12-20-09-12"
aliases: ["EFF-2026-12-20-09-12"]
name: "Scoped ontology readiness verification and safe in-place publication"
created-at: "2026-12-20T14:12:29Z"
status: planned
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

Pending implementation and verification.

## Execution Notes

- 2026-12-20T14:12:29Z — Rebased branch `t3/scoped-readiness-verification` onto `origin/main` (`36351b7b61bc3b75720191ddacedc7dd4a834cda`), audited `/tmp/rzm-deeper.3gvQuHqP/proof/prototype.patch` against repo store/ontology/indexcore invariants, excluded unrelated write-batching/FTS/RECORD-pruning optimizations, and opened `EFF-2026-12-20-09-12`.
- 2026-12-20T14:28:46Z — Implemented Intel schema v85 checkpoint tables/triggers, tracked scoped transitions, `FullReplace` and cross-note `node_id` conflict guards, `maxCheckpointPendingPaths` cap, hardened selective link-dependent invalidation, scoped readiness validation with full-validation fallback, unconditional content-hash-gated neighbor expansion (closing `adv2_interrupted_type_change_no_checkpoint` false readiness), and bounded `1..64` in-place batch refresh. Resolved `TestFreshSchemaV84FingerprintAndPublish` (preserving v84 coverage plus new v85 pin + v84→v85 upgrade/drift tests) and `TestNonInPlaceEdgeCaptureFailurePrecedesDirtyMarkAndOwnershipMutation` (genuine non-in-place multi-note heading/wikilink fallback subcases plus new in-place batch tests). Added 60-trigger invalidation, adversarial tamper/crash recovery, and 60-step randomized differential fuzz parity suites.
- 2026-12-20T14:38:13Z — Completed low-load (`GOMAXPROCS=1`) paired alternating A/B proof against pristine `36351b7b61bc3b75720191ddacedc7dd4a834cda` (5 warm pairs per workload, fresh-rebuild parity `true` on all 4 workloads; raw evidence in `/tmp/rzm-deeper.3gvQuHqP/delivery/proof/paired_ab_results.json`).
- 2026-12-20T14:41:25Z — Passed targeted low-load checks (`GOMAXPROCS=1`, `-p 1`, `-count=1`): `gofmt`, `scripts/quality/file_size.py`, `go vet` (`pkg/store`, `pkg/ontology`, `pkg/app/indexcore`), `scripts/subsystem-guidance-map --greptile`, `-race` focused suites for `pkg/store`, `pkg/ontology`, `pkg/app/indexcore`, and focused `pkg/app/validationproduct`. Broad local sweeps (`make check-full`/`verify`) deferred to PR CI per load-management guidance.

### Measurements

Local warm-open-store medians in milliseconds from disposable vaults (`GOMAXPROCS=1`, 5 alternating AB/BA pairs after 1 warmup, embeddings and code indexing off, against pristine `36351b7b61bc3b75720191ddacedc7dd4a834cda`):

| Workload | Baseline Median [Min–Max] (ms) | Revised Median [Min–Max] (ms) | Speedup | Assessed Notes | Fresh Parity |
| --- | ---: | ---: | ---: | :---: | :---: |
| `stories-300/scoped-inplace` (300 specs, 24,600 nodes, 43,200 fields) | 1,197.44 [1,174.3–1,198.6] | 79.73 [67.8–114.1] | 15.02× | 5 → 1 | `true` |
| `stories-300/scoped-batch-5` (5-spec batch) | 1,315.55 [1,249.1–1,794.0] | 221.38 [196.6–335.3] | 5.94× | 25 → 5 | `true` |
| `plain-4096/scoped-inplace` (4,096 notes, 20,480 fields, 32,768 edges) | 934.66 [913.1–1,096.7] | 63.09 [60.1–94.5] | 14.81× | 9 → 1 | `true` |
| `plain-4096/scoped-batch-5` (5-note batch) | 805.06 [780.1–855.2] | 75.42 [69.2–82.3] | 10.67× | 107 → 5 | `true` |

## Review Ledger

Pending Astra High review loop.

## Deviations

None yet.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Pending verification.

## Status

In progress: implementing Intel schema v85 and trigger-guarded readiness checkpoint in `pkg/store`.
