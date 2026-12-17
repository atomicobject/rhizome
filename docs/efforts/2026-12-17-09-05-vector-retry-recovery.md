---
type: EffortNote
id: "EFF-2026-12-17-09-05"
aliases: ["EFF-2026-12-17-09-05"]
name: "Recover stalled embedding writes"
created-at: "2026-12-17T14:05:27Z"
status: complete
closed-at: "2026-12-17T14:36:41Z"
summary: "Repair legacy vector tables missed by migration and prevent repeated full preparation on schema drift."
governing-specs: ["[[docs/specs/technical/semantic-code-index-spine|SPEC-0011]]", "[[docs/specs/technical/semantic-runtime-lane-policy|SPEC-0044]]"]
---

# Recover stalled embedding writes

## Scope

A background runtime repeatedly prepared code and ontology embeddings that SQLite could never save. Repair the missing owner partition on writable upgrade, validate empty tables and keep failed work recoverable. Provider retry policy and live vault maintenance are outside this change.

## Spec Set (Frozen)

- [[docs/specs/technical/semantic-code-index-spine|SPEC-0011]] at 38db1f155
- [[docs/specs/technical/semantic-runtime-lane-policy|SPEC-0044]] at 38db1f155

## Stories In Scope (Frozen)

Both specs describe requirements without numbered stories. This repair covers vector persistence and scheduler recovery.

## Spec Coverage Checklist

- SPEC-0011. Check upgrades, vector preservation and publication on a copy of an affected index.
- SPEC-0044. Check that schema drift stops repeated work while transient failures and independent work retain their scheduling behavior.

## Plan

Extend the Intel migration and validation to include empty physical tables. Keep the scheduler’s pause state in memory so the next runtime can resume durable tickets. Test both paths and document the recovery boundary.

## Plan Approval

2026-12-17, original plan. “OK. Do all three. Use neon workers. $full-send with Astra med for sol loop.”

## Original Intended Delivery

Restore embedding publication without discarding vectors or retrying a broken schema indefinitely.

## Execution Notes

- 2026-12-17T14:05:27Z Opened after diagnosis. A private copy of an Intel v82 database reproduced the missing owner_type error on a full ontology ticket with deterministic local embeddings.
- 2026-12-17T14:20:30Z The derived-work model check produced all 25 expected outcomes. Schema failures are outside its model. The scheduler test verifies typed drift, preserved tickets, graph progress and recovery after restart.

- 2026-12-17T14:29:44Z The offline scheduler replay failed on both full tickets before repair. With the fix, both v82 and v83 copies upgraded, cleared all seven tickets and stored 49,885 code and 9,149 ontology vectors each. The v83 replay passed SQLite quick_check.
- 2026-12-17T14:31:34Z The first make check-full run saw one unexpected watcher invalidation. The affected test passed ten isolated race runs and the full bootstrap package passed on rerun.
- 2026-12-17T14:36:41Z The second `make check-full` passed, reusing cached Go results where available. The isolated replay used local vectors and made no provider calls.

## Review Ledger

- sol-loop. GPT-6.3 Astra at medium approved the behavior diff in one round with no findings.

## Actual Delivered

Intel v84 repairs missing owner partitions on existing vector tables. Migration and validation check physical tables and dimensions referenced by metadata. The scheduler records a schema_drift failure, pauses the affected kind and leaves tickets ready for the next runtime. The shared readiness cache now requires a valid partition on both search and write paths.

## Deviations

None. Only typed schema drift triggers the pause. Other failures retain their previous retry policy.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

The migration regression test starts with an empty physical vector table. Metadata alone cannot prove which tables exist.

## Status

Complete on the branch. The pull request tracks CI and Greptile review.
