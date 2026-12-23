---
type: EffortNote
id: "EFF-2026-12-23-11-53"
aliases: ["EFF-2026-12-23-11-53"]
name: "Queries during index rewrites"
created-at: "2026-12-23T16:53:21Z"
status: complete
summary: "Keep pages usable while the index is rewritten, and show live progress when they cannot be."
governing-specs: ["[[docs/specs/technical/navigation-read-availability-during-indexing|SPEC-0097]]"]
closed-at: "2026-12-23T19:12:14Z"
pull-requests: ["#356"]
---

# Queries during index rewrites

## Scope

On 2026-12-23 a starter update changed one ontology file while a vault was open. Rhizome rewrote all 77,687 ontology rows in 38 seconds. Every new Boards query waited 10 seconds, then returned `INDEX_INITIALIZING`. The page showed only "Loading the boards…", and the reader refreshed twice. The file's changes were all descriptions, `@guidance`, and `@policy`, which decide no query result.

Included:
- Skip the rewrite when a schema edit changes only documentation.
- Save the published schema in the index database, and answer queries from the previous index while a rewrite runs or after a restart, when that index can answer them.
- Show an indexing display with live progress over a page whose queries cannot be answered.

Excluded: why one write took 36 seconds when the same row count took 3.8 seconds that morning.

## Spec Set (Frozen)

- [[docs/specs/technical/navigation-read-availability-during-indexing|SPEC-0097]] (last updated 2026-12-23 when frozen)

## Stories In Scope (Frozen)

- [[docs/specs/technical/navigation-read-availability-during-indexing#^SPEC-0097-US1|SPEC-0097-US1 - Documentation edits leave the index alone]]
- [[docs/specs/technical/navigation-read-availability-during-indexing#^SPEC-0097-US2|SPEC-0097-US2 - The previous index answers during a rewrite]]
- [[docs/specs/technical/navigation-read-availability-during-indexing#^SPEC-0097-US3|SPEC-0097-US3 - A page that must wait shows indexing progress]]

## Decisions

All accepted by Drew on 2026-12-23.

1. **The previous index answers when a query validates against its schema.** A query that names a new field waits. Nothing guesses at compatibility.
2. **The index database stores the published schema.** Drew chose this over keeping it in memory: "Maybe the schema should be saved in the db? This is a common need." The database is the only source of the previous schema, so restarts and follower processes behave the same way.
3. **The display covers the page's content, not the whole window.** Notes, chat, and navigation keep working. A first index with nothing to serve looks the same on every page that needs it.

## Plan

### Batch 1: documentation edits cause no rewrite

- Extend `materializationHash` in `pkg/ontology/schema/schema_hash.go`, which already ignores type labels, to ignore descriptions, `@guidance`, and `@policy`. `SourceHash` still changes, so guides and query documentation update at once.
- Stored field assessments copy `field.Description` (`build_assessment.go`). Read it from the current schema instead, and check chunk and embedding signatures for the same dependency.
- The first start after this change recomputes the hash and rewrites once.
- Exit: the real `areas.graphql` edit from #350 causes no ontology delta. An edit to a path selector, field source, or link rule still does.

### Batch 2: the previous index answers during a rewrite

- Migrate the index database to store the authored schema files, written in the transaction that publishes their rows. An index that is already current but has none saved gets them without a rewrite.
- Admission picks the current definitions when they match the store. Otherwise it compiles the saved ones, and uses them when the query prepares against them. Otherwise it waits.
- Check the published hash again after execution, and rerun if it moved, so one answer never mixes a schema and an index.
- Do not store these answers in the read cache. Their generation differs from the published one, so existing refresh rules replace them.
- Applies to GraphQL, query recipes, and configured views. Edit sessions and writes still require the current schema.
- Exit: a test holds a rewrite open and gets correct old answers, a wait for a new field, and refreshed answers after publication. Run with `-race`.

### Batch 3: live progress

- Add a progress record to the runtime: step, records done and total, and start time. `/api/v1/status` returns it, and an `index.progress` event carries it, at most four times a second.
- Startup indexing reports through its existing `ProgressBar`. Watcher rewrites report their phases, and the ontology write reports rows as it goes, since that one write was 36 of the 38 seconds.
- Exit: progress advances during a held write, never goes backward, and clears on success, failure, and cancellation.

### Batch 4: the indexing display

- A query that must wait returns `INDEX_INITIALIZING` after about one second instead of ten. The web client and view kit hold it and retry on publication instead of giving up after one retry.
- While a page holds such a query, it shows the display with the step, a bar, counts, and elapsed time. A failed index shows its error and a retry button.
- A rewrite that blocks nothing shows in the toolbar activity indicator, now with progress.
- Exit: component tests, plus a browser run on a disposable vault for blocked, background, failed, and reconnect cases, with screenshots.

### Contracts and documents

SPEC-0097, `graphql-query.md`, `ontology.md`, `web.md`, `openapi.yaml` and its generated client, and the changelog.

### Order

Batch 1 would have prevented this incident. Two lanes run in parallel worktrees: batches 1 and 2, with the shorter server wait from batch 4, and batches 3 and 4. The lead merges them, runs the full gate once, and reviews.

### Plan Approval

Drew approved the three recommendations in chat on 2026-12-23, changing the second: "1 yes / 2 Maybe the schema should be saved in the db? This is a common need. / 3 ok". No current user is configured, so `plan-approved-by` is not set.

## Original Intended Delivery

An index rewrite never leaves a page silently loading.

## Actual Delivered

- A documentation-only schema edit causes no ontology rewrite. Guides and descriptions still show the new wording at once.
- GraphQL, query recipes and configured views answer from the previous index during a rewrite, after a restart, and while the schema file has an error. A read that needs something only the new schema has waits.
- A page, section or view that must wait shows "Indexing your notes" with the step, counts and elapsed time, and fills in without a reload. A failed index shows a plain sentence, the error under Details, and Retry. Work that blocks nothing shows only in the toolbar.
- The desktop install check no longer reports a mismatch when an app override's image appears after the first probe.

Type lists, the summary, the atlas, graphs and the view catalog still read the schema on disk.

## Execution Notes

- 2026-12-23T16:53:21Z: Drew asked for a modal indexing display with live updates when queries cannot be served, and for indexing in the background when an existing index is close enough.
- 2026-12-23: Drew reviewed screenshots of the display and approved it with three changes: a title that says why the page waits, no repeated message behind the card on a first index, and a plain sentence before the raw error.
- 2026-12-23: Replayed the incident on a disposable Knowledge Base vault with 4,180 generated notes, using the `main` build and this one. A documentation edit to `areas.graphql` made the `main` build hold an Area query for 10.14 seconds and answer 503. This build answered all 119 reads, the slowest in 0.10 seconds. A new field made `main` hold a read for 8.13 seconds; this build answered 123 reads, the slowest in 0.06 seconds, and answered a query for the new field 6.1 seconds after the edit.
- 2026-12-23: In Chromium on the same vault, Explore showed the display on a first index and filled in without a reload. During later rewrites it stayed on screen, including after a reload partway through. That replay also found that views calling the kit's `graphql()` directly now failed after a second on a cold index, where they used to wait. They wait again: three cold runs logged no page errors.
- 2026-12-23: Main took materialization version 34 for note introductions while this branch was open. This branch's stored-row change became version 35.

## Review Ledger

| Round | Reviewer | Head | Verdict | Findings and resolution |
| --- | --- | --- | --- | --- |
| 1 | Codex GPT-6.3 Astra (high) | `8e505d90a` | `CHANGES` | Batches 1 and 2 only. Five findings, all fixed: an edit overlay built with an older schema, new field names in filter and group arguments failing instead of waiting, a stale schema save replacing a rebuild's, an empty edit session reading the previous index, and a description reading exactly `"extend"`. |
| 2 | Codex GPT-6.3 Astra (high) | `0b2e55e7b` | `CHANGES` | Round 1 fixes confirmed. Five findings fixed: an open note kept its old type after publication, a first read that crossed a publication kept old rows, an unindexed note ignored the client's requested wait, a short run seen through status never cleared, and a view closed early kept retrying. One nit declined: the finder shows "Searching…" rather than progress on a first index, while the toolbar shows it. |
| 3 | Codex GPT-6.3 Astra (high) | `6582061be` | `CHANGES` | Round 2 fixes confirmed except one. Four findings and a nit, all fixed: a schema published by the startup catch-up did not refresh open notes, and a view's direct reads (`graphql()`, `executeView()`, `readNodes()`) kept running after their query closed, showed no display when made outside a query, and could cover content already shown. The narrow-panel style now applies only to the sidebar panel. |
| 4 | Codex GPT-6.3 Astra (high) | `2413197fb` | `CHANGES` | The startup event, panel style and version 35 merge confirmed. Three findings and a nit about direct reads, all fixed: held reads and answers belonged to the whole frame rather than the page on screen, a held read outlived the failure of a read beside it, a read's own abort signal was ignored inside a query, and closing a query left an unhandled rejection. |
| 5 | Codex GPT-6.3 Astra (high) | `fa83df9bd` | `CHANGES` | Round 4 fixes confirmed. Fixed: a query waiting on a `fetchQuery` of its own showed no display, a late answer from an earlier page in the same tab removed a new page's display, and closing a page as the index published started one more read. Accepted: a nested `fetchQuery` keeps trying every five seconds until the index publishes after its page closes, and its answer is cached. Declined (nit): TanStack Query cancels an infinite query that ignores its signal when its page closes, because the client has a persister. No shipped view has one that ignores it. |
| PR | Greptile | `fa6503d84` | 3/5 | Fixed: a schema edit published and then undone during one read passed the check that its rows had not changed. Each rewrite now has its own name. Fixed in part: a direct read made after an `await` no longer covers its query's error. It still retries every five seconds until the index publishes, because a browser cannot tell which query resumed it. |

## Deviations

Reviews ran on Astra 6.3 in place of the Sol loop, following Drew's earlier direction ("astra for review not sol").

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- Find why `intel.apply_ontology_delta` took 1.4 to 36 seconds for about 77,000 rows on one machine in one day.
- Show index progress in the finder during a first index.
- The sidebar's file list says "Loading files…" during a first index.
- Two end-to-end tests fail now and then on `main` too: `shell-polish.spec.ts:68` and `areas.spec.ts:378`.

## Status

Verified on the branch. No release or live vault edits.
