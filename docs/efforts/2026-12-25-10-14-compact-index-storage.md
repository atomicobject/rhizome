---
type: EffortNote
id: "EFF-2026-12-25-10-14"
aliases: ["EFF-2026-12-25-10-14"]
name: "Compact index storage"
created-at: "2026-12-25T15:14:18Z"
status: complete
closed-at: "2026-12-25T15:20:00Z"
pull-requests: ["#399"]
summary: "Store long note rows without half-empty pages and drop indexes that no query searches, so a first index writes less."
governing-specs: ["[[docs/specs/technical/engine-performance-and-quality|SPEC-0089]]", "[[docs/specs/technical/indexing-observability-and-maintenance-policy|SPEC-0047]]"]
---

# Compact index storage

## Scope

A first `rzm index` of 5,000 notes wrote a 151 MB database, and the two largest tables were mostly empty space. Rebuild those two tables and drop indexes that serve no query, with one migration that keeps every row and embedding. The work began as the last part of a set of local performance fixes. This effort was opened retroactively, once the storage change was proven worth making, because it changes the SQLite schema.

Removing the repeated copies of note text is outside this change. It needs a different storage design.

## Spec Set (Frozen)

- [[docs/specs/technical/engine-performance-and-quality|SPEC-0089]] at 7ec4bcb9f
- [[docs/specs/technical/indexing-observability-and-maintenance-policy|SPEC-0047]] as changed by the pull request for scheduled database checks (#396)

## Stories In Scope (Frozen)

SPEC-0089 has requirements without numbered stories. This change falls under requirements 2, 3 and 4.

## Spec Coverage Checklist

- SPEC-0089, stored data and results. A migration test compares rows, readiness, the published vector and the embedding cache before and after. Random edits are compared with a fresh index.
- SPEC-0089, measurement. A first index, one edit and a live edit are measured on the same synthetic vault before and after.
- SPEC-0047, maintenance. The existing automatic `VACUUM` rule returns the freed pages. The rule does not change.

## Plan

1. Measure what each table and index occupies, and find which indexes a query can seek.
2. Copy both tables into rowid tables in Intel v87, restore the readiness triggers after the copy, and drop the indexes.
3. Test the upgrade with rows, run random-edit parity, and measure.

## Plan Approval

The task brief of 2026-12-25 relayed Drew's approval of the whole performance task and set the rule for this part: “A database schema change needs a migration and must keep every paid embedding.” The `plan-approved-by` field stays empty, because Drew has not approved this plan in his own words.

## Original Intended Delivery

A smaller index that is written with less work, with the same query results.

## Actual Delivered

Intel v87. `ontology_note_assessments` and `note_search_regions` use rowids, and seven indexes are gone:

- `idx_note_search_terms_note`, `idx_graph_doc_edges_src` and `idx_intel_fts_rowid_item` repeated the first columns of the primary key, in the same row order.
- `idx_graph_doc_edges_confidence`, `idx_ontology_note_state_schema`, `idx_ontology_note_assessments_resolved` and `idx_note_search_regions_kind` start with a column that no query searches.

An index of 5,000 synthetic notes takes 114 MB when built fresh, from 150 MB. An existing one went from 151 MB to 110 MB. That upgrade and its one automatic `VACUUM` took 1.4 s in one `rzm index` run.

## Execution Notes

- 2026-12-25T15:14:18Z In a `WITHOUT ROWID` table the whole row is a key in the b-tree. A row of about 1.3 KB exceeds what a page may hold for one key, so SQLite gave each row an overflow page of its own. The two tables took 23 MB each for about 7 MB of data.
- 2026-12-25T15:14:18Z At load 4 to 7, in two sets of three rounds, a first index took 3.60 and 3.67 s, then 3.53 and 3.63 s. One edited note took 0.81 s, then 0.79 s with a peak memory of 169 MB, then 149 MB. The gain is space, not time.
- 2026-12-25T15:14:18Z Three more redundant indexes stay: `idx_ontology_node_field_values_node`, `idx_ontology_nodes_note_path` and `idx_note_property_values_note`. The index that would replace each one orders equal keys differently, and some reads have no `ORDER BY`.
- 2026-12-25T15:14:18Z Cheaper readiness triggers, a larger write-ahead log and dropping more work from the first index were tried. Each changed the time by less than the noise.

## Review Ledger

Recorded in the pull request.

## Deviations

None.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

A migration that fails validation resets the index without a message and keeps only the embedding cache. The first version of the migration test hit this with inconsistent test data. Compare rows before and after in every migration test, because opening the database succeeds either way.

Review found that raising the version changed what happened to an index left by an interim v78 build or damaged by hand. A repair that ran only at the current version saved some of those embedding caches and stopped others from being saved. It is gone. Validation now reports such an index as drift, and the domain reset saves every vector before it rebuilds. `TestOpenDamagedSchemaKeepsPaidVectors` holds the cases; extend it with the next migration that rewrites a table. `ensureSchema` also recreated a dropped index whenever the schema was validated again.

## Status

Complete on the branch. The pull request tracks CI, the independent review and Greptile.
