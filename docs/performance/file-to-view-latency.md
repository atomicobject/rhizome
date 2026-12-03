---
summary: "Measured costs between a file edit, structural indexing and a visible update in Rhizome."
last-verified: 2026-12-02
---

# File edits and visible updates

On December 2, ten single-file watcher batches in a working vault took a median of 2.33 s to execute. Structural publication took 2.24 s. A single changed file caused the indexer to process about 122 notes, assess 604 and submit 18,130 rows of ontology changes. Embedding provider calls already run separately. Background embedding preparation and publication can still delay the next edit by holding the shared writer.

## Where an edit spends its time

An external edit reaches the macOS file-event stream, the watcher coalesces the events and the indexing lane admits a structural batch. The batch updates source ownership, metadata, links and ontology. It refreshes the read cache and announces the change to clients. A native Save can publish structure and notify clients directly while committing. The watcher subsequently catches up and schedules derived work. [Live watcher](../../pkg/app/bootstrap/live_ownership.go) · [Save handler](../../pkg/app/web/ontology.go) · [Indexing contracts](../reference/subsystems/indexing.md)

The working-vault figures come from 25,192 diagnostic events recorded between midnight and 17:34 Eastern. The sample selects successful watcher batches with one modified path and no resync. Execution ranged from 1.35 to 2.67 s. Median queue wait was zero. Inside structural publication, median note ingestion was 341 ms, loading ontology inputs was 463 ms, ontology computation was 12 ms and applying the ontology delta held the writer for 997 ms. The enclosing and nested timings overlap. These logs end at the server.

Before the change, the ownership transition collected notes pointing at the edited file, invalidated their completion markers and removed incoming links. Structural publication then expanded the input set to include those notes. Ontology planning forced their neighbours through assessment as well. One 2.42 s batch processed 122 notes, assessed 605 and submitted 18,225 delta rows. [Ownership transition](../../pkg/store/ownership_transition.go) · [Candidate expansion](../../pkg/app/indexcore/publish.go) · [Ontology planning](../../pkg/ontology/sync_plan.go)

## From disk or Save to a second window

The browser experiment used the installed Rhizome Dev v0.54.0 runtime, WebKit on macOS and disposable vaults. Two windows displayed the same native table. The clock started at the final file write or the native Save click and stopped when the other window's row showed the new value. Save responses and file contents were checked. Each cell below reports five trials, in milliseconds, as median (minimum–maximum).

| Workload | Few incoming links | 120 incoming links |
| --- | ---: | ---: |
| Write directly to the file | 315 (267–764) | 648 (599–737) |
| Rename a temporary file over the note | 841 (836–890) | 888 (821–938) |
| Click Save in the native table | 383 (205–413) | 391 (303–414) |

Start with `testdata/integration/python-app/vault` and its overlay in `web/tests/e2e/fixtures/type-views`. Duplicate the meeting note containing the editable action item. Link 120 synthetic guides to the original and four additional guides to each of those guides. Alternate the same status field on each meeting in the warm 651-Markdown-file vault. Each direct write to the well-linked meeting processed 121 notes and assessed 603. Four of five direct writes to the control processed one note and assessed three. The fifth triggered full discovery. All ten rename-over saves triggered full discovery, processing 650 notes even for the control. The smaller 50-file fixture took 279 ms for an external rename-over and 159 ms for a native Save. On that fixture, the event-to-row median was 16–17 ms. [Rename handling](../../pkg/app/bootstrap/watcher_pending.go)

## Background work and clicks

A full ontology embedding preparation held the writer for 11.75 s and overlapped 9.87 s of the next batch's 9.91 s wait. A separate note embedding preparation overlapped 9.66 s of a single-path batch's 9.70 s wait. A publication job overlapped 5.47 s of another edit's 5.53 s wait. These timings independently identify work already running when the new edit arrived. During the same diagnostic window, 316 full-scope ontology attempts failed. The recorded error class was too general to identify the underlying failure. One retry planned 13,536 chunks, of which 13,518 were reusable. [Derived planning and compute](../../pkg/app/bootstrap/derived_execute.go) · [Publication and freshness checks](../../pkg/app/bootstrap/derived_members.go)

Native checkboxes already give immediate local feedback. In v0.55.0 a kit view in immediate mode created a session, committed and deleted it in sequence. A control updating several linked records could repeat that sequence for each one. On a native Save, the edit hook, shell and event bridge could each request fresh data. The bridge processes the first event immediately and coalesces later events for 750 ms. Kit frames coalesce event-driven refreshes for 150 ms. These are source findings. The measured click timings above cover the native table. [Kit edits](../../web/kit/editSession.tsx) · [Native edit hook](../../web/src/components/useOntologyEditSession.ts) · [Shell](../../web/src/components/NotesShell.tsx) · [Host invalidation](../../web/src/query/VaultInvalidationBridge.tsx) · [Kit refresh](../../web/kit/generation.ts)

## Matched browser results

Six alternating trials per build and workload used the same 651-note fixture on macOS. Each build ran its own vault and server, with a writing window and a reading window in WebKit. Trial order alternated between builds. The clock stopped at the reader's DOM change. The test also checked the final Markdown and each Save response.

| Workload | v0.55.0 median | Updated median |
| --- | ---: | ---: |
| Direct write, few incoming links | 274 ms | 277 ms |
| Direct write, 120 incoming links | 704 ms | 283 ms |
| Editor replacement, few incoming links | 978 ms | 304 ms |
| Editor replacement, 120 incoming links | 995 ms | 298 ms |
| Native Save, few incoming links | 347 ms | 274 ms |
| Native Save, 120 incoming links | 427 ms | 442 ms |

The clearest gains were on external edits. The control direct write and well-linked native Save showed little change in this run.

## Changes and measurements

A second 72-edit run used the final code with the stale-read and vector eligibility fixes. Repository tests were running on the same machine. For the well-linked note the median direct write fell from 881 to 353 ms, editor replacement from 1,150 to 317 ms, and native Save moved from 499 to 533 ms. For the control the respective medians were 293 to 333 ms, 1,136 to 279 ms, and 358 to 375 ms. Every second window showed the saved value. Both runs found a substantial gain for linked edits and editor replacements. Native Save on the well-linked note showed no repeatable speedup.

**Structural publication.** In five alternating benchmark rounds, an edit to a note with 120 backlinks took a median of 302 ms for discovery and publication before the change and 48 ms afterward. Notes ingested fell from 121 to one. Ontology assessments fell from 602 to one. The indexer retains incoming links when the note keeps its owner, link targets and relationships. Changes that can affect another note still take the dependency path. Tests compare the incremental graph and ontology to a fresh rebuild after alias, heading, type, relation and ownership changes, including interrupted publication. [Benchmark](../../pkg/app/indexcore/scoped_benchmark_test.go) · [Equivalence and recovery](../../pkg/app/indexcore/note_refresh_test.go)

**Editor saves.** On macOS the watcher checks file IDs and the sequence of native rename events before treating a temporary file as a replacement. Missing evidence or a real move still triggers discovery. In ten trials before the change, the watcher rescanned every time. In ten trials afterward it scoped every replacement. The two builds produced identical sets of 1,268 graph edges. The structural indexer still considers both reported paths and recognizes when the disappeared temporary file had no owner. [Native event checks](../../pkg/vault/watchhub/backend_darwin.go)

**Background embeddings.** Five alternating full ontology embedding runs on 3,000 warm notes sent the same 18 texts to the provider and left all 3,000 paths current. Median total writer occupancy fell from 4.20 s to 674 ms. The median longest wait to admit a watcher job fell from 2.17 s to 485 ms. Full work now fingerprints the database inventory once per check. It still verifies each consumed source on disk before publication. [Freshness checks](../../pkg/app/bootstrap/derived_members.go) · [Recovery tests](../../pkg/app/bootstrap/derived_group_recovery_test.go)

**Custom view clicks.** Across 25 loopback trials per mode on a 3,600-note fixture, three field changes in three files took a median of 1,057 ms as three separate commits. They took 515 ms when grouped through the existing session API and 541 ms through the new single request. Grouping the writes accounted for the measured speedup. The new endpoint also owns cleanup and reduces nine requests to one. In a native table, removing the shell's redundant Save refresh reduced sidebar summary requests from four to three on each of five warm Chromium saves. [Immediate edit benchmark](../../pkg/app/web/ontology_immediate_edit_bench_test.go)

**Debounce tradeoff.** Reducing the watcher debounce from 150 ms to 50 ms improved an isolated control edit from a median 304 ms to 239 ms. In three bursts of twelve writes 80 ms apart, the existing setting produced one structural batch per burst. The 50 ms and 100 ms settings each produced three or four. The existing setting was retained to avoid repeated indexing during a save burst.

**Remaining ontology reads.** Reusing the planning snapshot saved two reads in an experiment with 120 backlinks. Across 12 WebKit edits per build, the median moved from 286 ms to 308 ms and watcher execution from 91 ms to 98 ms. The change was discarded. Current checks detect orphaned or stale catalog rows before the writer certifies publication. Eliminating the full catalog check would require a different readiness proof.

**Remaining native Save time.** Profiling five saves of the linked note on a busy machine found medians of 307 ms in journal preparation, publication and cleanup, 250 ms in post-apply projection, and 33 ms in workspace rebuild, cache refresh and post-check. Each save returned its workspace and updated the second window. Skipping the last group entirely would save about 5%. Changes to the durable journal or ontology publication need separate correctness and recovery work.

## Scroll position during refresh

In WebKit, an ordinary framed record kept its 600 px offset through an external file replacement that changed the displayed title and added a section. Two targeted views did move the reader. In a native note opened from a validation issue, a refresh revealed the original field again, moving from 1,100 px to the top in Chromium. In the AO KB Source view, editing text above the selected citation moved the viewport from 527 to 286 px in Chromium and from 535 to 290 px in WebKit. Both views now reveal the selected target once and preserve the reader's position through subsequent refreshes. Selecting a different issue or citation still navigates to it. [Native note pane](../../web/src/components/OntologyNotePane.tsx) · [AO KB Source view](../../pkg/app/cli/init/templates/starters/ao-kb/module/views/knowledge/source-site.tsx)

Clearing the bulk selection used to return keyboard focus to the first row and move a Chromium table from 1,784 px to the top. Clicking Clear or pressing Escape now returns keyboard focus to a visible row. Both interactions held the table at 1,784 px halfway down and 3,095 px at the bottom. At the bottom, just enough space remains to preserve the viewport until the reader scrolls away. Keyboard reordering still reveals the moved row. [Focus return](../../web/src/components/ConfiguredViewTable.tsx)
