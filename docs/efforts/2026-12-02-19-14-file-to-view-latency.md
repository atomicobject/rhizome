---
type: EffortNote
id: EFF-2026-12-02-19-14
aliases: [EFF-2026-12-02-19-14]
name: Reduce file and click latency
created-at: 2026-12-03T00:14:28Z
status: complete
summary: Reduce the time between a file edit or UI action and the updated view, and preserve the reader's position through refreshes.
governing-specs:
  - "[[indexing-pipeline-architecture]]"
  - "[[ontology-edit-replay-conflict-contract]]"
  - "[[custom-view-apps]]"
---

# Reduce file and click latency

## Scope

Measure a direct file write, an editor's temporary-file replacement and a Save from another open window. Reduce work on those paths while preserving rebuild equivalence and edit conflict detection. Fix scroll changes that can be reproduced in a native note or framed view.

## Spec Set (Frozen)

The selected contracts are [[indexing-pipeline-architecture|SPEC-0012]], [[ontology-edit-replay-conflict-contract|SPEC-0046]] and [[custom-view-apps|SPEC-0105]] at `62f6aa0b5`. The [performance investigation](../performance/file-to-view-latency.md) records the workloads.

## Stories In Scope (Frozen)

- [[indexing-pipeline-architecture#^SPEC-0012-US2|Indexing throughput and correctness]]
- [[ontology-edit-replay-conflict-contract#^SPEC-0046-US4|Concurrent edits and publication]]

## Spec Coverage Checklist

- Compare warm writes and clicks on the same fixture. Check what a second window actually displays.
- Check that incremental structural updates agree with a fresh rebuild and that superseded embedding results cannot overwrite current content.
- Verify success, failure and conflict through the edit API and preserve deliberate navigation while testing scroll.

## Plan

1. Narrow indexing work for ordinary edits and identifiable editor replacements. Retain full recovery for uncertain filesystem events.
2. Shorten the wait for structural publication when derived work is running. Measure contention before and after.
3. Commit the fields changed by one immediate action together and remove redundant native Save reads.
4. Preserve reading position when an issue or citation refreshes. Repeat the browser measurements and pursue further changes only while they show a clear benefit.

## Plan Approval

Drew approved implementation of the four experiments on December 2, 2026 and asked for the changes to be ready for merge. This checkout has no configured current user.

## Original Intended Delivery

Faster edits visible across open windows, fewer requests per click, and stable reading position through refreshes.

## Execution Notes

- The v0.55.0 baseline processed 121 notes and assessed 603 for each direct write to the linked note. Every editor replacement processed 650 notes. Both scroll jumps were reproduced in a browser.

- Review reproduced stale facts after an interrupted refresh and ineligible vectors after a body edit. The edited path now becomes stale and its ontology vectors leave search in the ownership transaction. Focused race tests exercise those states, an identical file notification, and an unresolved source journal.

## Actual Delivered

On the matched 651-note workload, editing the note with 120 backlinks now assesses one note. Both direct writes and native editor replacements update the second WebKit window. The [measurement report](../performance/file-to-view-latency.md) records timing, writer occupancy and the separate click trials. The three reproduced scroll jumps have browser evidence.

## Deviations

Two shorter debounce settings made repeated writes more expensive. Reusing the ontology planning snapshot gave no repeatable improvement. Native Save profiling found most remaining time in the durable write and synchronous projection. These three experiments ended without a production change.

## Closure Checklist

- [x] Compare structural updates to fresh rebuilds.
- [x] Measure writes and clicks through a second window.
- [x] Address independent review of exact reads, stale vectors, ambiguous write outcomes and keyboard focus.
- [x] Validate the effort, frozen scope and installed starter.
- [x] Complete the `make verify` gates. The Go race, benchmark, integration and content checks passed. After moving the layout assertion to Chromium, all 2,375 web unit tests and all 351 browser tests passed (173 workspace, 97 AO KB, 81 Agentic Engineering).

## Compounding Follow-ups

The component test checks that Escape clears selection. The browser test also checks that a visible preferred row wins and that focus remains in the viewport when that row is offscreen.

A disappearance and a modification can describe one editor save. The regression supplies both paths so watcher and projection improvements are exercised together.

## Status

Complete in [PR #190](https://github.com/atomicobject/rhizome/pull/190).
